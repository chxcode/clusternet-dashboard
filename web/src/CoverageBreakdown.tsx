import { WorkspaceLink } from './WorkspaceLink';
import { useCallback, useMemo, useState } from 'react';
import { fetchSubscriptionDetail, type Cluster, type Subscription, type SubscriptionDetail } from './api';
import { qualified } from './applicationRelationsModel';
import { clusterURL } from './clusterFiltering';
import { auditEvidence, bindingFor, inspectSubscription, issueLabels, type Evidence, type Issue } from './coverageEvidence';
import { FeedReports } from './SubscriptionDetail';
import { pathForPage } from './routing';
import { useResource } from './useResource';
import './coverage.css';

type App = {key:string; sub?:Subscription | null};
type Props = {
  apps:App[];
  clusters:Cluster[];
  expected:Cluster[];
  visible:Cluster[];
  total:number;
  groupName?:string;
  revision?:number;
};

type Request = Pick<Subscription,'name' | 'namespace' | 'uid'> & {bindings:string};
type Result = {detail?:SubscriptionDetail; error?:string};

function bindingSignature(sub:Subscription) {
  return JSON.stringify([sub.bindingClusterCount,Array.isArray(sub.bindingClusters) ? [...sub.bindingClusters].sort() : null]);
}

// Bound concurrent reads by subscriptions, never by the number of sites.
async function loadDetails(pending: Request[], signal:AbortSignal) {
  const results = new Map<string,Result>();
  async function read() {
    while (!signal.aborted && pending.length) {
      const sub = pending.pop()!;
      const key = qualified(sub);
      try {
        const detail = await fetchSubscriptionDetail(sub.namespace!,sub.name,signal);
        if (qualified(detail.summary) !== key || (sub.uid && detail.summary.uid !== sub.uid)) {
          throw new Error('订阅身份已变更，请刷新');
        }
        if (bindingSignature(detail.summary) !== sub.bindings) {
          throw new Error('绑定信息已变化，请刷新后重新检查');
        }
        results.set(key,{detail});
      } catch (error) {
        results.set(key,{error:error instanceof Error ? error.message : '读取失败'});
      }
    }
  }
  await Promise.all(Array.from({length:Math.min(pending.length,4)},read));
  return results;
}

export function EvidenceLine({value}:{value:Evidence}) {
  return <div className="audit-proof">
    <span data-alert={value.matched === false}>{value.matched == null ? '标签匹配未知' : value.matched ? '标签匹配' : '标签未匹配'}</span>
    <span data-alert={value.bound === false}>{value.bound == null ? '绑定未知' : value.bound ? '已绑定' : '未绑定'}</span>
    <span data-alert={!!value.report?.partial || value.issues.includes('noReport') || value.issues.includes('unsynced')}>{value.sync}</span>
    <span data-alert={value.issues.includes('notReady')}>{value.readiness}</span>
  </div>;
}

const options = Object.entries(issueLabels) as [Issue,string][];
const pageSize = 20;

export function CoverageBreakdown({apps,clusters,expected,visible,total,groupName,revision=0}:Props) {
  const [filter,setFilter] = useState<Issue | 'all' | 'problems'>('all');
  const [page,setPage] = useState(0);
  const query = JSON.stringify(apps.flatMap(({sub}) => sub ? [{
    namespace:sub.namespace,name:sub.name,uid:sub.uid,bindings:bindingSignature(sub),
  }] : []));
  const load = useCallback((signal:AbortSignal) => loadDetails(JSON.parse(query),signal),[query]);
  const result = useResource(load, true, revision);
  const inspections = useMemo(()=>apps.flatMap(({key,sub}) => {
    const detail = result.data?.get(key)?.detail;
    const inspect = detail && inspectSubscription(clusters,detail);
    const bound = bindingFor(clusters,sub);
    return expected.map(site => ({site,key,sub,value:inspect?.(site) ?? auditEvidence(undefined,bound(site))}));
  }),[apps,clusters,expected,result.data]);
  if (result.error) return <p className="cw-message cw-error" role="alert">回报未知 · {result.error}</p>;
  if (result.loading || !result.data) return <p className="cw-message" role="status">正在核对站点…</p>;
  const problems = new Set<string>(), uncertain = new Set<string>();
  const members = new Set(visible);
  const rows = inspections.filter(({site,value}) => {
    const problem = value.issues.some(issue => issue !== 'unknown');
    if (problem) problems.add(qualified(site));
    if (value.issues.includes('unknown')) uncertain.add(qualified(site));
    return members.has(site) && (filter === 'all' || (filter === 'problems' ? problem : value.issues.includes(filter)));
  });
  const pages = Math.max(1,Math.ceil(rows.length / pageSize));
  const current = Math.min(page, pages-1);
  return <div className="audit-breakdown">
    <div className="cw-footer">
      <div className="cw-diag-meta">
        <span>全量</span>
        <strong>异常站点 {problems.size} / {total}</strong>
        <span>待核实 {uncertain.size + total - expected.length}</span>
        {groupName && <span>当前查看 {groupName} · 异常 {visible.filter(c=>problems.has(qualified(c))).length} / {visible.length}</span>}
      </div>
      <select aria-label="按异常类型筛选" value={filter} onChange={e=>{setFilter(e.target.value as typeof filter);setPage(0);}}>
        <option value="all">全部站点与订阅</option>
        <option value="problems">仅看异常</option>
        {options.map(([key,label])=><option key={key} value={key}>{label}</option>)}
      </select>
    </div>
    {[...result.data].map(([key,{error}]) => error &&
      <p key={key} className="cw-message cw-error">{key} · 选择器与回报未知 · {error}</p>)}
    <p className="audit-caption">依次为标签、绑定、资源回报、工作负载就绪。选择器缺失或无效时匹配未知。异常和待核实分别按站点去重，可重叠。</p>
    {!rows.length && <p className="cw-message">当前范围没有符合筛选的记录。</p>}
    {rows.slice(current*pageSize,(current+1)*pageSize).map(({site,key,sub,value}) =>
      <article className="audit-row" key={key+'|'+qualified(site)}>
        <div className="audit-site">
          <WorkspaceLink className="inventory-link" href={clusterURL(site)}>{qualified(site)}</WorkspaceLink>
          {sub ? <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status')+'?'+new URLSearchParams({namespace:sub.namespace!,name:sub.name})}>{key}</WorkspaceLink> : key}
        </div>
        <EvidenceLine value={value}/>
        {value.report && <details><summary>资源回报</summary>
          <FeedReports name={site.name} feeds={value.feeds} report={value.report}/>
        </details>}
      </article>)}
    {pages>1 && <div className="cw-footer">
      <span>{rows.length} 条记录</span>
      <nav className="cw-paging" aria-label="站点检查分页">
        <button type="button" disabled={!current} onClick={()=>setPage(current-1)}>上一页</button>
        <span>{current+1} / {pages}</span>
        <button type="button" disabled={current+1===pages} onClick={()=>setPage(current+1)}>下一页</button>
      </nav>
    </div>}
  </div>;
}
