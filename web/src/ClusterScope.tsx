import { X } from 'lucide-react';

export function ClusterScope({ params, onClear }: { params?: URLSearchParams; onClear: () => void }) {
  const name = params?.get('clusterName');
  const namespace = params?.get('clusterNamespace');
  if (!name && !namespace) return null;
  return <button type="button" className="cw-exact" aria-label="移除目标集群筛选" onClick={onClear}>
    目标集群 · {namespace ? namespace + '/' : ''}{name || '全部'}
    {!namespace && '（仅按名称）'}<X size={14} aria-hidden="true" />
  </button>;
}
