import { fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { Cluster, Subscription } from './api';
import { CoverageChecks } from './CoverageChecks';

const site = (n: number, env = 'prod'): Cluster => ({
  name: `edge-${n}`, namespace: `ns-${n}`, clusterId: `id-${n}`, labels: { env, team: 'alpha' }, online: true, status: 'Online',
});
const app = (bindings: string[] | null, namespace = 'prod'): Subscription => ({
  name: 'video', namespace, status: 'Completed', bindingClusterCount: bindings?.length ?? null, bindingClusters: bindings,
  desiredReleases: 1, completedReleases: 1, observedReleases: 1, completionKnown: true,
  distribution: { strategy: 'Replication', targetScope: 'selector', selectors: ['app=video'] },
});
function props(clusters: Cluster[], subscriptions: Subscription[], preferenceScope = 'desk/alice') {
  return { clusters: { loading: false, data: clusters }, subscriptions: { loading: false, data: subscriptions }, preferenceScope };
}
const defaults = props([site(1), site(10), site(11, 'dev')], [app(['ns-1/edge-1']), app(null, 'test')]);
afterEach(() => { localStorage.clear(); vi.restoreAllMocks(); });

function click(name: string) { fireEvent.click(screen.getByRole('button', { name })); }
function change(name: string, value: string) { fireEvent.change(screen.getByLabelText(name), { target: { value } }); }
function start() {
  click('新增检查规则');
  change('规则名称', '生产站点');
  fireEvent.click(screen.getByLabelText('prod/video'));
}

it('compares actual bindings with an independent label intersection and preserves scope isolation', () => {
  const view = render(<CoverageChecks {...defaults} />);
  start();
  change('检查范围', 'labels');
  change('必须同时满足的标签', 'env=prod,team=alpha');
  fireEvent.click(screen.getByLabelText('test/video'));
  click('保存到本机');
  expect(screen.getByText('已绑定 1 / 2')).toBeInTheDocument();
  expect(screen.getByText('未绑定 1')).toBeInTheDocument();
  expect(screen.getByText('未知 2')).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'prod/video' })).toHaveAttribute('href', expect.stringContaining('namespace=prod&name=video'));
  expect(screen.getAllByRole('link', { name: 'ns-10/edge-10' })[0]).toHaveAttribute('href', expect.stringContaining('clusterRef=id-10'));
  expect(screen.queryByText('ns-11/edge-11')).toBeNull();
  view.rerender(<CoverageChecks {...defaults} preferenceScope="desk/bob" />);
  expect(screen.queryByText('生产站点')).toBeNull();
  view.rerender(<CoverageChecks {...defaults} />);
  expect(screen.getByText('生产站点')).toBeInTheDocument();
  click('移除规则'); click('确认移除');
  view.rerender(<CoverageChecks {...defaults} preferenceScope="desk/bob" />);
  view.rerender(<CoverageChecks {...defaults} />);
  expect(screen.queryByText('生产站点')).toBeNull();
});

it('handles missing target IDs, subscription removal and empty scopes without guessing', () => {
  const view = render(<CoverageChecks {...defaults} />);
  start();
  change('检查范围', 'ids');
  fireEvent.click(screen.getByLabelText('ns-1/edge-1 · id-1'));
  click('保存到本机');
  expect(screen.getByText('已绑定 1 / 1')).toBeInTheDocument();
  view.rerender(<CoverageChecks {...props([site(10)], defaults.subscriptions.data)} />);
  expect(screen.getByText('未知 1')).toBeInTheDocument();
  expect(screen.queryByText('未绑定 1')).toBeNull();
  view.rerender(<CoverageChecks {...props([site(1)], [])} />);
  expect(screen.getByText(/未找到指定订阅/)).toBeInTheDocument();
  view.rerender(<CoverageChecks {...defaults} />);
  click('编辑规则'); change('检查范围', 'labels'); change('必须同时满足的标签', 'env=qa');
  click('保存到本机');
  expect(screen.getByText(/暂无符合范围的集群/)).toBeInTheDocument();
});

it('preserves ambiguous legacy bindings and stale lists as unknown', () => {
  const clusters = [site(1), { ...site(2), name: 'edge-1' }];
  const data = props(clusters, [app(['edge-1'])]);
  const view = render(<CoverageChecks {...data} />);
  start(); click('保存到本机');
  expect(screen.getByText('未知 2')).toBeInTheDocument();
  view.rerender(<CoverageChecks {...props(clusters, [app(['ns-1/edge-1'])])} />);
  expect(screen.getByText('未绑定 1')).toBeInTheDocument();
  view.rerender(<CoverageChecks {...data} clusters={{ ...data.clusters, error: '失联' }} />);
  expect(screen.getByText(/无法检查覆盖范围/)).toBeInTheDocument();
  expect(screen.queryByText('未绑定 1')).toBeNull();
});

it('keeps changes in memory when browser storage is unavailable and never sends a request', () => {
  const fetch = vi.spyOn(globalThis, 'fetch');
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('disabled'); });
  render(<CoverageChecks {...defaults} />);
  start(); click('保存到本机');
  expect(screen.getByText(/仅在当前页面生效/)).toBeInTheDocument();
  expect(fetch).not.toHaveBeenCalled();
});

it('does not infer missing targets when the reported binding list is truncated', () => {
  const sub = { ...app(['ns-1/edge-1']), bindingClusterCount: 2 };
  render(<CoverageChecks {...props([site(1), site(2)], [sub])} />);
  start(); click('保存到本机');
  expect(screen.getByText('已绑定 1 / 2')).toBeInTheDocument();
  expect(screen.getByText('未知 1')).toBeInTheDocument();
  expect(screen.queryByText('未绑定 1')).toBeNull();
});
