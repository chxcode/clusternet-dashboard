import { apiPath } from './basePath';
import { pathForPage } from './routing';
import { apiFetch } from './session';

export type RemoteSource = { clusterId: string } | { releaseNamespace: string; releaseName: string; releaseUID: string };
export type RemoteTarget = { clusterId: string; clusterName: string; namespaces: string[]; namespace?: string; releaseName?: string };
export type RemotePod = {
  name: string; uid: string; phase: string; ready: number; total: number; restarts: number;
  containers: { name: string; ready: boolean; restarts: number; reason?: string }[];
};
export type RemoteEvent = { type: string; reason: string; message: string; object: string; lastSeen?: string; count: number };
export type RemoteResult = { kind: 'pods' | 'events' | 'logs'; pods?: RemotePod[]; events?: RemoteEvent[]; logs?: string; truncated?: boolean };

export function remoteLink(source: RemoteSource) {
  const params = new URLSearchParams({ view: 'remote', ...source });
  if ('clusterId' in source) retainClusterView(params);
  return pathForPage('managed-clusters') + '?' + params;
}

export function clusterListHref(view?: 'terminal' | 'hosts' | 'kubectl', clusterId?: string) {
  const params = new URLSearchParams();
  if (view && clusterId) {
    params.set('view', view);
    params.set('clusterId', clusterId);
  }
  retainClusterView(params);
  return pathForPage('managed-clusters') + (params.size ? '?' + params : '');
}

function retainClusterView(params: URLSearchParams) {
  const current = new URLSearchParams(window.location.search);
  for (const key of ['status', 'app', 'q', 'clusterName', 'clusterNamespace', 'clusterRef', 'favorites', 'inspect', 'page', 'sort']) {
    const value = current.get(key);
    if (value) params.set(key, value);
  }
}

export function sourceFromParams(params: URLSearchParams): RemoteSource | undefined {
  const clusterId = params.get('clusterId');
  const releaseNamespace = params.get('releaseNamespace');
  const releaseName = params.get('releaseName');
  const releaseUID = params.get('releaseUID');
  if (clusterId && !releaseNamespace && !releaseName && !releaseUID) return { clusterId };
  if (!clusterId && releaseNamespace && releaseName && releaseUID) return { releaseNamespace, releaseName, releaseUID };
}

type RemoteCall = RemoteSource & {
  namespace?: string; podName?: string; podUID?: string; container?: string; previous?: boolean; command?: string;
};

async function request<T>(operation: string, payload: RemoteCall, signal: AbortSignal): Promise<T> {
  const response = await apiFetch(apiPath('/remote-diagnostics/' + operation), {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload), cache: 'no-store', signal,
  });
  if (!response.ok) {
    const fallback: Record<number, string> = { 400: '请求不符合只读命令或参数要求', 401: '诊断身份认证失败',
      403: '当前身份无权读取此诊断目标', 404: '找不到目标资源', 409: '目标已变化，请返回并重新选择',
      410: '原对象已被替换', 429: '查询过于频繁', 502: '子集群代理不可用', 503: '诊断通道不可用', 504: '子集群查询超时' };
    let message = fallback[response.status] || '远程诊断请求失败';
    const contentType = response.headers.get('Content-Type') || '';
    if (contentType.includes('application/json')) {
      const data = await response.json().catch(() => null);
      if (typeof data?.error === 'string' && data.error.trim()) message = data.error.trim();
    } else if (contentType.startsWith('text/plain')) {
      message = (await response.text()).trim() || message;
    }
    throw new Error(message + '（HTTP ' + response.status + '）');
  }
  return response.json() as Promise<T>;
}

export const readRemoteTarget = (source: RemoteSource, signal: AbortSignal) => request<RemoteTarget>('target', source, signal);
export const readRemoteResult = (operation: 'command' | 'pods' | 'events' | 'logs', payload: RemoteCall, signal: AbortSignal) =>
  request<RemoteResult>(operation, payload, signal);

export type HostConnection = { name: string; sshHost?: string; sshPort?: number; sshUser?: string; webUrl?: string; demoTerminal?: boolean };

export const readHostConnections = (clusterId: string, signal: AbortSignal) =>
  request<{ hosts: HostConnection[] }>('hosts', { clusterId }, signal);

// A node of the child cluster. terminal says whether the dashboard found a
// host-network Pod on it to forward an SSH connection through.
export type ClusterNode = { name: string; address?: string; ready: boolean; terminal: boolean; reason?: string };

export const readClusterNodes = (clusterId: string, signal: AbortSignal) =>
  request<{ nodes: ClusterNode[] }>('nodes', { clusterId }, signal);
