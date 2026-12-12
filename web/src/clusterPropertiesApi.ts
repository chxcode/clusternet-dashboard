import type { Cluster } from './api';
import { apiPath } from './basePath';
import { apiFetch } from './session';

export type Taint = { key: string; effect: string; value: string; readOnly?: boolean };
export type Properties = { syncMode: string; clusterType: string; appPusher?: boolean | null; taints: Taint[] };
export type TaintChange = Pick<Taint, 'key' | 'effect'> & { before?: string; after?: string; remove?: boolean };
type FieldChange = { before: string; after: string };
export type PropertyChanges = { syncMode?: FieldChange; clusterType?: FieldChange; taints?: TaintChange[] };

export class PropertyError extends Error {
  constructor(public readonly status: number, message: string) { super(message); }
}

export async function clusterProperties(cluster: Cluster, changes?: PropertyChanges, signal?: AbortSignal): Promise<Properties> {
  const action = changes ? 'properties' : 'property-snapshot';
  const response = await apiFetch(apiPath(`/clusters/${encodeURIComponent(cluster.namespace!)}/${encodeURIComponent(cluster.name)}/${action}`), {
    method: changes ? 'PATCH' : 'POST', signal, credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ uid: cluster.uid, ...changes }),
  });
  if (!response.ok) {
    const messages: Record<number, string> = {
      400: '请检查属性取值和自定义污点，系统保留键不可编辑。',
      401: '登录状态已失效。', 403: '操作被拒绝，请检查属性编辑开关、访问域名和父集群授权。',
      404: '当前集群已不存在，请重新载入。',
      409: '集群对象或正在编辑的属性已变更。请重新载入后再编辑。',
      422: '父集群拒绝了此次变更，请检查属性格式及策略。',
    };
    throw new PropertyError(response.status, messages[response.status] || `访问父端属性失败（HTTP ${response.status}）`);
  }
  return response.json();
}
