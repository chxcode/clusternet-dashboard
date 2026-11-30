import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import App from './App';
import { RemoteDiagnostics } from './RemoteDiagnostics';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
  delete window.__CLUSTERNET_DASHBOARD_BASE_PATH__;
});

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
const pod = { name: 'web-rs-123', uid: 'current-pod', phase: 'Running', ready: 1, total: 2, restarts: 3,
  containers: [{ name: 'main', ready: false, restarts: 3, reason: 'CrashLoopBackOff' }, { name: 'proxy', ready: true, restarts: 0 }] };

it('opens a failed release directly under the install path and reads events and previous logs for the selected Pod UID', async () => {
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  window.history.replaceState({}, '', '/fleet/releases?phase=failed');
  const release = { name: 'source-web', namespace: 'registered-west', releaseName: 'store', uid: 'helm-uid', phase: 'failed' };
  const calls: { path: string; body: Record<string, string> }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (input, options) => {
    const path = String(input);
    if (path.endsWith('/context')) return json({ name: 'mock-parent', configured: true, remoteDiagnostics: true });
    if (path.endsWith('/helmreleases')) return json({ helmReleases: [release] });
    const body = JSON.parse(options.body);
    calls.push({ path, body });
    if (path.endsWith('/target')) return json({ clusterId: 'uuid-west', clusterName: 'West', releaseName: 'store', namespace: 'retail', namespaces: ['retail'] });
    if (path.endsWith('/pods')) return json({ kind: 'pods', pods: [pod] });
    if (path.endsWith('/events')) return json({ kind: 'events', events: [{ type: 'Warning', reason: 'BackOff', object: pod.name, message: 'Container restarted', count: 2 }] });
    if (path.endsWith('/logs')) return json({ kind: 'logs', logs: 'unable to open upstream' });
    throw new Error('unexpected ' + path);
  }));
  render(<App />);
  fireEvent.click(await screen.findByRole('link', { name: '远程诊断' }));
  expect(window.location.pathname).toBe('/fleet/clusters');
  expect(await screen.findByText('Container restarted')).toBeVisible();
  expect(screen.getByText('app.kubernetes.io/instance=store')).toBeVisible();
  expect(screen.getByText('West')).toBeVisible();
  expect(calls.map(c => c.path)).toEqual(['target', 'pods', 'events'].map(p => '/fleet/api/remote-diagnostics/' + p));
  expect(calls[0].body).toEqual({ releaseNamespace: 'registered-west', releaseName: 'source-web', releaseUID: 'helm-uid' });
  expect(calls[2].body).toEqual({ ...calls[0].body, namespace: 'retail', podName: pod.name, podUID: pod.uid });
  fireEvent.change(screen.getByLabelText('容器'), { target: { value: 'proxy' } });
  fireEvent.change(screen.getByLabelText('实例'), { target: { value: 'previous' } });
  fireEvent.click(screen.getByRole('button', { name: '读取日志' }));
  expect(await screen.findByText('unable to open upstream')).toBeVisible();
  expect(calls[calls.length - 1].body).toEqual({ ...calls[2].body, container: 'proxy', previous: true });
  expect(screen.getByRole('link', { name: '返回发布详情' })).toHaveAttribute('href', '/fleet/releases?name=source-web&namespace=registered-west');
});

it('discards outstanding results on a namespace change and recovers from a rejected command', async () => {
  let finish: (r: Response) => void = () => {};
  const fetchMock = vi.fn(async (input, options) => {
    const path = String(input);
    if (path.endsWith('/target')) return json({ clusterId: 'north', clusterName: 'North', namespaces: ['blue', 'green'] });
    if (path.endsWith('/pods')) return json({ kind: 'pods', pods: [] });
    const body = JSON.parse(options.body);
    if (body.namespace === 'blue') return new Promise<Response>(resolve => { finish = resolve; });
    if (body.command === 'kubectl delete pods') return json({ error: '仅支持只读命令' }, 400);
    return json({ kind: 'events', events: [] });
  });
  vi.stubGlobal('fetch', fetchMock);
  render(<RemoteDiagnostics source={{clusterId: 'north'}} revision={1} />);
  const menu = await screen.findByRole('combobox', { name: '目标命名空间' });
  fireEvent.click(screen.getByRole('button', { name: '执行' }));
  expect(await screen.findByText('正在执行只读查询…')).toBeVisible();
  fireEvent.change(menu, { target: { value: 'green' } });
  await act(async () => finish(json({ kind: 'logs', logs: 'stale-namespace-data' })));
  expect(screen.queryByText('stale-namespace-data')).toBeNull();
  fireEvent.change(screen.getByLabelText('命令'), { target: { value: 'kubectl delete pods' } });
  fireEvent.click(screen.getByRole('button', { name: '执行' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('仅支持只读命令（HTTP 400）');
  fireEvent.change(screen.getByLabelText('命令'), { target: { value: 'kubectl get events' } });
  fireEvent.click(screen.getByRole('button', { name: '执行' }));
  expect(await screen.findByText('没有查到保留的事件。')).toBeVisible();
  expect(screen.queryByRole('alert')).toBeNull();
});

it('blocks direct links when disabled and surfaces target authorization failures without querying child resources', async () => {
  window.history.replaceState({}, '', '/clusters?view=remote&clusterId=north');
  const load = vi.fn(async () => json({ name: 'parent', configured: true, remoteDiagnostics: false }));
  vi.stubGlobal('fetch', load);
  const app = render(<App />);
  expect(await screen.findByText('此工作区未启用子集群远程诊断。', { exact: false })).toBeVisible();
  expect(load).toHaveBeenCalledTimes(1);
  app.unmount();
  load.mockImplementation(async () => new Response('未配置该子集群的只读身份', { status: 403 }));
  render(<RemoteDiagnostics source={{ clusterId: 'north' }} revision={1} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('未配置该子集群的只读身份（HTTP 403）');
  expect(load).toHaveBeenCalledTimes(2);
  expect(screen.queryByLabelText('命令')).toBeNull();
});

it('never picks an unrelated Pod when a failed release has no matching labels', async () => {
  const load = vi.fn(async (input) => String(input).endsWith('/target')
    ? json({ clusterId: 'north', clusterName: 'North', namespace: 'retail', namespaces: ['retail'], releaseName: 'store' })
    : json({ kind: 'pods', pods: [] }));
  vi.stubGlobal('fetch', load);
  render(<RemoteDiagnostics source={{ releaseName: 'web', releaseNamespace: 'registered', releaseUID: 'uid' }} revision={1} />);
  const region = await screen.findByRole('region', { name: '发布关联 Pod' });
  expect(await within(region).findByText(/Chart 未使用此标签/)).toBeVisible();
  expect(screen.queryByRole('button', { name: '读取日志' })).toBeNull();
  expect(load).toHaveBeenCalledTimes(2);
});

it('opens a scoped kubectl window from the filtered inventory and queries only after submitting', async () => {
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  window.history.replaceState({}, '', '/fleet/clusters?q=north');
  const calls: { path: string; body?: Record<string, string> }[] = [];
  vi.stubGlobal('fetch', vi.fn(async (input, options) => {
    const path = String(input);
    const body = options?.body ? JSON.parse(options.body) : undefined;
    calls.push({ path, body });
    if (path.endsWith('/context')) return json({ name: 'parent', configured: true, remoteDiagnostics: true });
    if (path.endsWith('/clusters')) return json({ clusters: [{ name: 'north', namespace: 'managed-north', clusterId: 'id-north', online: true, status: 'Online' }] });
    if (path.endsWith('/target')) return json({ clusterId: 'id-north', clusterName: 'North', namespaces: ['blue', 'green'] });
    if (path.endsWith('/command')) return json({ kind: 'events', events: [] });
    throw new Error('unexpected ' + path);
  }));
  render(<App />);
  const open = await screen.findByRole('link', { name: 'north 的 kubectl 命令窗口' });
  expect(open).toHaveAttribute('href', '/fleet/clusters?view=terminal&clusterId=id-north&q=north');
  fireEvent.click(open);
  const command = await screen.findByRole('textbox', { name: '命令' });
  expect(calls.map(call => call.path)).toEqual(['/fleet/api/context', '/fleet/api/clusters', '/fleet/api/remote-diagnostics/target']);
  expect(calls[2].body).toEqual({ clusterId: 'id-north' });
  expect(screen.getByRole('heading', { name: 'kubectl 命令窗口' })).toBeVisible();
  expect(screen.queryByRole('region', { name: '命名空间 Pod' })).toBeNull();
  fireEvent.change(command, { target: { value: 'kubectl get events' } });
  fireEvent.click(screen.getByRole('button', { name: '执行' }));
  expect(await screen.findByText('没有查到保留的事件。')).toBeVisible();
  expect(calls[3].body).toEqual({ clusterId: 'id-north', namespace: 'blue', command: 'kubectl get events' });
  fireEvent.click(screen.getByRole('button', { name: '清除输出' }));
  expect(screen.queryByText('没有查到保留的事件。')).toBeNull();
  fireEvent.change(command, { target: { value: 'kubectl logs test' } });
  fireEvent.keyDown(command, { key: 'ArrowUp' });
  expect(command).toHaveValue('kubectl get events');
  fireEvent.keyDown(command, { key: 'ArrowDown' });
  expect(command).toHaveValue('kubectl logs test');
  fireEvent.change(screen.getByRole('combobox', { name: '目标命名空间' }), { target: { value: 'green' } });
  const freshInput = screen.getByRole('textbox', { name: '命令' });
  fireEvent.keyDown(freshInput, { key: 'ArrowUp' });
  expect(freshInput).toHaveValue('kubectl get pods');
  expect(calls).toHaveLength(4);
  expect(screen.getByRole('link', { name: '返回子集群列表' })).toHaveAttribute('href', '/fleet/clusters?q=north');
});

it('offers host-only access from an offline cluster row with an ID and keeps kubectl disabled', async () => {
  window.history.replaceState({}, '', '/clusters');
  const load = vi.fn(async (input, options) => {
    if (String(input).endsWith('/context')) return json({ name: 'parent', configured: true, hostConnections: true });
    if (String(input).endsWith('/clusters')) return json({ clusters: [
      { name: 'registered', status: 'Offline', online: false, clusterId: 'direct-id' },
      { name: 'incomplete', status: 'Online', online: true },
    ] });
    if (String(input).endsWith('/hosts')) {
      expect(JSON.parse(options.body)).toEqual({ clusterId: 'direct-id' });
      return json({ hosts: [] });
    }
    throw new Error('unexpected ' + input);
  });
  vi.stubGlobal('fetch', load);
  render(<App />);
  const connection = await screen.findByRole('link', { name: 'registered 的主机连接' });
  expect(screen.queryByRole('link', { name: /kubectl 命令窗口/ })).toBeNull();
  expect(screen.queryByRole('link', { name: 'incomplete 的主机连接' })).toBeNull();
  expect(load).toHaveBeenCalledTimes(2);
  fireEvent.click(connection);
  expect(await screen.findByRole('heading', { name: '子集群主机连接' })).toBeVisible();
  expect(load).toHaveBeenCalledTimes(3);
});
