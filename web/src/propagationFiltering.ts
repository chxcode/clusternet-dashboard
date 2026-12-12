import type { Feed, SubscriptionTargetCluster, TargetFeedReport } from './api';

export const filterLabels = {
  all: '全部目标集群',
  attention: '仅看异常与待确认',
  unavailable: '状态未同步',
  'not-ready': '就绪副本为 0',
  partial: '部分资源未回报',
  'availability-unknown': '同步状态未知',
  ambiguous: '回报归属待确认',
  observed: '已回报（含部分回报）',
  'not-observed': '全部未回报',
  'online-not-observed': '在线但全部未回报',
  offline: '集群未就绪',
  unknown: '集群连接状态未知',
};
export type PropagationFilter = keyof typeof filterLabels;
export const propagationFilters = Object.keys(filterLabels) as PropagationFilter[];

export function targetConnectivity(cluster: SubscriptionTargetCluster): 'online' | 'offline' | 'unknown' {
  if (cluster.online) return 'online';
  return cluster.status.toLowerCase() === 'unknown' ? 'unknown' : 'offline';
}

export function feedKey(feed: Feed) {
  return JSON.stringify([feed.apiVersion || '', feed.kind || '', feed.namespace || '', feed.name || '']);
}

// In Subscription reports, available describes status synchronization, not application health.
export const statusLabels = { good: '已同步', bad: '未同步', unknown: '同步状态未知', missing: '未回报', ambiguous: '归属待确认' };
type State = keyof typeof statusLabels;

function status(available?: boolean): State {
  return available == null ? 'unknown' : available ? 'good' : 'bad';
}

function hasZeroReady(replicas?: Record<string, number>) {
  return !!replicas && replicas.replicas > 0 && replicas.readyReplicas === 0;
}

export function targetReport(target: SubscriptionTargetCluster, feeds: Feed[]) {
  const reports = target.feedReports ?? [];
  const uncertain = target.unattributedFeeds ?? [];
  const legacy = target.observed && !reports.length && !uncertain.length;
  const declared = new Map(feeds.map(feed => [feedKey(feed), feed]));
  const current = new Map<string, TargetFeedReport>();
  const unassigned = new Map<string, Feed>();
  const byResource = new Map<string, State>();
  const zeroReady = new Set<string>();

  // During a feed replacement the controller may still expose old status entries.
  // Never use target.observed as a fallback after removing those entries.
  for (const item of reports) {
    const key = feedKey(item);
    if (declared.size && !declared.has(key)) continue;
    if (current.has(key)) unassigned.set(key, item);
    else current.set(key, item);
  }
  for (const item of uncertain) {
    const key = feedKey(item);
    if (!declared.size || declared.has(key)) unassigned.set(key, item);
  }
  for (const [key, item] of current) {
    if (unassigned.has(key)) continue;
    byResource.set(key, status(item.available));
    if (hasZeroReady(item.replicaStatus)) zeroReady.add(key);
  }
  for (const key of unassigned.keys()) byResource.set(key, 'ambiguous');
  for (const key of declared.keys()) {
    if (byResource.has(key)) continue;
    if (!legacy) byResource.set(key, 'missing');
    else {
      // Older APIs can report a target without any per-resource breakdown.
      byResource.set(key, declared.size === 1 ? status(target.available) : 'unknown');
      if (declared.size === 1 && hasZeroReady(target.replicaStatus)) zeroReady.add(key);
    }
  }

  const counts = { good: 0, bad: 0, unknown: 0, missing: 0, ambiguous: 0 };
  for (const state of byResource.values()) counts[state]++;
  const observed = current.size > 0 || legacy;
  const unavailable = counts.bad > 0 || (legacy && !declared.size && target.available === false);
  const unknown = counts.unknown > 0 || (legacy && !declared.size && target.available == null);
  const ambiguous = unassigned.size > 0;
  const partial = counts.missing > 0 && observed;
  const full = observed && !partial && !ambiguous && declared.size > 0 && (!legacy || declared.size === 1);
  const notReady = zeroReady.size > 0 || (legacy && !declared.size && hasZeroReady(target.replicaStatus));
  const attention = !observed || partial || ambiguous || unavailable || unknown || notReady;
  let label = ambiguous ? '归属待确认' : '未回报';
  if (observed) {
    if (legacy && declared.size > 1) label = '已回报 · 未提供分项';
    else if (declared.size > 1 || current.size > 1 || ambiguous) {
      label = declared.size ? '已回报 ' + current.size + '/' + declared.size : '已回报';
      if (counts.bad) label += ' · ' + counts.bad + ' 未同步';
      if (counts.unknown) label += ' · ' + counts.unknown + ' 同步状态未知';
      if (counts.missing) label += ' · ' + counts.missing + ' 未回报';
      if (ambiguous) label += ' · 归属待确认';
    } else label = '已回报 · ' + (unavailable ? '未同步' : unknown ? '同步状态未知' : '已同步');
    if (notReady) label += ' · 就绪副本为 0';
  }
  return { byResource, current, unassigned, legacy, observed, full, unavailable, unknown, ambiguous, partial, attention, notReady, zeroReady, label };
}

export function filterTargets(targets: SubscriptionTargetCluster[], filter: PropagationFilter, feeds: Feed[] = []): SubscriptionTargetCluster[] {
  if (filter === 'all') return targets;
  if (filter === 'offline' || filter === 'unknown') return targets.filter(target => targetConnectivity(target) === filter);
  return targets.filter(target => {
    const report = targetReport(target, feeds);
    switch (filter) {
      case 'not-observed': return !report.observed && !report.ambiguous;
      case 'online-not-observed': return target.online && !report.observed && !report.ambiguous;
      case 'availability-unknown': return report.unknown;
      case 'not-ready': return report.notReady;
      default: return report[filter];
    }
  });
}
