import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ClusterProperties } from './ClusterProperties';

const cluster = { name: 'edge', namespace: 'test', uid: 'id', clusterId:'edge-id', status: 'Online', online: true };
const snapshot = {
  appPusher: null, syncMode: 'Dual', clusterType: 'Legacy', taints: [
    { key: 'clusters.clusternet.io/initialization', effect: 'NoSchedule', value: '', readOnly: true },
    { key: 'pool', effect: 'NoSchedule', value: 'a', readOnly: false }
  ]
};
const respond = (body: unknown) => new Response(JSON.stringify(body));
afterEach(() => vi.unstubAllGlobals());

it('loads a restricted snapshot and patches only intentional changes after preview', async () => {
  const fetch = vi.fn().mockResolvedValueOnce(respond(snapshot)).mockResolvedValueOnce(respond({ ...snapshot, syncMode: 'Pull' }));
  vi.stubGlobal('fetch', fetch);
  const refresh = vi.fn();
  render(<ClusterProperties cluster={cluster} onSaved={refresh} />);
  fireEvent.click(screen.getByRole('button', { name: '编辑属性' }));
  expect(await screen.findByText(/AppPusher.*未知/)).toBeInTheDocument();
  expect(screen.getByLabelText('集群类型')).toHaveValue('Legacy');
  expect(screen.getByLabelText('污点 1 的值')).toBeDisabled();
  fireEvent.change(screen.getByLabelText('污点 2 的值'), { target: { value: 'b' } });
  fireEvent.change(screen.getByLabelText('同步模式'), { target: { value: 'Pull' } });
  expect(screen.getByText(/Dual → Pull/)).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole('button', { name: '保存父端配置' }));
  expect(await screen.findByText(/父集群配置已保存/)).toBeInTheDocument();
  const [url, init] = fetch.mock.calls[1];
  expect(url).toMatch(/clusters\/test\/edge\/properties$/);
  expect(init.method).toBe('PATCH');
  expect(JSON.parse(init.body)).toEqual({ uid: 'id', syncMode: { before: 'Dual', after: 'Pull' }, taints: [{ key: 'pool', effect: 'NoSchedule', before: 'a', after: 'b' }] });
  expect(refresh).toHaveBeenCalledOnce();
  expect(screen.getByRole('link', { name: '查看相关发布' })).toHaveAttribute('href', expect.stringContaining('clusterName=edge&clusterNamespace=test&clusterRef=edge-id'));
});

it('refuses duplicate taints and stops on conflicts', async () => {
  const fetch = vi.fn().mockResolvedValueOnce(respond(snapshot)).mockResolvedValueOnce(new Response('', { status: 409 }));
  vi.stubGlobal('fetch', fetch);
  render(<ClusterProperties cluster={cluster} />);
  fireEvent.click(screen.getByRole('button', { name: '编辑属性' }));
  fireEvent.click(await screen.findByRole('button', { name: '新增污点' }));
  fireEvent.change(screen.getByLabelText('污点 3 的键'), { target: { value: 'pool' } });
  expect(screen.getByRole('button', { name: '保存父端配置' })).toBeDisabled();
  fireEvent.change(screen.getByLabelText('污点 3 的键'), { target: { value: 'rack' } });
  fireEvent.click(screen.getByRole('button', { name: '保存父端配置' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(/已变更/);
  expect(screen.queryByRole('button', { name: '保存父端配置' })).not.toBeInTheDocument();
  expect(fetch).toHaveBeenCalledTimes(2);
});
