import { pathForPage } from './routing';
import type { ClusterPreferences } from './ClusterPreferences';
import type { Cluster } from './api';
import type { ClusterFilterValue } from './ClusterFilters';

export function filterClusters(clusters: Cluster[], filter: ClusterFilterValue, preferences?: ClusterPreferences): Cluster[] {
  const query = filter.labelQuery.trim().toLowerCase();
  return clusters.filter((cluster) => {
    if (filter.status === 'online' && !cluster.online) return false;
    if (filter.status === 'attention' && cluster.online) return false;
    if (filter.status === 'unknown' && cluster.status !== 'Unknown') return false;
    if (filter.status === 'offline' && (cluster.online || cluster.status === 'Unknown')) return false;
    if (filter.app !== 'all' && cluster.labels?.app !== filter.app) return false;
    const profile = preferences?.profile(cluster.uid);
    if (filter.favorites && !profile?.favorite) return false;
    if (!query) return true;
    const searchTerms = [cluster.name, profile?.alias ?? '', cluster.clusterId ?? '', cluster.namespace ?? '',
      ...Object.entries(cluster.labels ?? {}).map(([key, value]) => `${key}=${value}`)];
    return searchTerms.some((term) => term.toLowerCase().includes(query));
  });
}

export function clusterParams(name: string, namespace?: string, id?: string): URLSearchParams {
  const params = new URLSearchParams({ clusterName: name });
  if (namespace) params.set('clusterNamespace', namespace);
  if (id) params.set('clusterRef', id);
  return params;
}

export function clusterURL(cluster: Pick<Cluster, 'name' | 'namespace' | 'clusterId'>) {
  const params = clusterParams(cluster.name, cluster.namespace, cluster.clusterId);
  params.set('inspect', (cluster.namespace ?? '') + '/' + cluster.name);
  return pathForPage('managed-clusters') + '?' + params;
}

// HelmRelease lives in the cluster's dedicated parent namespace. Older releases may not carry the registration ID.
export function matchesCluster(params: URLSearchParams | undefined, name?: string, namespace?: string, id?: string) {
  const exactName = params?.get('clusterName');
  const exactNamespace = params?.get('clusterNamespace');
  const exactId = params?.get('clusterRef');
  if (exactNamespace && namespace !== exactNamespace) return false;
  if (exactName && name !== exactName) return false;
  if (exactId && id) return id === exactId;
  return !exactId || !!(exactName && exactNamespace);
}
