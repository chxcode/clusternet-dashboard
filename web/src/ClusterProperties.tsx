import { clusterParams } from './clusterFiltering';
import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Pencil, Plus, Trash2, X } from 'lucide-react';
import type { Cluster } from './api';
import { clusterProperties, PropertyError, type Properties, type PropertyChanges, type Taint, type TaintChange } from './clusterPropertiesApi';
import { pathForPage } from './routing';
import './clusterLabels.css';
import './clusterProperties.css';

type Props = { cluster: Cluster; onSaved?: () => void };
type TaintRow = Taint & { id: number };
const taintID = ({ key, effect }: Taint) => key + ':' + effect;
const modes = ['Dual', 'Pull', 'Push'];
const types = ['EdgeCluster', 'StandardCluster'];
const effects = ['NoSchedule', 'PreferNoSchedule', 'NoExecute'];

function differences(source: Properties, draft: Properties) {
  const changes: PropertyChanges = {};
  for (const key of ['syncMode', 'clusterType'] as const) {
    if (source[key] !== draft[key]) changes[key] = { before: source[key], after: draft[key] };
  }
  const previous = new Map(source.taints.map(t => [taintID(t), t]));
  const next = new Map(draft.taints.map(t => [taintID(t), t]));
  const taints: TaintChange[] = [];
  let error = '';
  for (const [identity, old] of previous) {
    if (!next.has(identity)) taints.push({ key: old.key, effect: old.effect, before: old.value, remove: true });
  }
  for (const [identity, taint] of next) {
    const before = previous.get(identity)?.value;
    if (before === taint.value) continue;
    const { key, effect, value } = taint;
    if (!key.trim() || key.trim() !== key || /^(?:[a-z0-9.-]+\.)?(?:clusternet\.io|kubernetes\.io|k8s\.io)\//.test(key)) {
      error = '请填写有效的业务污点键，系统保留键不可编辑。';
    }
    taints.push({ key, effect, before, after: value });
  }
  if (next.size !== draft.taints.length) error = '污点键和作用相同的条目只能出现一次。';
  if (taints.length) changes.taints = taints;
  return { changes, error };
}

function Preview({ changes }: { changes: PropertyChanges }) {
  const text = (value?: string) => value === undefined ? '无' : value || '空值';
  return <section className="cp-preview" aria-label="修改预览">
    <b>修改预览</b>
    {changes.syncMode && <p>同步模式　{text(changes.syncMode.before)} → {changes.syncMode.after}</p>}
    {changes.clusterType && <p>集群类型　{text(changes.clusterType.before)} → {changes.clusterType.after}</p>}
    {changes.taints?.map(({ key, effect, before, after }) => <p key={key + ':' + effect}>
      {key} · {effect}　{text(before)} → {text(after)}</p>)}
  </section>;
}

function PropertyEditor({ cluster, onSaved, onClose }: Props & { onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [source, setSource] = useState<Properties>();
  const [mode, setMode] = useState('');
  const [type, setType] = useState('');
  const [rows, setRows] = useState<TaintRow[]>([]);
  const nextID = useRef(0);
  const [failure, setFailure] = useState('');
  const [conflict, setConflict] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  function report(cause: unknown) {
    setFailure(cause instanceof PropertyError ? cause.message : '无法连接父端，请检查网络并重新读取当前配置。');
    setConflict(cause instanceof PropertyError && [404, 409].includes(cause.status));
  }
  useEffect(() => {
    const controller = new AbortController();
    const node = dialog.current!;
    if (node.showModal) node.showModal(); else node.setAttribute('open', '');
    clusterProperties(cluster, undefined, controller.signal).then(data => {
      if (controller.signal.aborted) return;
      nextID.current = data.taints.length;
      setRows(data.taints.map((taint, id) => ({ ...taint, id })));
      setMode(data.syncMode); setType(data.clusterType); setSource(data);
    }).catch(err => { if (!controller.signal.aborted) report(err); });
    return () => { controller.abort(); node.close?.(); };
  }, [cluster]);
  const { changes, error } = source ? differences(source, { syncMode: mode, clusterType: type, taints: rows }) : { changes: {}, error: '' };
  const changed = !!Object.keys(changes).length;
  function edit(id: number, patch: Partial<Taint>) {
    setRows(current => current.map(t => t.id === id ? { ...t, ...patch } : t));
    setFailure('');
  }
  async function save() {
    if (!source || saving || saved || conflict || error || !changed) return;
    setSaving(true); setFailure('');
    try {
      await clusterProperties(cluster, changes);
      setSaved(true); onSaved?.();
    } catch (cause) { report(cause); }
    finally { setSaving(false); }
  }
  const href = pathForPage('releases') + '?' + clusterParams(cluster.name,cluster.namespace,cluster.clusterId);
  return <dialog ref={dialog} className="label-editor cp-editor" aria-labelledby="cp-title"
    onCancel={event => { event.preventDefault(); if (!saving) onClose(); }}>
    <header><h2 id="cp-title">编辑父端属性</h2>
      <button type="button" className="label-icon" aria-label="关闭属性编辑" disabled={saving} onClick={onClose}><X size={18} /></button>
    </header>
    <p className="label-target">{cluster.namespace} / {cluster.name}</p>
    {!source && !failure && <p role="status">正在读取最新配置…</p>}
    {saved && <p role="status">父集群配置已保存。请在下次应用变更后核对分发回报。 <a href={href}>查看相关发布</a></p>}
    {source && !saved && <>
      <fieldset disabled={saving || conflict}>
        <div className="cp-field-pair">
          <label>同步模式<select value={mode} onChange={event => setMode(event.target.value)}>
            {!modes.includes(source.syncMode) && <option value={source.syncMode}>{source.syncMode || '未设置'}</option>}
            {modes.map(value => <option key={value}>{value}</option>)}
          </select></label>
          <label>集群类型<select value={type} onChange={event => setType(event.target.value)}>
            {!types.includes(source.clusterType) && <option value={source.clusterType}>{source.clusterType || '未设置'}</option>}
            {types.map(value => <option key={value}>{value}</option>)}
          </select></label>
        </div>
        <p className="cp-note">类型仅用于父端分类，不改变子集群能力。同步模式决定谁执行后续同步，与应用的复制调度相互独立。</p>
        <div className="label-impact">
          <b>AppPusher 最近上报 · {source.appPusher == null ? '未知' : source.appPusher ? '已启用' : '未启用'}</b>
          <p>请核对子端 agent 的 --cluster-sync-mode 和 AppPusher。这里的修改不会重配 agent。</p>
          {mode === 'Pull'
            ? '父端将跳过推送。若子端仍以 Dual 和 AppPusher 运行，后续应用更新可能无人处理。'
            : 'Push 和 Dual 需要子端启用 AppPusher 且部署通路可用。'}
        </div>
        <b>调度污点</b>
        <p className="cp-note">污点会影响后续调度的候选集群。系统保留条目只读。</p>
        <div className="label-fields">{rows.map(({ id, key, value, effect, readOnly }, index) =>
          <div className="label-field-row cp-taint" key={id}>
            <label>键<input aria-label={`污点 ${index + 1} 的键`} value={key} disabled={readOnly} onChange={e => edit(id, { key: e.target.value })} /></label>
            <label>值<input aria-label={`污点 ${index + 1} 的值`} value={value} disabled={readOnly} onChange={e => edit(id, { value: e.target.value })} /></label>
            <label>作用<select aria-label={`污点 ${index + 1} 的作用`} value={effect} disabled={readOnly} onChange={e => edit(id, { effect: e.target.value })}>
              {!effects.includes(effect) && <option value={effect}>{effect || '未知'}</option>}
              {effects.map(option => <option key={option}>{option}</option>)}
            </select></label>
            <button type="button" className="label-icon label-remove" aria-label={`移除污点 ${index + 1}`} disabled={readOnly}
              onClick={() => setRows(old => old.filter(t => t.id !== id))}><Trash2 size={15} /></button>
          </div>)}
        </div>
        <button type="button" className="label-add" onClick={() => {
          const id = nextID.current++;
          setRows(old => [...old, { id, key: '', value: '', effect: 'NoSchedule' }]);
        }}><Plus size={14} />新增污点</button>
      </fieldset>
      {changed && !error && <Preview changes={changes} />}
    </>}
    {(error || failure) && <p className="label-error" role="alert">{error || failure}</p>}
    <footer>
      <button type="button" disabled={saving} onClick={onClose}>{saved ? '完成' : '取消'}</button>
      {conflict && <button type="button" className="label-save" onClick={() => { onClose(); onSaved?.(); }}>关闭并重新载入</button>}
      {source && !saved && !conflict && <button type="button" className="label-save" disabled={!changed || saving || !!error} onClick={save}>
        {saving ? '保存中…' : '保存父端配置'}</button>}
    </footer>
  </dialog>;
}

export function ClusterProperties({ cluster, onSaved }: Props) {
  // A background list refresh must not replace an operator's draft or target UID.
  const [target, setTarget] = useState<Cluster>();
  if (!cluster.uid || !cluster.namespace) return null;
  return <>
    <button type="button" className="label-edit" onClick={() => setTarget(cluster)}><Pencil size={13} />编辑属性</button>
    {target && createPortal(<PropertyEditor cluster={target} onSaved={onSaved} onClose={() => setTarget(undefined)} />, document.body)}
  </>;
}
