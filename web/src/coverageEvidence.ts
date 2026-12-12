import type { Cluster, ClusterApplication, Feed, Subscription, SubscriptionDetail, SubscriptionTargetCluster } from './api';
import { qualified } from './applicationRelationsModel';
import { feedKey, targetReport } from './propagationFiltering';

export const issueLabels = {
  unmatched: '标签未匹配', unbound: '匹配但未绑定', noReport: '已绑定未回报', partial: '部分资源缺报',
  unsynced: '状态未同步', notReady: '已回报未就绪', unknown: '待核实',
};
export type Issue = keyof typeof issueLabels;
export type Evidence = {
  matched?: boolean;
  bound?: boolean;
  sync: string;
  readiness: string;
  issues: Issue[];
  report?: ReturnType<typeof targetReport>;
  feeds: Feed[];
};

// Use the same Feed membership and attribution as the delivery matrix. A
// successful sync is independent from the number of ready workload replicas.
export function auditEvidence(matched?: boolean, bound?: boolean, feeds: Feed[] = [], target?: SubscriptionTargetCluster): Evidence {
  const issues = new Set<Issue>();
  if (matched === false) issues.add('unmatched');
  if (matched === true && bound === false) issues.add('unbound');
  if (matched == null || bound == null) issues.add('unknown');
  const pending = bound === false ? '未执行' : '未知';
  if (!bound) return {matched, bound, feeds, sync:pending, readiness:pending, issues:[...issues]};
  if (!target || !feeds.length || feeds.some(f => !f.apiVersion || !f.name || !f.kind) ||
    new Set(feeds.map(feedKey)).size !== feeds.length) {
    issues.add('unknown');
    return {matched, bound, feeds, sync:target ? '未知 · 资源清单缺失或有歧义' : '未知 · 目标缺失或身份冲突',
      readiness:'未知', issues:[...issues]};
  }
  const report = targetReport(target, feeds);
  if (!report.observed && !report.ambiguous) issues.add('noReport');
  if (report.partial) issues.add('partial');
  if (report.unavailable) issues.add('unsynced');
  if (report.ambiguous || report.unknown || (report.legacy && feeds.length !== 1)) issues.add('unknown');
  const shortfalls: string[] = [];
  let measured = 0, inactive = 0, ancillary = 0, inconsistent = false;
  for (const feed of feeds) {
    const key = feedKey(feed);
    if (report.unassigned.has(key)) continue;
    // These feeds do not expose workload replica counts. Keep checking
    // their sync state without penalizing a healthy Deployment beside them.
    if (feed.apiVersion === 'v1' && ['ConfigMap','Secret','Service','Namespace','ServiceAccount'].includes(feed.kind!) &&
      (report.current.has(key) || report.legacy)) { ancillary++; continue; }
    const replicas = report.legacy && feeds.length === 1 ? target.replicaStatus : report.current.get(key)?.replicaStatus;
    if (!replicas) continue;
    // replicas counts existing pods. unavailableReplicas can also include
    // pods that have not been created, even when every existing pod is ready.
    const {replicas: reported, readyReplicas: ready, unavailableReplicas: unavailable} = replicas;
    if (Number.isInteger(unavailable) && unavailable > 0) shortfalls.push('不可用副本 ' + unavailable);
    if ([reported,ready,unavailable].some(n=>n != null && (!Number.isInteger(n) || n<0)) ||
        (ready != null && reported != null && ready > reported)) {
      inconsistent = true;
      continue;
    }
    if (unavailable > 0) { measured++; continue; }
    if (reported === 0) { inactive++; continue; }
    if (reported == null || ready == null) continue;
    measured++;
    if (ready < reported) shortfalls.push(ready + '/' + reported);
  }
  const missingMetrics = measured + inactive + ancillary < (report.legacy ? 1 : report.current.size);
  if (missingMetrics || inactive || inconsistent) issues.add('unknown');
  if (shortfalls.length) issues.add('notReady');
  let readiness = '未知';
  if (shortfalls.length) readiness = '未就绪 · ' + shortfalls.join('、');
  else if (!report.observed && !report.ambiguous) readiness = '待回报';
  else if (inconsistent) readiness = '未知 · 副本计数冲突';
  else if (missingMetrics) readiness = '未知 · 缺就绪指标';
  else if (inactive) readiness = '待核实 · 上报副本数为 0';
  else if (report.full) readiness = measured ? '已就绪' : '不适用 · 无副本指标';
  return {matched, bound, feeds, sync:report.label, readiness, issues:[...issues], report};
}

export function inspectApplication(app?: ClusterApplication, uniqueIdentity = true) {
  if (!app) return auditEvidence();
  if (!uniqueIdentity) return auditEvidence(app.matched,app.bound);
  return auditEvidence(app.matched, app.bound, app.feeds ?? [], {
    name:app.name, status:'Unknown', online:false, observed:!!app.feedReports?.length,
    feedReports:app.feedReports, unattributedFeeds:app.unattributedFeeds,
  });
}

function indexUnique<T>(values: T[], key: (v:T) => string) {
  const index = new Map<string, T | null>();
  for (const value of values) {
    const id = key(value);
    index.set(id,index.has(id) ? null : value);
  }
  return index;
}

// The report contains a cluster name and optional registration ID, not the
// parent's namespace. Namespace-qualified bindings can still be unambiguous.
export function reportIdentity(clusters:Cluster[]) {
  const byId = indexUnique(clusters,c=>c.clusterId ?? '');
  const byName = indexUnique(clusters,c=>c.name);
  return (site:Cluster) => {
    const candidate = site.clusterId ? byId.get(site.clusterId) : byName.get(site.name);
    return !!candidate && qualified(candidate) === qualified(site) && candidate.uid === site.uid;
  };
}

// Use the entire inventory for legacy identities, even if only one namesake
// is included in the selected group or expected by this rule.
export function bindingFor(clusters: Cluster[], sub?: Subscription | null) {
  const raw = sub?.bindingClusters;
  const bindings = new Set(Array.isArray(raw) ? raw : []);
  const incomplete = !Array.isArray(raw) || (sub?.bindingClusterCount != null && sub.bindingClusterCount !== bindings.size) ||
    raw.some(key => typeof key !== 'string' || !/^([^/]+\/)?[^/]+$/.test(key));
  const byName = indexUnique(clusters,c => c.name);
  return (site:Cluster) => {
    if (site.namespace && bindings.has(qualified(site))) return true;
    if (bindings.has(site.name)) return byName.get(site.name) ? true : undefined;
    return !site.namespace || incomplete ? undefined : false;
  };
}

export function inspectSubscription(clusters: Cluster[], detail: SubscriptionDetail) {
  const {coverage, summary, targetClusters, feeds} = detail;
  const matches = indexUnique(coverage?.matchedTargets ?? [],qualified);
  const complete = coverage?.labelMatchedClusters === matches.size && coverage.registeredClusters === clusters.length;
  const byName = indexUnique(clusters,c => c.name);
  const targets = indexUnique(targetClusters ?? [],t => t.namespace ? qualified(t) : qualified(byName.get(t.name) || t));
  const bound = bindingFor(clusters,summary);
  const unique = reportIdentity(clusters);
  return (site: Cluster) => {
    const key = qualified(site);
    const match = matches.get(key);
    if (match === null || (match?.uid && match.uid !== site.uid)) return auditEvidence(undefined,bound(site));
    const matched = match ? true : complete ? false : undefined;
    const target = targets.get(key);
    return auditEvidence(matched, bound(site), feeds ?? [],
      target && unique(site) && (!target.clusterId || target.clusterId === site.clusterId) ? target : undefined);
  };
}
