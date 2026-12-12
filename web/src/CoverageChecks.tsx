import { validPairs } from './labelSyntax';
import { WorkspaceLink } from './WorkspaceLink';
import { useEffect, useState } from 'react';
import { ArrowUpRight, Plus } from 'lucide-react';
import type { Cluster, Subscription } from './api';
import type { DataResult } from './useResource';
import { clusterURL } from './clusterFiltering';
import { coverageKey, isSyncedScope } from './preferenceStore';
import { type Rule, loadRules, validRule, selector } from './coverageRules';
import { bindingFor } from './coverageEvidence';
import { CoverageBreakdown } from './CoverageBreakdown';
import { pathForPage } from './routing';
import './clusters.css';

type Scope = { groupClusters?: Cluster[]; groupName?: string; revision?: number };
type Sources = Scope & { clusters: DataResult<Cluster[]>; subscriptions: DataResult<Subscription[]>; preferenceScope: string };
const blank: Rule = { name: '', scope: 'all', ids: [], labels: '', subscriptions: [] };
const scopes = { all: '全部已注册集群', ids: '指定注册 ID', labels: '按标签筛选' };
const fullName = (item: Cluster | Subscription) => [item.namespace, item.name].filter(Boolean).join('/');
function indexes(clusters: Cluster[], subscriptions: Subscription[]) {
  const byId = new Map<string, Cluster | null>();
  for (const cluster of clusters) {
    if (cluster.clusterId) byId.set(cluster.clusterId, byId.has(cluster.clusterId) ? null : cluster);
  }
  const apps = new Map<string, Subscription | null>();
  for (const sub of subscriptions) {
    if (!sub.namespace) continue;
    const key = fullName(sub);
    apps.set(key, apps.has(key) ? null : sub);
  }
  return { clusters, byId, apps };
}
type Inventory = ReturnType<typeof indexes>;

function scopeOf(rule: Rule, inventory: Inventory) {
  const required = selector(rule.labels);
  const expected = rule.scope === 'ids'
    ? rule.ids.map(id => inventory.byId.get(id)).filter((c): c is Cluster => !!c)
    : inventory.clusters.filter(c => rule.scope === 'all' || required.every(([key, value]) => c.labels?.[key] === value));
  const unresolved = rule.scope === 'ids' ? rule.ids.filter(id => !inventory.byId.get(id)) : [];
  return { expected, unresolved };
}

function Results({ rule, inventory, groupClusters, groupName, revision }: Scope & { rule: Rule; inventory: Inventory }) {
  const { expected, unresolved } = scopeOf(rule, inventory);
  const [open,setOpen] = useState(false);
  const total = expected.length + unresolved.length;
  if (!total) return <p className="cw-message">暂无符合范围的集群，请核对检查范围。</p>;
  const members = groupClusters && new Set(groupClusters.map(fullName));
  const visible = members ? expected.filter(c=>members.has(fullName(c))) : expected;
  const apps = rule.subscriptions.map(key => ({key,sub:inventory.apps.get(key)}));
  return <>
    <ul className="cw-diag-list">{apps.map(({key,sub}) => {
      const bound = bindingFor(inventory.clusters,sub);
      const count = expected.filter(bound).length;
      const missing = expected.filter(c=>bound(c)===false);
      const uncertain = total - count - missing.length;
      const exceptions = visible.filter(c=>!bound(c));
      return <li key={key}>
        <div className="cw-diag-line" style={{flexWrap:'wrap'}}>
          {sub ? <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status') + '?' + new URLSearchParams({ namespace: sub.namespace!, name: sub.name })}>
            {key}<ArrowUpRight size={14} aria-hidden="true" /></WorkspaceLink> : <strong>{key}</strong>}
          <div className="cw-diag-meta">
            {members && <span>{groupName || '当前分组'} · 已绑定 {visible.filter(bound).length} / {visible.length}</span>}
            {members && <span>全量</span>}
            <strong>已绑定 {count} / {total}</strong>
            {!!missing.length && <strong style={{color:'var(--danger)'}}>未绑定 {missing.length}</strong>}
            {!!uncertain && <span>未知 {uncertain}</span>}
          </div>
        </div>
        {!sub && <span className="cw-muted">未找到指定订阅或订阅身份不唯一。</span>}
        {uncertain > unresolved.length && sub && <span className="cw-muted">绑定名单缺失、不完整或集群名称有歧义。</span>}
        {!open && !!exceptions.length && <div className="cw-diag-meta">
          {exceptions.slice(0,10).map(c => <WorkspaceLink key={fullName(c)} href={clusterURL(c)} className="inventory-link" title={bound(c)===false ? '未绑定' : '绑定未知'}>{fullName(c)}</WorkspaceLink>)}
          {exceptions.length>10 && <span>另有 {exceptions.length-10} 个站点，展开查看</span>}
        </div>}
      </li>;
    })}</ul>
    <div className="cw-footer">
      <span>预期 {total} 个站点{members && ' · 当前查看 ' + (groupName || '分组') + ' ' + visible.length + ' 个'}</span>
      <button className="cw-clear" type="button" aria-expanded={open} onClick={()=>setOpen(!open)}>{open ? '收起站点' : '检查站点'}</button>
    </div>
    {!!unresolved.length && <p className="cw-message">全量待核对 · 注册 ID 缺失或重复 · {unresolved.join('、')}</p>}
    {open && <CoverageBreakdown apps={apps} clusters={inventory.clusters} expected={expected} total={total}
      visible={visible} groupName={members ? groupName || '分组' : undefined} revision={revision}/>}
  </>;
}

function Choices({ heading, options, selected, onChange }: {
  heading: string; options: Map<string, string>; selected: string[]; onChange: (values: string[]) => void;
}) {
  const [search, setSearch] = useState('');
  const items = new Set([...selected, ...options.keys()]);
  const label = (id: string) => options.get(id) ?? id + '（当前不可用）';
  return <section aria-label={heading}>
    <div className="cw-section-title"><strong>{heading}</strong><span className="cw-count">已选 {selected.length}</span>
      {items.size > 8 && <div className="inventory-search">
        <input type="search" aria-label={'搜索' + heading} placeholder={'搜索' + heading} value={search} onChange={e => setSearch(e.target.value)} />
      </div>}
    </div>
    <div className="cw-columns" style={{ maxHeight: 160, overflow: 'auto', overflowWrap: 'anywhere' }}>
      {!items.size && <span>暂无可选项</span>}
      {[...items].filter(key => label(key).toLowerCase().includes(search.toLowerCase())).map(key =>
        <label key={key}><input type="checkbox" checked={selected.includes(key)} onChange={e =>
          onChange(e.target.checked ? [...selected, key] : selected.filter(id => id !== key))} />{label(key)}</label>)}
    </div>
  </section>;
}

function RuleEditor({ initial, inventory, onSave, onClose, synced, used }: {
  synced:boolean; used:string[];
  initial: Rule; inventory: Inventory; onSave: (rule: Rule) => void; onClose: () => void;
}) {
  const [value, setValue] = useState(initial);
  const apps = new Map<string, string>(), sites = new Map<string, string>();
  for (const [key, sub] of inventory.apps) if (sub) apps.set(key, key);
  for (const [id, site] of inventory.byId) if (site) sites.set(id, fullName(site) + ' · ' + id);
  const { expected } = scopeOf(value, inventory);
  const duplicate = used.includes(value.name.trim());
  const ready = !duplicate && validRule(value) && (value.scope!=='labels'||validPairs(selector(value.labels)));
  return <section className="cw-panel" aria-label="检查规则编辑">
    <div className="cw-toolbar" style={{ margin: 0, border: 0 }}>
      <label>规则名称<input placeholder="例如，生产站点" maxLength={60} value={value.name} onChange={e => setValue({ ...value, name: e.target.value })} /></label>
      <label>检查范围<select value={value.scope} onChange={e => setValue({ ...value, scope: e.target.value as Rule['scope'] })}>
        {Object.entries(scopes).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
      </select></label>
      {value.scope === 'labels' && <label className="cw-search">必须同时满足的标签
        <input placeholder="env=prod,team=alpha" value={value.labels} onChange={e => setValue({ ...value, labels: e.target.value })} />
      </label>}
    </div>
    {value.scope === 'ids' && <Choices heading="注册 ID 唯一的集群" options={sites} selected={value.ids} onChange={ids => setValue({ ...value, ids })} />}
    <Choices heading="应当绑定的订阅" options={apps} selected={value.subscriptions} onChange={subscriptions => setValue({ ...value, subscriptions })} />
    <footer className="cw-footer">
      <span>{duplicate ? '已有同名规则，请使用其他名称。' : ready ? `当前匹配 ${expected.length} 个集群` : '填写名称、有效范围并选择至少一个订阅。按 Kubernetes 标签格式填写，用逗号分隔。'}</span>
      <div className="cw-options">
        <button type="button" onClick={onClose}>取消</button>
        <button type="button" disabled={!ready} onClick={() => onSave({ ...value, name: value.name.trim(), labels: value.scope === 'labels' ? value.labels : '', ids: value.scope === 'ids' ? value.ids : [] })}>{synced ? '保存修改' : '保存到本机'}</button>
      </div>
    </footer>
  </section>;
}

function LocalChecks({ storageKey, inventory, synced, ...scope }: Scope & { storageKey: string; inventory: Inventory; synced:boolean }) {
  const [snapshot, setSnapshot] = useState(() => loadRules(storageKey));
  const [editing, setEditing] = useState<number>();
  const [deleting, setDeleting] = useState<number>();
  const { rules, temporary } = snapshot;
  useEffect(() => {
    if (temporary || editing !== undefined || deleting !== undefined) return;
    function reload(event?: StorageEvent) {
      if (!event?.key || event.key === storageKey) setSnapshot(loadRules(storageKey));
    }
    reload();
    window.addEventListener('storage', reload);
    return () => window.removeEventListener('storage', reload);
  }, [storageKey,temporary,editing,deleting]);
  function persist(next: Rule[]) {
    const raw = JSON.stringify(next);
    try {
      if (temporary || localStorage.getItem(storageKey) !== snapshot.raw) throw new Error('Local rules changed');
      localStorage.setItem(storageKey, raw);
      window.dispatchEvent(new StorageEvent('storage',{key:storageKey,newValue:raw}));
      setSnapshot({ rules: next, raw, temporary: false });
    } catch {
      setSnapshot({ rules: next, raw, temporary: true });
    }
    setEditing(undefined); setDeleting(undefined);
  }
  return <div style={{ display: 'grid', gap: 14, fontSize: 13, overflowWrap: 'anywhere' }}>
    <section className="cw-panel">
      <header className="cw-section-title">
        <h2>应用覆盖检查</h2><span className="cw-count">{rules.length} 条规则</span>
        <div className="cw-options"><button type="button" disabled={editing !== undefined}
          onClick={() => { setDeleting(undefined); setEditing(rules.length); }}><Plus size={14} />新增检查规则</button></div>
      </header>
      <div className="cw-footer">按独立范围检查订阅绑定，点击「检查站点」读取资源回报和就绪副本。只读检查不会修改调度或部署。{synced ? '同一工作区共用账号可见，修改后请在偏好同步中提交。' : '规则保存在本浏览器，按工作区和账号区分。'}</div>
      {temporary && <p className="cw-message cw-error" role="alert">本机存储不可用或已变更，修改仅在当前页面生效。</p>}
    </section>
    {editing !== undefined && <RuleEditor used={rules.filter((_,index)=>index!==editing).map(r=>r.name.trim())} synced={synced} initial={rules[editing] ?? blank} inventory={inventory}
      onClose={() => setEditing(undefined)} onSave={rule => persist([...rules.slice(0, editing), rule, ...rules.slice(editing + 1)])} />}
    {rules.map((rule, i) => <section key={i} className="cw-panel">
      <header className="cw-section-title">
        <h2>{rule.name}</h2><span className="cw-count">{scopes[rule.scope]}{rule.scope === 'labels' ? ' · ' + rule.labels : ''}</span>
        <div className="cw-options">
          {deleting === i ? <>
            <button type="button" onClick={() => setDeleting(undefined)}>取消</button>
            <button type="button" onClick={() => persist(rules.filter((_, n) => n !== i))}>确认移除</button>
          </> : <>
            <button type="button" disabled={editing !== undefined} onClick={() => { setDeleting(undefined); setEditing(i); }}>编辑规则</button>
            <button type="button" disabled={editing !== undefined} onClick={() => setDeleting(i)}>移除规则</button>
          </>}
        </div>
      </header>
      <Results key={JSON.stringify(rule)} rule={rule} inventory={inventory} {...scope} />
    </section>)}
  </div>;
}

export function CoverageChecks({ clusters, subscriptions, preferenceScope, ...scope }: Sources) {
  if (clusters.error || subscriptions.error) return <p className="cw-message cw-error" role="alert">
    {clusters.error ? '站点范围未知 · '+clusters.error : '订阅状态未知 · '+subscriptions.error}，无法检查覆盖范围。请刷新后重试。
  </p>;
  if (!clusters.data || !subscriptions.data) return <p role="status" className="cw-message">正在读取集群与订阅…</p>;
  const key = coverageKey(preferenceScope);
  return <LocalChecks {...scope} synced={isSyncedScope(preferenceScope)} key={key} storageKey={key} inventory={indexes(clusters.data, subscriptions.data)} />;
}
