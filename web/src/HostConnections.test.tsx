import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import App from './App';
import { HostConnections } from './HostConnections';

afterEach(() => {
  cleanup();
  window.history.replaceState({}, '', '/');
  vi.unstubAllGlobals();
  delete window.__CLUSTERNET_DASHBOARD_BASE_PATH__;
});

function response(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

it('requests only the selected cluster directory and constructs client destinations from its authorized nodes', async () => {
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  const fetch = vi.fn().mockResolvedValue(response({ hosts: [
    { name: 'worker-1', sshHost: '2001:db8::12', sshUser: 'oncall', sshPort: 2202, webUrl: 'https://portal.example.org/assets/12' },
    { name: 'worker-2', sshHost: 'worker-2.example.org' },
  ] }));
  vi.stubGlobal('fetch', fetch);
  render(<HostConnections clusterId="cluster-a" />);
  const native = await screen.findByRole('link', { name: '用 SSH 客户端连接 worker-1' });
  expect(native).toHaveAttribute('href', 'ssh://oncall@[2001:db8::12]:2202');
  expect(screen.getByText('ssh -p 2202 oncall@2001:db8::12')).toBeInTheDocument();
  const portal = screen.getByRole('link', { name: '在运维门户打开 worker-1' });
  expect(portal).toHaveAttribute('href', 'https://portal.example.org/assets/12');
  expect(portal).toHaveAttribute('rel', 'noopener noreferrer');
  expect(portal).toHaveAttribute('referrerPolicy', 'no-referrer');
  expect(screen.getByText('ssh worker-2.example.org')).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch).toHaveBeenCalledWith('/fleet/api/remote-diagnostics/hosts', expect.objectContaining({
    method: 'POST', body: JSON.stringify({ clusterId: 'cluster-a' }), cache: 'no-store',
  }));
});

it('clears hosts immediately on cluster change and displays an authorization error without stale destinations', async () => {
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(response({ hosts: [{ name: 'first node', sshHost: 'node.example.org' }] }))
    .mockResolvedValueOnce(response({ error: '当前账号无主机访问权限' }, 403)));
  const view = render(<HostConnections clusterId="cluster-a" />);
  await screen.findByText('first node');
  view.rerender(<HostConnections clusterId="cluster-b" />);
  expect(screen.queryByText('first node')).not.toBeInTheDocument();
  expect(await screen.findByRole('alert')).toHaveTextContent('当前账号无主机访问权限');
  expect(screen.queryByRole('link', { name: /SSH/ })).not.toBeInTheDocument();
});

it('leaves invalid destinations inert', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(response({
    hosts: [{ name: 'broken', sshHost: 'invalid host', webUrl: 'javascript:void(0)' }],
  })));
  render(<HostConnections clusterId="cluster-a" />);
  await screen.findByText('broken');
  expect(within(screen.getByRole('listitem')).queryByRole('link')).not.toBeInTheDocument();
});

it('opens a registered host-directory link when the parent API client is unavailable', async () => {
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  const clusterId = '11111111-2222-4333-8444-555555555555';
  window.history.replaceState({}, '', '/fleet/clusters?view=hosts&clusterId=' + clusterId);
  const fetch = vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path === '/fleet/api/context') return response({ configured: false, hostConnections: true, remoteDiagnostics: false });
    if (path === '/fleet/api/remote-diagnostics/hosts') return response({ hosts: [{ name: 'rescue', sshHost: 'rescue.example.invalid' }] });
    throw new Error('Unexpected parent cluster request: ' + path);
  });
  vi.stubGlobal('fetch', fetch);
  render(<App />);
  expect(await screen.findByRole('link', { name: '用 SSH 客户端连接 rescue' })).toHaveAttribute('href', 'ssh://rescue.example.invalid');
  expect(fetch).toHaveBeenCalledTimes(2);
});
