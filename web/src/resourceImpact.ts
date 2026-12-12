import type { Cluster, Feed, HelmChart, Manifest, Subscription } from './api';
import { qualified } from './applicationRelationsModel';
import { groupIndex } from './fleetGroups';
import { feedKey } from './propagationFiltering';
import type { DataResult } from './useResource';

const chartAPI = 'apps.clusternet.io/v1alpha1';
export const chartFeed = (chart: HelmChart): Feed => ({apiVersion:chartAPI, kind:'HelmChart', name:chart.name, namespace:chart.namespace});
export const manifestFeed = (m:Manifest): Feed => ({
  apiVersion:m.templateAPIVersion, kind:m.templateKind, name:m.templateName, namespace:m.templateNamespace,
});
// Without discovery of the child's custom resources an empty namespace can
// mean missing identity. Only treat known cluster-scoped types as unambiguous.
const clusterScoped = new Set([
  'v1/Namespace', 'v1/Node', 'v1/PersistentVolume', 'storage.k8s.io/v1/StorageClass',
  'rbac.authorization.k8s.io/v1/ClusterRole', 'rbac.authorization.k8s.io/v1/ClusterRoleBinding',
  'apiextensions.k8s.io/v1/CustomResourceDefinition',
]);
const identifiable = (f:Feed) => !!f.apiVersion && !!f.kind && !!f.name &&
  (!!f.namespace || clusterScoped.has(f.apiVersion+'/'+f.kind));
const complete = (s:Subscription) => s.feedCount == null ? !!s.feeds : s.feedCount === (s.feeds?.length || 0);

function groupBy<T>(items:T[], key:(item:T)=>string) {
  const groups = new Map<string,T[]>();
  for (const item of items) {
    const id = key(item);
    const bucket = groups.get(id) || [];
    bucket.push(item);
    groups.set(id,bucket);
  }
  return groups;
}

export type Declaration = { source: Feed; resource?:string; message?:string; missing?:boolean };

export function sourceCatalog(charts:DataResult<HelmChart[]>, manifests:DataResult<Manifest[]>) {
  const chartIndex = groupBy(charts.data || [], item => feedKey(chartFeed(item)));
  const manifestIndex = groupBy(manifests.data || [], item => feedKey(manifestFeed(item)));
  const chartGaps = charts.data?.some(item => !identifiable(chartFeed(item)));
  const manifestGaps = manifests.data?.some(item => !identifiable(manifestFeed(item)));
  function resolve(source:Feed): Declaration {
    if (!identifiable(source)) return {source,message:'资源标识不完整'};
    const chart = source.kind === 'HelmChart';
    const result = chart ? charts : manifests;
    if (chart && source.apiVersion !== chartAPI) return {source,message:'当前清单无法核对该 API 版本'};
    if (result.error) return {source,message:'读取失败 · ' + result.error};
    if (!result.data) return {source,message:'正在读取清单…'};
    const matches = (chart ? chartIndex : manifestIndex).get(feedKey(source));
    if (!matches) {
      if (chart ? chartGaps : manifestGaps) return {source,message:'部分资源标识不完整'};
      return {source,missing:true,message:chart ? '未找到对应的 HelmChart' : '在 Manifest 中未找到对应模板'};
    }
    if (matches.length > 1) return {source,message:chart ? 'HelmChart 标识重复' : '同一模板对应多个 Manifest'};
    if (!matches[0].namespace || !matches[0].name) return {source,message:'来源名称或命名空间不完整'};
    return {source,resource:qualified(matches[0])};
  }
  function declared(sub:Subscription) {
    const rows = (sub.feeds || []).map(resolve);
    if (!complete(sub)) rows.push({source:{},message:'订阅资源清单不完整'});
    return rows;
  }
  return { declared, manifestIndex };
}

type Binding = { sub:Subscription; sites:Cluster[]; note?:string };
type Site = { cluster:Cluster; subscriptions:Subscription[] };
export type Impact = {
  source:Feed; chart?:HelmChart; bindings:Binding[]; sites:Site[]; overlaps:number;
  problem?:string; incomplete:boolean; revision:number;
};

// Use the same identity rules as the fleet view, but always evaluate the
// full inventory. A narrower viewing scope cannot rule out other consumers.
export function referenceIndex(subscriptions:DataResult<Subscription[]>, clusters?:DataResult<Cluster[]>) {
  const inventory = clusters?.error ? [] : clusters?.data || [];
  const index = groupIndex(inventory,inventory);
  const byKey = new Map(inventory.filter(c=>c.namespace && c.name).map(c=>[qualified(c),c]));
  function binding(sub:Subscription): Binding {
    if (!Array.isArray(sub.bindingClusters)) return {sub,sites:[],note:'绑定名单未上报'};
    const resolved = index.bindings(sub);
    const sites = resolved.keys.flatMap(key=>byKey.get(key) || []);
    const reasons:string[] = [];
    if (sub.bindingClusterCount != null && new Set(sub.bindingClusters).size !== sub.bindingClusterCount) {
      reasons.push('绑定名单不完整');
    }
    if (resolved.unknown || sites.length !== resolved.keys.length) {
      const known = new Set(sites.flatMap(c=>[qualified(c),c.name]));
      const pending = sub.bindingClusters.filter(key=>!known.has(key));
      if (pending.length) {
        const reason = clusters?.error || (!clusters?.data ? '未获得站点清单' : '站点缺失或重名');
        reasons.push(reason + ' · ' + pending.join('、'));
      } else if (!reasons.length) reasons.push('部分站点身份有歧义');
    }
    return {sub,sites,note:reasons.join('，')};
  }
  const refs = new Map<string,Set<Binding>>();
  let incomplete = false;
  for (const entries of groupBy<Subscription>(subscriptions.data || [],qualified).values()) {
    const sub = entries[0];
    if (entries.length !== 1 || !sub.name || !sub.namespace) { incomplete = true; continue; }
    if (!complete(sub)) incomplete = true;
    const row = binding(sub);
    for (const feed of sub.feeds || []) {
      if (!identifiable(feed)) { incomplete = true; continue; }
      const key = feedKey(feed);
      const matches = refs.get(key) || new Set<Binding>();
      matches.add(row);
      refs.set(key,matches);
    }
  }
  return function impact(source:Feed, sourceProblem?:string, chart?:HelmChart):Impact {
    const problem = sourceProblem || subscriptions.error || (!identifiable(source) ? '资源标识不完整'
      : !subscriptions.data ? '正在读取订阅…' : undefined);
    const bindings = problem ? [] : [...refs.get(feedKey(source)) || []];
    const targets = new Map<string,Site>();
    for (const {sites,sub} of bindings) {
      for (const cluster of sites) {
        const id = qualified(cluster);
        const site = targets.get(id) || {cluster,subscriptions:[]};
        site.subscriptions.push(sub);
        targets.set(id,site);
      }
    }
    const sites = [...targets.values()];
    return { source, chart, problem, bindings, sites, incomplete, overlaps:sites.filter(s=>s.subscriptions.length > 1).length,
      revision:Math.max(subscriptions.updatedAt || 0,clusters?.updatedAt || 0) };
  };
}

export function matchesImpact(impact:Impact, filter:string) {
  switch (filter) {
    case 'shared': return impact.bindings.length > 1;
    case 'overlap': return impact.overlaps > 0;
    case 'unused': return !impact.problem && !impact.incomplete && !impact.bindings.length;
    case 'unknown': return !!impact.problem || impact.incomplete || impact.bindings.some(b=>b.note);
    default: return true;
  }
}
