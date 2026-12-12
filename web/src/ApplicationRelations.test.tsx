import { render, screen, fireEvent, within, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { Cluster, HelmRelease, SubscriptionDetail } from './api';
import { ClusterApplications, SubscriptionRelations } from './ApplicationRelations';
import { comparisonRows, feedMatches, instanceKey } from './applicationRelationsModel';
import { DistributionCatalog } from './ResourceCatalog';

const cluster: Cluster = { name: 'edge', namespace: 'one', clusterId: 'a', uid: 'current', online: true, status: 'Online' };
const feed = { apiVersion: 'apps.clusternet.io/v1alpha1', kind: 'HelmChart', namespace: 'catalog', name: 'camera' };
const detail: SubscriptionDetail = {
  summary: { name: 'video', namespace: 'apps', uid: 'sub', status: 'Progressing', desiredReleases: 3, completedReleases: 1,
    observedReleases: 2, completionKnown: true, bindingClusterCount: 3, bindingClusters: ['one/edge','two/edge','three/edge'] },
  feeds: [feed],
  targetClusters: ['one','two','three'].map((namespace,i) => ({ ...cluster, namespace, clusterId: 'abc'[i], observed: i < 2 })),
};
const release: HelmRelease = {
  name: 'camera-1', namespace: 'one', clusterName: 'edge', clusterId: 'a', releaseName: 'camera', chart: 'video', targetNamespace: 'inst',
  subscriptionName: 'video', subscriptionNamespace: 'apps', subscriptionUid: 'sub', chartVersion: '1.2', phase: 'failed', revision: 0,
};
const other = { ...release, namespace: 'two', clusterId: 'b', chartVersion: '1.3', phase: 'deployed' };

function mockAPI(payloads: Record<string, unknown>) {
  const fetch = vi.fn(async (url: string) => {
    const data = payloads[url.split('/api/')[1]];
    return { ok: !!data, status: data ? 200 : 403, json: async () => data };
  });
  vi.stubGlobal('fetch',fetch);
  return fetch;
}
afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});

it('separates Helm targets, subscription and instance identity, distinguishes ambiguous evidence', () => {
  const rows = comparisonRows(detail, [
    release, other, { ...release, namespace: 'three', clusterId:'old-id' },
    { ...release, name:'test', targetNamespace:'test', chartVersion:'2.1' },
    { ...release, name:'different-sub', subscriptionNamespace:'other' },
  ]);
  expect(rows.filter(r => r.different).map(r => r.release?.chartVersion)).toEqual(['1.2','1.3']);
  expect(rows.filter(r => r.release).map(r => r.release?.name)).toEqual(['camera-1','test','camera-1']);
  expect(rows[rows.length - 1]?.issue).toMatch(/待确认/);
  const duplicate = comparisonRows(detail, [release, { ...release, name:'second' }, { ...other, subscriptionUid:'old' }]);
  expect(duplicate[0].release).toBeUndefined();
  expect(duplicate[0].issue).toMatch(/不唯一/);
  expect(duplicate[1].issue).toMatch(/待确认/);
  expect(duplicate[2].issue).toMatch(/缺少/);
  expect(feedMatches(feed, { ...feed, apiVersion:'apps/v1' })).toBe(false);
  expect(feedMatches(feed, { ...feed, namespace:'other' })).toBe(false);
});

it('uses the object name for a legacy release but leaves an explicitly empty name unknown', () => {
  const legacy = { ...release, releaseName:undefined };
  expect(instanceKey(legacy)).toBe('inst/camera-1');
  expect(instanceKey({ ...release, releaseName:'' })).toBe('');
  const rows = comparisonRows(detail,[legacy,{ ...other, releaseName:'camera-1' }],'inst/camera-1');
  expect(rows.filter(r => r.different)).toHaveLength(2);
});

it('keeps feed synchronization separate from workload readiness and excludes old feed reports', async () => {
  const current = { ...feed, kind:'Deployment', apiVersion:'apps/v1' };
  const app = { namespace:'apps', matched:true, bound:true, feeds:[current] };
  mockAPI({ 'clusters/one/edge/applications?uid=current':[
    { ...app, name:'new', feedReports:[{...current, name:'old', available:true}] },
    { ...app, name:'running', feedReports:[{...current, available:true, replicaStatus:{readyReplicas:0,replicas:2}}] },
  ], helmreleases:{helmReleases:[]} });
  render(<ClusterApplications cluster={cluster} />);
  fireEvent.click(screen.getByText('应用'));
  expect(await screen.findByText(/已同步 · 就绪 0/)).toBeVisible();
  expect(screen.queryByText(/可用/)).toBeNull();
  fireEvent.change(screen.getByLabelText('筛选集群应用'),{target:{value:'missing'}});
  expect(screen.getByText('apps/new')).toBeVisible();
  expect(screen.queryByText('apps/running')).toBeNull();
});

it('reads only on demand, separates unmatched bindings, missing reports, failed releases and unknown ownership', async () => {
  const data = [
    { name:'video', namespace:'apps', matched:false, bound:true, feeds:[feed], uid:'sub', feedReports:[{...feed,available:false}] },
    { name:'waiting', namespace:'apps', matched:true, bound:true, feeds:[feed] },
    { name:'future', namespace:'apps', matched:true, bound:false, feeds:[feed] },
    { name:'unrelated', namespace:'apps', matched:false, bound:false, feeds:[feed] },
    { name:'uncertain', namespace:'apps', matched:true, bound:true, feeds:[feed], unattributedFeeds:[feed] },
  ];
  const fetch = mockAPI({ 'clusters/one/edge/applications?uid=current':data, helmreleases:{helmReleases:[release,other]} });
  render(<ClusterApplications cluster={cluster} />);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('应用'));
  expect(await screen.findByText('apps/video')).toBeVisible();
  expect(screen.queryByText('apps/unrelated')).toBeNull();
  expect(screen.getByText(/标签不匹配/,{ selector:"small" })).toBeVisible();
  expect(screen.getByText(/未同步/)).toBeVisible();
  expect(fetch).toHaveBeenCalledTimes(2);
  const filter = screen.getByLabelText('筛选集群应用');
  fireEvent.change(filter,{target:{value:'missing'}});
  expect(screen.getByText('apps/waiting')).toBeVisible();
  expect(screen.queryByText('apps/uncertain')).toBeNull();
  fireEvent.change(filter,{target:{value:'candidate'}});
  expect(screen.getByText('apps/future')).toBeVisible();
  fireEvent.change(filter,{target:{value:'failed'}});
  expect(screen.getAllByRole('link')).toHaveLength(2);
  expect(screen.getByRole('link',{name:/camera/})).toHaveAttribute('href',expect.stringContaining('namespace=one'));
});

it('filters comparative versions and does not call access failures a missing release',async () => {
  mockAPI({helmreleases:{helmReleases:[release,other]}});
  const view = render(<SubscriptionRelations detail={detail} />);
  fireEvent.click(screen.getByText('Helm 发布对比'));
  expect(await screen.findByText('1.3')).toBeVisible();
  const filter = screen.getByLabelText('筛选发布目标');
  fireEvent.change(filter,{target:{value:'different'}});
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(3);
  fireEvent.change(filter,{target:{value:'missing'}});
  expect(screen.getByText('three/edge')).toBeVisible();
  expect(screen.queryByText('1.3')).toBeNull();
  view.unmount();
  mockAPI({});
  render(<SubscriptionRelations detail={detail} />);
  fireEvent.click(screen.getByText('Helm 发布对比'));
  expect(await screen.findByText(/HTTP 403/)).toBeVisible();
  expect(screen.queryByText('缺少发布记录')).toBeNull();
});

it('explains global then local matches without equating matching with application',async () => {
  const rule = { kind:'Globalization', name:'global', feed, priority: 10, policy:'ApplyLater', clusterSelector:'region=east',
    overrideCount:1,rules:[{name:'size',type:'MergePatch',fields:['/spec/replicas']}]};
  mockAPI({ 'clusters/one/edge/globalizations':[rule,{...rule,name:'tie'},{...rule,name:'invalid',invalidSelector:true}],
    localizations:{localizations:[{...rule,kind:'Localization',namespace:'one',name:'local'}, {...rule,kind:'Localization',namespace:'two',name:'other'}]} });
  render(<SubscriptionRelations detail={detail} />);
  fireEvent.click(screen.getByText('覆盖规则'));
  expect(await screen.findByText('global')).toBeVisible();
  await waitFor(()=>expect(screen.getByText('one/local')).toBeVisible());
  expect(screen.queryByText('two/other')).toBeNull();
  expect(screen.getAllByText(/顺序未确定/).length).toBeGreaterThan(0);
  expect(screen.getAllByText(/选择器无法解析/).length).toBeGreaterThan(0);
  expect(screen.getByText(/实际生效情况未知/)).toBeVisible();
  expect(screen.getAllByText(/spec\/replicas/).length).toBeGreaterThan(0);
  expect(screen.getByRole('link',{name:'one/local'})).toHaveAttribute('href',expect.stringContaining('resource=one%2Flocal'));
  window.history.replaceState({},'', '/subscriptions?view=localizations&resource=one%2Flocal');
  render(<DistributionCatalog view="localizations" result={{loading:false,data:['one','two'].map(namespace=>({...rule,kind:'Localization',namespace,name:'local'}))}} />);
  expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(2);
  expect(screen.getByText('详情',{selector:'summary'}).parentElement).toHaveAttribute('open');
});
