import type { Cluster, ClusterApplication, Feed, HelmRelease, Subscription, SubscriptionDetail, SubscriptionTargetCluster } from './api';

type Target = Pick<Cluster, 'name' | 'namespace' | 'clusterId'>;
type Source = Pick<Subscription, 'name' | 'namespace' | 'uid'>;
export const qualified = (item: { namespace?: string; name?: string }) => [item.namespace, item.name].filter(Boolean).join('/');

export function feedMatches(a: Feed, b?: Feed) {
  return !!a.apiVersion && !!a.name && !!a.kind && a.apiVersion === b?.apiVersion && a.name === b.name &&
    a.kind === b.kind && (a.namespace || '') === (b.namespace || '');
}

export function missingApplicationReports(app: ClusterApplication) {
  return app.bound && !!app.feeds?.length && app.feeds.every(feed =>
    feed.apiVersion && feed.name && feed.kind &&
    !app.feedReports?.some(report => feedMatches(feed, report)) &&
    !app.unattributedFeeds?.some(report => feedMatches(feed, report)));
}

// Missing labels are not positive evidence. A previous cluster or subscription with
// the same name is never attached to the replacement when IDs disprove the match.
function identifiesTarget(r: HelmRelease, target: Target) {
  return !!target.namespace && r.namespace === target.namespace && r.clusterName === target.name &&
    (!r.clusterId || r.clusterId === target.clusterId);
}
function identifiesSource(r: HelmRelease, source: Source) {
  return !!source.namespace && r.subscriptionNamespace === source.namespace && r.subscriptionName === source.name &&
    (!r.subscriptionUid || r.subscriptionUid === source.uid);
}
export function clusterRows(cluster: Cluster, applications: ClusterApplication[], releases: HelmRelease[]) {
  const potential = releases.filter(r => r.namespace === cluster.namespace && (!r.clusterName || r.clusterName === cluster.name));
  const grouped = new Map<string, HelmRelease[]>();
  const sources = new Map(applications.map(a => [qualified(a), a]));
  const uncertain: HelmRelease[] = [];
  const unlinked: HelmRelease[] = [];
  for (const r of potential) {
    const key = qualified({ namespace:r.subscriptionNamespace, name:r.subscriptionName });
    const source = sources.get(key);
    if (!identifiesTarget(r, cluster) || (source && !identifiesSource(r, source))) {
      uncertain.push(r);
      continue;
    }
    if (!source) { unlinked.push(r); continue; }
    const records = grouped.get(key) ?? [];
    records.push(r);
    grouped.set(key, records);
  }
  const rows = applications.map(a => ({ ...a, records:grouped.get(qualified(a)) ?? [] }));
  const related = rows.filter(a => a.matched || a.bound || a.records.length);
  const unresolved = rows.filter(a => !a.matched && !a.bound && !a.records.length && (a.bound == null || a.matched == null));
  return { related, unresolved, uncertain, unlinked };
}

type ComparisonRow = {
  target: SubscriptionTargetCluster;
  release?: HelmRelease;
  issue?: string;
  different?: boolean;
  missing?: boolean;
};

// A Helm instance is scoped to the child installation namespace, not the
// dedicated namespace where the parent stores its HelmRelease.
export function instanceKey(r: HelmRelease) {
  const name = r.releaseName ?? r.name;
  return r.targetNamespace && name ? r.targetNamespace + '/' + name : '';
}

export function comparisonRows(detail: SubscriptionDetail, releases: HelmRelease[], instance = ''): ComparisonRow[] {
  const rows: ComparisonRow[] = [];
  const versions = new Map<string, Set<string>>();
  const candidates = releases.filter(r =>
    (!r.subscriptionName || r.subscriptionName === detail.summary.name) &&
    (!r.subscriptionNamespace || r.subscriptionNamespace === detail.summary.namespace) &&
    (!instance || !instanceKey(r) || instanceKey(r) === instance));
  const byNamespace = new Map<string, HelmRelease[]>();
  for (const r of candidates) {
    const items = byNamespace.get(r.namespace || '') ?? [];
    items.push(r);
    byNamespace.set(r.namespace || '', items);
  }
  for (const target of detail.targetClusters) {
    if (!target.namespace || !detail.summary.namespace) {
      rows.push({target, issue:'缺少命名空间，归属待确认'});
      continue;
    }
    const records = [...(byNamespace.get(target.namespace) || []), ...(byNamespace.get('') || [])]
      .filter(r => !r.clusterName || r.clusterName === target.name);
    const groups = new Map<string, HelmRelease[]>();
    let unknown = false;
    for (const r of records) {
      const key = instanceKey(r);
      if (!identifiesTarget(r, target) || !identifiesSource(r, detail.summary) || !key) {
        unknown = true;
        continue;
      }
      const group = groups.get(key) ?? [];
      group.push(r);
      groups.set(key, group);
    }
    if (unknown) rows.push({target,issue:'关联信息缺失或身份冲突，归属待确认'});
    if (!records.length) rows.push({target,issue:'缺少发布记录',missing:true});
    for (const [key, matches] of groups) {
      if (matches.length !== 1) {
        rows.push({target, issue:key+' 对应的记录不唯一'});
        continue;
      }
      const release = matches[0];
      rows.push({target,release});
      const values = versions.get(key) ?? new Set<string>();
      if (release.chartVersion) values.add(release.chartVersion);
      versions.set(key, values);
    }
  }
  for (const row of rows) {
    const r = row.release;
    if (r?.chartVersion) row.different = (versions.get(instanceKey(r))?.size ?? 0) > 1;
  }
  return rows;
}
