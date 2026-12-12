import { useState } from 'react';
import { ArrowUpRight, Plus } from 'lucide-react';
import type { Cluster, Subscription } from './api';
import type { DataResult } from './useResource';
import { clusterURL } from './clusterFiltering';
import { getBasePath } from './basePath';
import { pathForPage } from './routing';
import './clusters.css';

type Sources = { clusters: DataResult<Cluster[]>; subscriptions: DataResult<Subscription[]>; preferenceScope: string };
type Rule = { name: string; scope: 'all' | 'ids' | 'labels'; ids: string[]; labels: string; subscriptions: string[] };
const blank: Rule = { name: '', scope: 'all', ids: [], labels: '', subscriptions: [] };
const scopes = { all: '全部已注册集群', ids: '指定注册 ID', labels: '按标签筛选' };
const fullName = (item: Cluster | Subscription) => [item.namespace, item.name].filter(Boolean).join('/');
const selector = (text: string) => text.split(/[,，]/).map(s => s.trim().split('='));

function validRule(rule: Rule) {
  const strings = (input: string[]) => Array.isArray(input) && input.every(v => typeof v === 'string' && v);
  if (!rule || !rule.name?.trim() || !strings(rule.ids) || !strings(rule.subscriptions) ||
    !rule.subscriptions.length || typeof rule.labels !== 'string') return false;
  if (rule.scope === 'ids') return !!rule.ids.length;
  if (rule.scope !== 'labels') return rule.scope === 'all';
  const labels = selector(rule.labels);
  return labels.every(parts => parts.length === 2 && !!parts[0] && !/\s/.test(parts.join(''))) &&
    labels.length === new Set(labels.map(([key]) => key)).size;
}

function loadRules(key: string) {
  try {
    const raw = localStorage.getItem(key);
    const rules: Rule[] = JSON.parse(raw ?? '[]');
    if (Array.isArray(rules) && rules.every(validRule)) return { rules, raw, temporary: false };
  } catch { /* Malformed or inaccessible storage should never be overwritten. */ }
  return { rules: [] as Rule[], raw: null, temporary: true };
}

function indexes(clusters: Cluster[], subscriptions: Subscription[]) {
  const byId = new Map<string, Cluster | null>();
  const names = new Map<string, number>();
  for (const cluster of clusters) {
    if (cluster.clusterId) byId.set(cluster.clusterId, byId.has(cluster.clusterId) ? null : cluster);
    names.set(cluster.name, (names.get(cluster.name) ?? 0) + 1);
  }
  const apps = new Map<string, Subscription | null>();
  for (const sub of subscriptions) {
    if (!sub.namespace) continue;
    const key = fullName(sub);
    apps.set(key, apps.has(key) ? null : sub);
  }
  return { clusters, byId, names, apps };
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

// A legacy name-only binding cannot identify a cluster when a namesake
// exists, even if the other cluster is outside this rule's expected scope.
function coverage(expected: Cluster[], sub: Subscription | null | undefined, inventory: Inventory) {
  const raw = sub?.bindingClusters;
  const bindings = new Set(Array.isArray(raw) ? raw : []);
  const missing: Cluster[] = [], unknown: Cluster[] = [];
  const incomplete = !Array.isArray(raw) || (sub?.bindingClusterCount ?? 0) > bindings.size ||
    raw.some(key => typeof key !== 'string' || !/^([^/]+\/)?[^/]+$/.test(key));
  for (const c of expected) {
    const legacy = bindings.has(c.name);
    if ((c.namespace && bindings.has(fullName(c))) || (legacy && inventory.names.get(c.name) === 1)) continue;
    if (!c.namespace || incomplete || legacy) unknown.push(c);
    else missing.push(c);
  }
  return { missing, unknown, bound: expected.length - missing.length - unknown.length };
}

function Results({ rule, inventory }: { rule: Rule; inventory: Inventory }) {
  const { expected, unresolved } = scopeOf(rule, inventory);
  const total = expected.length + unresolved.length;
  if (!total) return <p className="cw-message">暂无符合范围的集群，请核对检查范围。</p>;
  return <ul className="cw-diag-list">{rule.subscriptions.map(key => {
    const sub = inventory.apps.get(key);
    const { missing, unknown, bound } = coverage(expected, sub, inventory);
    const uncertain = unknown.length + unresolved.length;
    return <li key={key}>
      <div className="cw-diag-line" style={{ flexWrap: 'wrap' }}>
        {sub ? <a className="inventory-link" href={pathForPage('propagation-status') + '?' + new URLSearchParams({ namespace: sub.namespace!, name: sub.name })}>
          {key}<ArrowUpRight size={14} aria-hidden="true" /></a> : <strong>{key}</strong>}
        <div className="cw-diag-meta">
          <strong>已绑定 {bound} / {total}</strong>
          {!!missing.length && <strong style={{ color: 'var(--danger)' }}>未绑定 {missing.length}</strong>}
          {!!uncertain && <span>未知 {uncertain}</span>}
        </div>
      </div>
      {!sub && <span className="cw-muted">未找到指定订阅或订阅身份不唯一。</span>}
      {!!unknown.length && sub && <span className="cw-muted">绑定名单缺失、不完整或集群名称有歧义。</span>}
      {!!missing.length && <div className="cw-diag-meta">未绑定
        {missing.map(c => <a key={fullName(c)} href={clusterURL(c)} className="inventory-link">{fullName(c)}</a>)}
      </div>}
      {!!uncertain && <div className="cw-diag-meta">待核对
        {unknown.map(c => <a key={fullName(c)} href={clusterURL(c)} className="inventory-link">{fullName(c)}</a>)}
        {unresolved.map(id => <span key={id}>注册 ID 缺失或重复 · {id}</span>)}
      </div>}
    </li>;
  })}</ul>;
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

function RuleEditor({ initial, inventory, onSave, onClose }: {
  initial: Rule; inventory: Inventory; onSave: (rule: Rule) => void; onClose: () => void;
}) {
  const [value, setValue] = useState(initial);
  const apps = new Map<string, string>(), sites = new Map<string, string>();
  for (const [key, sub] of inventory.apps) if (sub) apps.set(key, key);
  for (const [id, site] of inventory.byId) if (site) sites.set(id, fullName(site) + ' · ' + id);
  const { expected } = scopeOf(value, inventory);
  const ready = validRule(value);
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
      <span>{ready ? `当前匹配 ${expected.length} 个集群` : '填写名称、有效范围并选择至少一个订阅。标签用逗号分隔。'}</span>
      <div className="cw-options">
        <button type="button" onClick={onClose}>取消</button>
        <button type="button" disabled={!ready} onClick={() => onSave({ ...value, name: value.name.trim(), labels: value.scope === 'labels' ? value.labels : '', ids: value.scope === 'ids' ? value.ids : [] })}>保存到本机</button>
      </div>
    </footer>
  </section>;
}

function LocalChecks({ storageKey, inventory }: { storageKey: string; inventory: Inventory }) {
  const [snapshot, setSnapshot] = useState(() => loadRules(storageKey));
  const [editing, setEditing] = useState<number>();
  const [deleting, setDeleting] = useState<number>();
  const { rules, temporary } = snapshot;
  function persist(next: Rule[]) {
    const raw = JSON.stringify(next);
    try {
      if (temporary || localStorage.getItem(storageKey) !== snapshot.raw) throw new Error('Local rules changed');
      localStorage.setItem(storageKey, raw);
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
      <div className="cw-footer">按独立范围检查订阅绑定。资源是否就绪请查看分发回报。规则仅保存在本浏览器，按工作区和账号区分，不会修改调度或部署。</div>
      {temporary && <p className="cw-message cw-error" role="alert">本机存储不可用或已变更，修改仅在当前页面生效。</p>}
    </section>
    {editing !== undefined && <RuleEditor initial={rules[editing] ?? blank} inventory={inventory}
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
      <Results rule={rule} inventory={inventory} />
    </section>)}
  </div>;
}

export function CoverageChecks({ clusters, subscriptions, preferenceScope }: Sources) {
  if (clusters.error || subscriptions.error) return <p className="cw-message cw-error" role="alert">集群或订阅读取失败，无法检查覆盖范围。请刷新后重试。</p>;
  if (!clusters.data || !subscriptions.data) return <p role="status" className="cw-message">正在读取集群与订阅…</p>;
  const key = 'clusternet.coverage.v1.' + JSON.stringify([getBasePath(), preferenceScope]);
  return <LocalChecks key={key} storageKey={key} inventory={indexes(clusters.data, subscriptions.data)} />;
}
