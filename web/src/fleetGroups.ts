import { validPairs } from './labelSyntax';
import type { Cluster, HelmRelease, Subscription, SubscriptionDetail } from './api';

export type FleetGroup = { id: string; name: string; mode: 'ids' | 'labels'; ids: string[]; labels: string };
export type GroupBindings = { keys: string[]; unknown: boolean };
const key = (c: Cluster) => (c.namespace || '') + '/' + c.name;

function uniqueIndex(clusters: Cluster[], get: (c:Cluster)=>string|undefined) {
  const index = new Map<string,Cluster|null>();
  for (const cluster of clusters) {
    const id = get(cluster);
    if (id) index.set(id,index.has(id) ? null : cluster);
  }
  return index;
}

export function resolveGroup(group: FleetGroup | undefined, clusters: Cluster[]) {
  const invalid = { members:[] as Cluster[], invalid:true, unresolved:0 };
  if (!group) return invalid;
  const members: Cluster[] = [];
  let unresolved = 0;
  if (group.mode === 'ids') {
    const ids = uniqueIndex(clusters, c=>c.clusterId);
    if (!group.ids.length) return invalid;
    for (const id of new Set(group.ids)) {
      const cluster = ids.get(id);
      if (cluster) members.push(cluster);
      else unresolved++;
    }
  } else {
    const pairs = group.labels.split(/[,，]/).map(pair=>pair.trim().split('='));
    if (group.mode!=='labels' || !validPairs(pairs)) return invalid;
    for (const c of clusters) {
      if (pairs.every(([k,v])=>c.labels?.[k]===v)) members.push(c);
    }
  }
  return {members, invalid:false, unresolved};
}

// Resolve legacy short names against the whole parent inventory, never just the active group.
export function groupIndex(all: Cluster[], members: Cluster[]) {
  const names = uniqueIndex(all, c=>c.name);
  const ids = uniqueIndex(all, c=>c.clusterId);
  const namespaces = uniqueIndex(all,c=>c.namespace);
  const keys = uniqueIndex(all,key);
  const included = new Set(members.map(key));
  function resolve(name?: string, namespace?: string, id?: string) {
    const found = id ? ids.get(id) : namespace ? (name ? keys.get(namespace+'/'+name) : namespaces.get(namespace)) :
      name ? names.get(name) : undefined;
    if (!found || (name && name!==found.name) || (namespace && namespace!==found.namespace)) return;
    return included.has(key(found));
  }
  function bindings(sub: Subscription): GroupBindings {
    const raw = sub.bindingClusters;
    const found = new Set<string>();
    if (!Array.isArray(raw)) return {keys:[], unknown:true};
    let unknown = sub.bindingClusterCount != null && sub.bindingClusterCount !== new Set(raw).size;
    for (const name of raw) {
      const cluster = typeof name==='string' && (name.includes('/') ? keys : names).get(name);
      if (!cluster) unknown=true;
      else if (included.has(key(cluster))) found.add(key(cluster));
    }
    return {keys:[...found],unknown};
  }
  function project(detail: SubscriptionDetail): SubscriptionDetail {
    const {summary, coverage} = detail;
    const scoped = bindings(summary);
    const matches = coverage?.matchedTargets ?? [];
    const complete = coverage?.registeredClusters===all.length && coverage.labelMatchedClusters===matches.length &&
      matches.every(c=>resolve(c.name,c.namespace)!==undefined && (!c.uid || keys.get(c.namespace+'/'+c.name)?.uid===c.uid));
    const matched = complete ? matches.filter(c=>resolve(c.name,c.namespace)) : undefined;
    return {
      ...detail,
      summary:{...summary, bindingClusters: scoped.keys.length || !scoped.unknown ? scoped.keys : null,
        bindingClusterCount: scoped.keys.length || !scoped.unknown ? scoped.keys.length : null},
      coverage:{registeredClusters:members.length, matchedTargets:matched, labelMatchedClusters:matched?.length,
        unboundMatches:coverage?.unboundMatches?.filter(c=>resolve(c.name,c.namespace))},
      targetClusters:detail.targetClusters.filter(c=>resolve(c.name,c.namespace,c.clusterId)),
    };
  }
  return {
    bindings, project,
    release:(release:HelmRelease) => resolve(release.clusterName,release.namespace,release.clusterId),
  };
}

export function bindingLabel(result:GroupBindings) {
  if (!result.unknown) return result.keys.length + ' 个集群';
  return result.keys.length ? '至少 ' + result.keys.length + ' 个集群' : '未知';
}

export function projectGroup(active: string, groups:FleetGroup[], clusters:Cluster[]|undefined,
  subscriptions?:Subscription[], releases?:HelmRelease[], detail?:SubscriptionDetail) {
  if (!active) return;
  const group = groups.find(g=>g.id===active);
  const {members,unresolved,invalid}=resolveGroup(group,clusters||[]);
  const index=groupIndex(clusters||[],members);
  const bindings=new Map<Subscription,GroupBindings>();
  const visible=subscriptions?.filter(sub=>{
    const info=index.bindings(sub);
    bindings.set(sub,info);
    return members.length && (info.keys.length || info.unknown);
  });
  const unknownReleases=releases?.filter(r=>index.release(r)===undefined).length ?? 0;
  return {
    name:group?.name || '分组不可用', members, unresolved, invalid, bindings, subscriptions:visible,
    releases:releases?.filter(r=>index.release(r)),
    unknownReleases,
    detail:detail && index.project(detail),
    detailUnknown:detail && index.bindings(detail.summary).unknown,
  };
}
export type FleetProjection = NonNullable<ReturnType<typeof projectGroup>>;
