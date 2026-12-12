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

it('audits a subscription once across groups and keeps full totals when showing only group members', async () => {
  const clusters = Array.from({length:48}, (_,i) => site(i+1));
  const selected = app(clusters.slice(0,47).map(s => s.namespace + '/' + s.name));
  const feeds = ['gateway','collector','agent'].map(name=>({name,kind:'Deployment',apiVersion:'apps/v1'}));
  const fetch = vi.spyOn(globalThis,'fetch').mockResolvedValue(new Response(JSON.stringify({
    summary:selected, feeds, coverage:{registeredClusters:48,labelMatchedClusters:47,matchedTargets:clusters.slice(0,47)},
    targetClusters:clusters.slice(0,47).map((s,i) => ({...s,observed:true,feedReports:
      (i ? feeds : feeds.slice(0,2)).map((feed,j) => ({...feed,available:true,replicaStatus:{replicas:2,readyReplicas:i || j ? 2 : 0}}))})),
  })));
  const data = props(clusters,[selected]);
  const view = render(<CoverageChecks {...data} groupClusters={[clusters[0],clusters[47]]} groupName="华东" />);
  start(); click('保存到本机');
  expect(screen.getByText('已绑定 47 / 48')).toBeInTheDocument();
  expect(screen.getByText('华东 · 已绑定 1 / 2')).toBeInTheDocument();
  click('检查站点');
  expect(await screen.findByText('异常站点 2 / 48')).toBeInTheDocument();
  expect(screen.getByText('未就绪 · 0/2')).toBeVisible();
  expect(screen.getByText('标签未匹配', {selector:'span'})).toBeVisible();
  expect(screen.queryByText('ns-2/edge-2')).toBeNull();
  change('按异常类型筛选','partial');
  expect(screen.getByText('未就绪 · 0/2')).toBeVisible();
  expect(screen.queryByText('ns-48/edge-48')).toBeNull();
  change('按异常类型筛选','notReady');
  fireEvent.click(screen.getByText('资源回报'));
  expect(screen.getByText(/Deployment \/ gateway/)).toBeVisible();
  view.rerender(<CoverageChecks {...data} groupClusters={[]} groupName="空组" />);
  expect(screen.getByText('异常站点 2 / 48')).toBeInTheDocument();
  expect(screen.queryByText('ns-1/edge-1')).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it('preserves binding evidence when detail reads are denied and reloads externally synchronized rules', async () => {
  vi.spyOn(globalThis,'fetch').mockResolvedValue(new Response('',{status:403}));
  render(<CoverageChecks {...defaults}/>);
  start(); click('保存到本机'); click('检查站点');
  expect(await screen.findByText(/缺少读取权限/)).toBeVisible();
  expect(screen.getByText('已绑定 1 / 3')).toBeVisible();
  expect(screen.queryByText('已就绪')).toBeNull();
  const key = localStorage.key(0)!;
  localStorage.setItem(key,'[]');
  fireEvent(window,new StorageEvent('storage',{key}));
  expect(screen.getByText('0 条规则')).toBeVisible();
});

it('rejects duplicate names and discards stale criteria when a rule scope changes',()=>{
  render(<CoverageChecks {...defaults}/>);
  start(); change('检查范围','ids');
  fireEvent.click(screen.getByLabelText('ns-1/edge-1 · id-1'));
  change('检查范围','labels'); change('必须同时满足的标签','env=prod');
  click('保存到本机');
  const stored = JSON.parse(localStorage.getItem(localStorage.key(0)!)!);
  expect(stored[0]).toMatchObject({ids:[],scope:'labels',labels:'env=prod'});
  start();
  expect(screen.getByRole('button',{name:'保存到本机'})).toBeDisabled();
  expect(screen.getByText(/已有同名规则/)).toBeVisible();
});

it('flags binding changes between the inventory and the detail read instead of combining conflicting data',async()=>{
  const summary=app([]);
  vi.spyOn(globalThis,'fetch').mockResolvedValue(new Response(JSON.stringify({
    summary, feeds:[], targetClusters:[], coverage:{registeredClusters:3,labelMatchedClusters:0},
  })));
  render(<CoverageChecks {...defaults}/>);
  start();click('保存到本机');click('检查站点');
  expect(await screen.findByText(/绑定信息已变化/)).toBeVisible();
  expect(screen.getByText('待核实 3')).toBeVisible();
});
