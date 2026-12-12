import { WorkspaceLink } from './WorkspaceLink';
import { useCallback, useMemo, useState, type ReactNode } from 'react';
import { Boxes, ChevronDown, GitCompareArrows, Layers, type LucideIcon } from 'lucide-react';
import {
  fetchClusterApplications, fetchClusterGlobalizations, fetchHelmReleases, fetchLocalizations,
  type Cluster, type ClusterApplication, type Feed, type HelmRelease, type OverrideResource, type SubscriptionDetail,
} from './api';
import { clusterRows, comparisonRows, feedMatches, instanceKey, missingApplicationReports, qualified } from './applicationRelationsModel';
import { releasePhaseGroup, releasePhaseLabel } from './releasePhase';
import { pathForPage } from './routing';
import { useResource, type DataResult } from './useResource';
import './applicationRelations.css';

// Mount expensive reads only when the operator requests them.
function Panel({ icon: Icon, title, children }: { icon: LucideIcon; title: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return <section className="relation-panel">
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
      <Icon size={16} aria-hidden="true" />{title}<ChevronDown size={15} aria-hidden="true" />
    </button>
    {open && <div className="relation-body">{children}</div>}
  </section>;
}

function Notice({ result, label }: { result: DataResult<unknown>; label: string }) {
  if (result.error) return <p className="relation-warning" role="alert">{label}未知 · {result.error}</p>;
  if (result.loading) return <p role="status">正在读取{label}…</p>;
  return null;
}

export function ReleaseLink({ release }: { release: HelmRelease }) {
  const params = new URLSearchParams({ namespace: release.namespace || '', name:release.name });
  return <WorkspaceLink className="inventory-link" href={pathForPage('releases') + '?' + params}>
    {instanceKey(release) || qualified(release)} · {releasePhaseLabel(release.phase)}
  </WorkspaceLink>;
}

function FeedEvidence({ application }: { application: ClusterApplication }) {
  const { feeds, bound, feedReports, unattributedFeeds } = application;
  if (!feeds?.length) return <span>未提供资源清单</span>;
  return <ul>{feeds.map((feed, i) => {
    const matches = feedReports?.filter(r => feedMatches(feed, r)) || [];
    const uncertain = unattributedFeeds?.some(r => feedMatches(feed, r)) || matches.length > 1;
    const report = matches[0];
    const ready = report?.replicaStatus?.readyReplicas;
    const replicas = report?.replicaStatus?.replicas;
    const noneReady = ready === 0 && replicas != null && replicas > 0;
    const status = !feed.name || !feed.apiVersion || !feed.kind ? '身份信息不足' : uncertain ? '归属待确认' : report ? (
      report.available == null ? '同步状态未知' : report.available ? '已同步' : '未同步'
    ) : bound == null ? '绑定未知' : bound ? '未回报' : '尚未绑定';
    return <li key={i}>
      {feed.kind} · {qualified(feed)} <span data-phase={!uncertain && (report?.available === false || noneReady) ? 'failed' : ''}>
        {status}{!uncertain && ready != null ? ' · 就绪 ' + ready : ''}
        {!uncertain && ready != null && replicas != null ? ' / ' + replicas : ''}
      </span>
    </li>;
  })}</ul>;
}

type ClusterProps = { cluster: Cluster; revision?: number };
export function ClusterApplications({ cluster, revision }: ClusterProps) {
  return <Panel icon={Boxes} title="应用">{cluster.namespace
    ? <Applications key={cluster.uid || qualified(cluster)} cluster={cluster} revision={revision} />
    : <p>缺少集群命名空间，无法确认应用归属。</p>}
  </Panel>;
}

function Applications({ cluster, revision = 0 }: ClusterProps) {
  const [filter,setFilter] = useState('all');
  const load = useCallback((signal: AbortSignal) => fetchClusterApplications(cluster.namespace!, cluster.name, cluster.uid, signal),
    [cluster.namespace, cluster.name, cluster.uid]);
  const apps = useResource(load, true, revision);
  const releases = useResource(fetchHelmReleases, true, revision);
  const { related, unresolved, uncertain, unlinked } = useMemo(() =>
    clusterRows(cluster, apps.error ? [] : apps.data ?? [], releases.error ? [] : releases.data ?? []),
    [cluster, apps.error, apps.data, releases.error, releases.data]);
  const visible = related.filter(app => {
    switch (filter) {
      case 'candidate': return app.matched && app.bound === false;
      case 'changed': return app.bound && app.matched === false;
      case 'missing': return missingApplicationReports(app);
      case 'failed': return app.records.some(r => releasePhaseGroup(r.phase) === 'failed');
      default: return true;
    }
  });
  const standalone = unlinked.filter(r => filter === 'all' || (filter === 'failed' && releasePhaseGroup(r.phase) === 'failed'));
  return <>
    <div className="relation-controls">
      <select aria-label="筛选集群应用" value={filter} onChange={e => setFilter(e.target.value)}>
        <option value="all">全部关联订阅</option><option value="candidate">匹配未绑定</option>
        <option value="changed">已绑定但标签不匹配</option><option value="missing">已绑定未回报</option>
        <option value="failed">发布失败</option>
      </select>
      <span>按当前标签、实际绑定及 Helm 记录关联。已同步仅表示收到资源状态，工作负载是否就绪请核对副本数。</span>
    </div>
    <Notice result={apps} label="订阅和资源回报" />
    <Notice result={releases} label="Helm 发布" />
    {!visible.length && !standalone.length && !apps.loading && !releases.loading && !apps.error && !releases.error &&
      <p>没有符合条件的关联应用。</p>}
    {visible.map(app => {
      const params = new URLSearchParams({ namespace:app.namespace!, name:app.name });
      return <div key={qualified(app)} className="relation-application">
        <div>{app.namespace ? <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status') + '?' + params}>{qualified(app)}</WorkspaceLink> :
          <strong>{app.name} · 订阅命名空间未知</strong>}
          <small>{app.matched == null ? '标签未知' : app.matched ? '标签匹配' : '标签不匹配'} · {app.bound == null ? '绑定未知' : app.bound ? '已绑定' : '未绑定'}</small>
        </div>
        <FeedEvidence application={app}/>
        <div>{app.records.map(r => <ReleaseLink key={qualified(r)} release={r} />)}
          {!app.records.length && app.feeds?.some(f => f.kind === 'HelmChart') &&
            <small>{releases.error || releases.loading || uncertain.length ? 'Helm 记录待确认' : '暂无 Helm 记录'}</small>}</div>
      </div>;
    })}
    {standalone.length > 0 && <div className="relation-extra">未关联到当前订阅的 Helm 发布
      {standalone.map(r => <ReleaseLink key={qualified(r)} release={r} />)}</div>}
    {!!uncertain.length && <p>{uncertain.length} 条发布缺少集群标识或身份冲突，未关联。</p>}
    {!!unresolved.length && <details><summary>{unresolved.length} 个订阅缺少完整选择器或绑定信息，关联未知</summary>
      <ul>{unresolved.map(a => <li key={qualified(a)}>{qualified(a)}</li>)}</ul></details>}
  </>;
}

type SubscriptionProps = { detail: SubscriptionDetail; revision?: number };
export function SubscriptionRelations({ detail, revision }: SubscriptionProps) {
  const helm = detail.feeds?.some(f => f.kind === 'HelmChart') || detail.summary.feedKinds?.includes('HelmChart');
  if (!detail.targetClusters?.length) return null;
  return <div className="subscription-relations" key={detail.summary.uid || qualified(detail.summary)}>
    {helm && <Panel title="Helm 发布对比" icon={GitCompareArrows}><Compare detail={detail} revision={revision}/></Panel>}
    {!!detail.feeds?.length && <Panel title="覆盖规则" icon={Layers}><Overrides detail={detail} revision={revision}/></Panel>}
  </div>;
}

function lastDeployment(value?: string) {
  if (!value || Number.isNaN(Date.parse(value))) return '未知';
  return new Date(value).toLocaleString('zh-CN', { hour12: false });
}

function Compare({ detail, revision = 0 }: SubscriptionProps) {
  const [filter,setFilter] = useState('all');
  const [selected,setSelected] = useState('');
  const releases = useResource(fetchHelmReleases, true, revision);
  const all = useMemo(() => comparisonRows(detail,releases.data ?? []), [detail,releases.data]);
  const instances = [...new Set(all.flatMap(row => row.release ? [instanceKey(row.release)] : []))];
  const instance = instances.includes(selected) ? selected : '';
  const rows = (instance ? comparisonRows(detail,releases.data ?? [],instance) : all).filter(row => {
    if (filter === 'failed') return releasePhaseGroup(row.release?.phase) === 'failed';
    if (filter === 'different') return row.different;
    if (filter === 'missing') return row.missing;
    if (filter === 'uncertain') return !!row.issue && !row.missing;
    return true;
  });
  if (releases.error || !releases.data) return <Notice result={releases} label="Helm 发布" />;
  return <>
    <div className="relation-controls">
      <select aria-label="筛选 Helm 实例" value={instance} onChange={e => setSelected(e.target.value)}>
        <option value="">全部 Helm 实例</option>{instances.map(id => <option key={id}>{id}</option>)}
      </select>
      <select aria-label="筛选发布目标" value={filter} onChange={e => setFilter(e.target.value)}>
        <option value="all">全部目标</option><option value="different">目标版本差异</option>
        <option value="failed">发布失败</option><option value="missing">无发布记录</option><option value="uncertain">归属待确认</option>
      </select>
    </div>
    <p>按安装命名空间和 Helm 实例名对比。目标版本取自 HelmRelease.spec.version，修订号取自 status.version。实际安装版本未核实。</p>
    {rows.length ? <div className="relation-scroll"><table aria-label="Helm 跨集群对比">
      <thead><tr><th>目标集群</th><th>安装命名空间 / 实例</th><th>目标 Chart 版本</th><th>阶段</th><th>修订号</th><th>最近部署</th></tr></thead>
      <tbody>{rows.map(({ target, release:r, issue, different }, index) => <tr key={index}>
        <th scope="row">{qualified(target)}</th>
        {r ? <>
          <td data-label="安装命名空间 / 实例"><WorkspaceLink className="inventory-link" href={pathForPage('releases') + '?' + new URLSearchParams({ namespace:r.namespace!,name:r.name })}>{instanceKey(r)}</WorkspaceLink></td>
          <td data-label="目标 Chart 版本" data-phase={different ? 'different' : ''}>{r.chartVersion || '未知'}</td>
          <td data-label="阶段" data-phase={releasePhaseGroup(r.phase)}>{releasePhaseLabel(r.phase)}</td>
          <td data-label="修订号">{r.revision ?? '未知'}</td><td data-label="最近部署">{lastDeployment(r.lastDeployed)}</td>
        </> : <td colSpan={5}>{issue}</td>}
      </tr>)}</tbody>
    </table></div> : <p>没有符合条件的目标。</p>}
  </>;
}

function Overrides({ detail, revision = 0 }: SubscriptionProps) {
  const [targetID, setTarget] = useState('');
  const [resourceID, setResource] = useState('');
  const target = detail.targetClusters.find(t => qualified(t) === targetID) || detail.targetClusters[0];
  const feedID = (f:Feed) => [f.apiVersion,f.kind,qualified(f)].join(' · ');
  const resource = detail.feeds.find(f => feedID(f) === resourceID) || detail.feeds[0];
  return <>
    <div className="relation-controls">
      <select aria-label="选择覆盖资源" value={feedID(resource)} onChange={e => setResource(e.target.value)}>
        {detail.feeds.map((f,i) => <option key={i}>{feedID(f)}</option>)}
      </select>
      <select aria-label="选择覆盖目标" value={qualified(target)} onChange={e => setTarget(e.target.value)}>
        {detail.targetClusters.map(t => <option key={qualified(t)}>{qualified(t)}</option>)}
      </select>
    </div>
    <p className="relation-current">当前资源 · {feedID(resource)}</p>
    <OverrideMatches target={target} resource={resource} revision={revision}/>
  </>;
}

export function OverrideMatches({target,resource,revision}:{
  target:Pick<Cluster,'namespace'|'name'>; resource:Feed; revision:number;
}) {
  const load = useCallback((signal:AbortSignal) => fetchClusterGlobalizations(target.namespace!, target.name, signal),
    [target.namespace, target.name]);
  const globals = useResource(load, !!target.namespace, revision);
  const locals = useResource(fetchLocalizations, !!target.namespace, revision);
  return <>
    {!target.namespace || !resource.apiVersion || !resource.kind || !resource.name ?
      <p>资源身份或集群专属命名空间不完整，无法确认覆盖关系。</p> : <>
        <p>按当前配置匹配，阶段内优先级由低到高。ApplyLater 在新建对象或相关对象下次更新时应用，ApplyNow 请求立即应用。缺少逐条应用回报，实际生效情况未知。</p>
        <div className="relation-stages">
          <Stage result={globals} feed={resource} />
          <Stage result={locals} feed={resource} namespace={target.namespace} />
        </div>
      </>}
  </>;
}

function Stage({result,feed,namespace}:{result:DataResult<OverrideResource[]>;feed:Feed;namespace?:string}) {
  const name = namespace ? '② 局部覆盖 · Localization' : '① 全局覆盖 · Globalization';
  const scope = (result.data || []).filter(r => !namespace || r.namespace === namespace);
  const rules = scope.filter(r => feedMatches(feed, r.feed)).sort((a,b) => (a.priority ?? Infinity) - (b.priority ?? Infinity));
  const incomplete = scope.filter(r => !r.feed?.name || !r.feed?.kind || !r.feed?.apiVersion).length;
  const missingPriority = rules.some(r => r.priority == null);
  return <section>
    <h4>{name}</h4>
    <Notice result={result} label="覆盖规则" />
    {result.data && !result.error && <>
      {!rules.length && <p>未发现可确认的关联规则。</p>}
      {incomplete > 0 && <p>{incomplete} 条规则的资源标识不完整。</p>}
      {rules.map(rule => {
        const params = new URLSearchParams({view:namespace ? 'localizations':'globalizations',resource: (rule.namespace || '')+'/'+rule.name});
        const uncertain = missingPriority || rules.some(r => r !== rule && r.priority === rule.priority);
        return <div key={qualified(rule)} className="relation-rule">
          <WorkspaceLink className="inventory-link" href={pathForPage('subscriptions')+'?'+params}>{qualified(rule)}</WorkspaceLink>
          <small>优先级 {rule.priority ?? '未知'} · {rule.policy || '策略未知'}{uncertain && ' · 顺序未确定'}</small>
          <p>{namespace ? '专属命名空间匹配 · '+namespace : rule.invalidSelector ? '选择器无法解析，匹配未知' :
            rule.clusterSelector ? '集群标签满足 '+rule.clusterSelector : '适用于全部集群'}</p>
          {rule.rules?.map((patch,i) => <small key={i}>{patch.name || '未命名'} · {patch.type || '未知类型'} · {patch.fields?.join('、') || '影响字段未知'}</small>)}
        </div>;
      })}
    </>}
  </section>;
}
