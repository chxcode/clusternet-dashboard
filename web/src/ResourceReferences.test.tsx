import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect,it } from 'vitest';
import type { Subscription } from './api';
import { DistributionCatalog } from './ResourceCatalog';
import { AppResources } from './AppResources';

const helm = {apiVersion:'apps.clusternet.io/v1alpha1',kind:'HelmChart',namespace:'sources',name:'gateway'};
const feed = {apiVersion:'apps/v1',kind:'Deployment',namespace:'sources',name:'gateway'};
const manifest = {name:'generated',namespace:'clusternet-reserved',templateAPIVersion:feed.apiVersion,templateKind:feed.kind,templateNamespace:feed.namespace,templateName:feed.name};
const app:Subscription={name:'app',namespace:'fleet',status:'Pending',bindingClusters:['a/one'],bindingClusterCount:1,
  desiredReleases:1,completedReleases:1,completionKnown:true,observedReleases:1,feedCount:1,feeds:[helm]};
const charts = {loading:false,data:[{namespace:'sources',name:'gateway'}]};

it('resolves only exact Chart references and preserves binding counts, permissions and links',()=>{
  const {rerender} = render(<DistributionCatalog view="helmcharts" result={charts}
    subscriptions={{loading:false,data:[app,{...app,name:'native',feeds:[feed]},{...app,name:'different',feeds:[{...helm,namespace:'test'}]}]}}/>);
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  expect(screen.getByRole('link',{name:'fleet/app'})).toHaveAttribute('href', expect.stringContaining('namespace=fleet&name=app'));
  expect(screen.getByText('绑定 1 个集群')).toBeVisible();
  rerender(<DistributionCatalog view="helmcharts" result={charts} subscriptions={{error:'403',loading:false}}/>);
  expect(screen.getByText(/引用关系未知/)).toBeVisible();
  expect(screen.queryByText(/未发现直接引用/)).toBeNull();
});

it('uses embedded Manifest identity rather than generated names and flags duplicated and unmatched sources',()=>{
  const current={...app,feeds:[feed,helm],feedCount:2};
  const {rerender}=render(<AppResources subscriptions={[current]} manifests={[manifest]} charts={{loading:false,data:[]}}/>);
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  expect(within(screen.getByRole('table',{name:'Manifest 清单列表'})).getByRole('link',{name:'fleet/app'})).toBeVisible();
  fireEvent.click(screen.getByText(/资源引用检查/));
  expect(screen.getByText(/未找到对应的 HelmChart/)).toBeVisible();
  rerender(<AppResources subscriptions={[current]} manifests={[manifest,{...manifest,name:'duplicate'}]} charts={charts}/>);
  expect(screen.getByText(/同一模板对应多个 Manifest/)).toBeInTheDocument();
  expect(screen.queryByText(/未找到对应的 HelmChart/)).toBeNull();
  expect(screen.queryByText('引用订阅 · 1')).toBeNull();
});
