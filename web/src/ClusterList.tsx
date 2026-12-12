import { ClusterProperties } from './ClusterProperties';
import { Fragment, useEffect, useId, useState, type ReactNode } from 'react';
import { ChevronDown, ChevronLeft, ChevronRight, Columns3, List, Monitor, SquareTerminal, Star, Terminal } from 'lucide-react';
import { clusterListHref } from './remoteDiagnosticsApi';
import type { Cluster, WorkspaceContext } from './api';
import { ClusterEvidence, ReportedTime } from './ClusterEvidence';
import { ClusterLabels } from './ClusterLabels';
import { ClusterOnboarding } from './ClusterOnboarding';
import { SiteNotes, type ClusterPreferences } from './ClusterPreferences';
import { ClusterScope } from './ClusterScope';
import { matchesCluster } from './clusterFiltering';
import { CopyButton } from './CopyButton';
import { formatQuantity } from './quantities';
import './clusters.css';

type ClusterListProps = {
  clusters: Cluster[];
  allClusters?: Cluster[];
  preferenceScope?: string;
  revision?: number;
  loading: boolean;
  error?: string;
  totalCount?: number;
  onClear?: () => void;
  labelEditing?: boolean;
  remoteDiagnostics?: boolean;
  hostConnections?: boolean;
  clusterPropertyEditing?: boolean;
  childKubectl?: WorkspaceContext['childKubectl'];
  onSaved?: () => void;
  params?: URLSearchParams;
  onQuery?: (updates: Record<string, string>) => void;
  preferences?: ClusterPreferences;
  renderDetails?: (cluster: Cluster) => ReactNode;
};

const pageSize = 20;
const settingsKey = 'clusternet.cluster-list.v1';
const defaults = { compact: true, version: true, capacity: false, observed: true, labels: true };
const columns = { version: '版本', capacity: '资源容量', observed: '最近状态观测', labels: '标签' };
const orderings = { attention: '异常优先', name: '名称顺序', oldest: '最早观测', newest: '最近观测' };
type Order = keyof typeof orderings;

function preferences() {
  const values = { ...defaults };
  try {
    const parsed = JSON.parse(localStorage.getItem(settingsKey) || '{}');
    for (const key of Object.keys(defaults) as (keyof typeof defaults)[]) {
      if (typeof parsed?.[key] === 'boolean') values[key] = parsed[key];
    }
  } catch { /* Storage can be disabled. */ }
  return values;
}

function compare(a: Cluster, b: Cluster, order: Order) {
  const alphabetic = a.name.localeCompare(b.name, undefined, { numeric: true }) || (a.namespace ?? '').localeCompare(b.namespace ?? '');
  if (order === 'name') return alphabetic;
  if (order === 'attention') return Number(a.online) - Number(b.online) || alphabetic;
  const left = Date.parse(a.lastObservedTime || '');
  const right = Date.parse(b.lastObservedTime || '');
  if (Number.isNaN(left) || Number.isNaN(right)) return Number(Number.isNaN(left)) - Number(Number.isNaN(right)) || alphabetic;
  return (order === 'newest' ? right - left : left - right) || alphabetic;
}

export function ClusterList({ clusters: source, allClusters, preferenceScope, revision, loading, error, totalCount, onClear, labelEditing = false,
  remoteDiagnostics = false, hostConnections = false, clusterPropertyEditing, childKubectl, onSaved, params, onQuery, renderDetails, preferences: sites }: ClusterListProps) {
  const [local, setLocal] = useState(() => new URLSearchParams());
  const state = params ?? local;
  const update = onQuery ?? ((updates: Record<string, string>) => {
    const next = new URLSearchParams(local);
    for (const [key, value] of Object.entries(updates)) value ? next.set(key, value) : next.delete(key);
    setLocal(next);
  });
  const expanded = state.get('inspect');
  const requestedPage = Number(state.get('page'));
  const sort = state.get('sort') as Order;
  const order = Object.prototype.hasOwnProperty.call(orderings, sort) ? sort : 'attention';
  const [columnsOpen, setColumnsOpen] = useState(false);
  const [settings, setSettings] = useState(preferences);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const interval = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(interval);
  }, []);
  function toggle(key: keyof typeof defaults) {
    const next = { ...settings, [key]: !settings[key] };
    setSettings(next);
    try { localStorage.setItem(settingsKey, JSON.stringify(next)); } catch { /* Use in-memory preferences. */ }
  }
  const idPrefix = useId();
  const total = totalCount ?? source.length;
  const clusters = source.filter(cluster => matchesCluster(state, cluster.name, cluster.namespace, cluster.clusterId));
  const numPages = Math.max(1, Math.ceil(clusters.length / pageSize));
  const page = Number.isSafeInteger(requestedPage) ? Math.min(Math.max(requestedPage, 1), numPages) : 1;
  function setPage(page: number) { update({ page: page === 1 ? '' : String(page), inspect: '' }); }
  const start = (page - 1) * pageSize;
  const showOperations = remoteDiagnostics || hostConnections || !!childKubectl;
  const rows = clusters.sort((a, b) => compare(a, b, order)).slice(start, start + pageSize);
  const columnKeys = Object.keys(columns) as (keyof typeof columns)[];
  const columnCount = 2 + Number(showOperations) + columnKeys.filter(key => settings[key]).length;

  if (loading) return <section className="cw-panel cw-message" role="status">正在加载子集群…</section>;
  if (error && totalCount === undefined && !source.length) {
    return <section className="cw-panel cw-message cw-error" role="alert">集群列表读取失败 · {error}</section>;
  }
  return (
    <section className={'cw-panel' + (settings.compact ? ' cw-compact' : '')} aria-labelledby="cluster-list-title">
      <header className="cw-section-title">
        <h2 id="cluster-list-title">子集群列表</h2>
        <span className="cw-count">{clusters.length < total ? `匹配 ${clusters.length} / 共 ${total} 个` : `共 ${total} 个`}</span>
        <ClusterScope params={state} onClear={() => update({ clusterName:'', clusterNamespace:'', clusterRef:'', page:'', inspect:'' })} />
        <div className="cw-options">
          <select aria-label="集群排序" value={order} onChange={e => update({ sort:e.target.value, page:'', inspect:'' })}>
            {Object.entries(orderings).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
          </select>
          <button type="button" aria-pressed={settings.compact} onClick={() => toggle('compact')}><List size={14} />紧凑模式</button>
          <button type="button" aria-expanded={columnsOpen} onClick={() => setColumnsOpen(!columnsOpen)}><Columns3 size={14} />列设置</button>
        </div>
      </header>
      {columnsOpen && <div className="cw-columns" role="group" aria-label="显示列">
        {columnKeys.map(key => <label key={key}><input type="checkbox" checked={settings[key]} onChange={() => toggle(key)} />{columns[key]}</label>)}
      </div>}
      {error && <p className="cw-message cw-error" role="alert">刷新失败，显示上次读取的数据 · {error}</p>}
      {clusters.length === 0 ? (
        <div className="cw-message" role="status">
          {total > 0 ? <>没有匹配当前条件的集群。{onClear && <button className="cw-clear" type="button" onClick={onClear}>清除筛选</button>}</> : '当前没有发现子集群'}
        </div>
      ) : (
        <>
          <div className="cw-table-viewport">
          <table className="cw-table" aria-labelledby="cluster-list-title">
            <thead><tr><th scope="col">集群 / 命名空间</th><th scope="col">状态</th>
              {columnKeys.map(key => settings[key] && <th key={key} scope="col">{columns[key]}</th>)}
              {showOperations && <th scope="col">远程运维</th>}</tr></thead>
            <tbody>
              {rows.map((cluster) => {
                const key = `${cluster.namespace ?? ''}/${cluster.name}`;
                const detailId = `${idPrefix}-${key}`;
                const isOpen = expanded === key;
                const profile = sites?.profile(cluster.uid);
                const labels = <ClusterLabels key={cluster.uid} cluster={cluster} editable={labelEditing} onSaved={onSaved} />;
                return <Fragment key={key}><tr className={isOpen ? 'cw-open' : 'cw-collapsed'}>
                  <th scope="row"><span className="cluster-name-line">
                    <button type="button" className="cluster-inspect" aria-expanded={isOpen} aria-controls={isOpen ? detailId : undefined}
                      aria-label={`${isOpen ? '收起' : '查看'} ${cluster.name} 的集群诊断`} onClick={() => update({ inspect: isOpen ? '' : key })}>
                      <ChevronDown size={14} aria-hidden="true" />{profile?.favorite && <Star aria-label="已收藏" size={13} fill="currentColor" className="cw-star"/>}
                      <strong>{cluster.name}</strong>
                    </button>
                    <CopyButton value={cluster.name} label={`复制集群名称 ${cluster.name}`} />
                  </span><small>{profile?.alias && <><b>{profile.alias}</b> · </>}{cluster.namespace || '集群级'}</small></th>
                  <td data-label="状态"><span className={`cw-state ${cluster.online ? 'cw-good' : cluster.status === 'Unknown' ? 'cw-warning' : 'cw-bad'}`}>
                    {cluster.online ? '在线' : cluster.status === 'Unknown' ? '状态未知' : '未就绪'}
                  </span></td>
                  {settings.version && <td data-label="版本" className="cw-secondary">{cluster.kubernetesVersion || '未上报'}
                    {cluster.agentVersion && <small>Agent {cluster.agentVersion}</small>}</td>}
                  {settings.capacity && <td data-label="资源容量" className="cw-secondary">
                    {formatQuantity('cpu', cluster.evidence?.capacity?.cpu)}
                    <small>{formatQuantity('memory', cluster.evidence?.capacity?.memory)}</small></td>}
                  {settings.observed && <td data-label="最近状态观测"><ReportedTime value={cluster.lastObservedTime} now={now} /></td>}
                  {settings.labels && <td data-label="标签" className="cw-secondary">{labels}</td>}
                  {showOperations && <td data-label="远程运维" className="cw-secondary">{cluster.clusterId
                    ? <div className="cluster-operations">
                      {childKubectl && <a href={clusterListHref('kubectl', cluster.clusterId)} aria-label={'在 ' + cluster.name + ' 上运行 kubectl 命令'}
                        aria-description={childKubectl === 'readwrite' ? '允许写操作' : '只读'}>
                        <SquareTerminal size={14} aria-hidden="true" />kubectl 命令
                        <span className={childKubectl === 'readwrite' ? 'cw-write' : 'cw-muted'}>{childKubectl === 'readwrite' ? '可写' : '只读'}</span></a>}
                      {remoteDiagnostics && !childKubectl && <a href={clusterListHref('terminal', cluster.clusterId)} aria-label={cluster.name + ' 的 kubectl 命令窗口'}>
                        <Terminal size={14} aria-hidden="true" />kubectl 只读</a>}
                      {hostConnections && <a href={clusterListHref('hosts', cluster.clusterId)} aria-label={cluster.name + ' 的主机连接'}>
                        <Monitor size={14} aria-hidden="true" />主机连接</a>}
                    </div> : <small>缺少注册 ID</small>}</td>}
                </tr>
                {isOpen && <tr className="cluster-detail-row" id={detailId}><td colSpan={columnCount}>
                  {!settings.labels && <div className="cw-inline-labels">{labels}</div>}
                  <div className="cw-dossier">
                    <ClusterOnboarding cluster={cluster} allClusters={allClusters} preferenceScope={preferenceScope} revision={revision} sourceError={error} onRefresh={onSaved}/>
                    {clusterPropertyEditing && <ClusterProperties cluster={cluster} onSaved={onSaved}/>}
                    {sites && cluster.uid && <SiteNotes key={JSON.stringify([sites.key,cluster.uid])} preferences={sites} uid={cluster.uid} />}
                  </div>
                  <ClusterEvidence cluster={cluster} remoteDiagnostics={remoteDiagnostics} />
                  {renderDetails?.(cluster)}
                </td></tr>}
                </Fragment>;
              })}
            </tbody>
          </table>
          </div>
          {numPages > 1 && (
            <footer className="cw-footer">
              <span aria-live="polite">显示 {start + 1}–{start + rows.length} / 共 {clusters.length} 项</span>
              <nav className="cw-paging" aria-label="集群分页">
                <button type="button" disabled={page === 1} onClick={() => setPage(page - 1)}><ChevronLeft size={14} />上一页</button>
                <span>{page} / {numPages}</span>
                <button type="button" disabled={page === numPages} onClick={() => setPage(page + 1)}>下一页<ChevronRight size={14} /></button>
              </nav>
            </footer>
          )}
        </>
      )}
    </section>
  );
}
