import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { DistributionCatalog } from './ResourceCatalog';
import { AppResources } from './AppResources';
import type { Subscription } from './api';

const source = {apiVersion:'apps.clusternet.io/v1alpha1', kind:'HelmChart', namespace:'apps', name:'gateway'};
const inventory = {loading:false, data:[{namespace:'apps',name:'gateway'}, {namespace:'other',name:'gateway'}]};
const cluster = (name:string) => ({name,namespace:'ns-'+name,clusterId:'id-'+name,online:true,status:'Ready'});
const clusters = {data:['a','b','c'].map(cluster),loading:false};
const sub: Subscription = {name:'sub',namespace:'apps',uid:'prod',desiredReleases:2,observedReleases:2,
  completedReleases:2,completionKnown:true,status:'Completed',feeds:[source],feedCount:1,
  bindingClusters:['ns-a/a','ns-b/b'],bindingClusterCount:2};
const other = {...sub,name:'test',uid:'test',bindingClusters:['b','ns-c/c']};
const subscriptions = {loading:false,data:[sub,other]};
const manifest = {name:'generated',namespace:'catalog',templateName:'gateway',templateAPIVersion:'apps/v1',
  templateNamespace:'apps',templateKind:'Deployment'};
const feed = {...source,kind:'Deployment',apiVersion:'apps/v1'};

afterEach(()=>{ vi.unstubAllGlobals(); window.history.replaceState({},'', '/'); });

it('counts unique sites across subscriptions and inspects only the requested site on demand',async()=>{
  const release={name:'gateway',namespace:'ns-b',subscriptionName:'test',subscriptionNamespace:'apps',subscriptionUid:'test',
    clusterId:'id-b',clusterName:'b',targetNamespace:'default',chartVersion:'1.2',phase:'deployed'};
  const rule={name:'limits',feed:source,policy:'ApplyLater',clusterSelector:'region=east',overrideCount:1};
  const data:Record<string,unknown>={
    helmreleases:{helmReleases:[release,{...release,subscriptionName:'sub',subscriptionUid:'old'}]},
    'clusters/ns-b/b/globalizations':[rule],
    localizations:{localizations:[{...rule,name:'local',namespace:'ns-b'},{...rule,name:'ignored',namespace:'ns-c'}]},
  };
  const fetch=vi.fn(async (url:string)=>{
    const payload=data[url.split('/api/')[1]];
    return new Response(JSON.stringify(payload),{status:payload?200:403});
  });
  vi.stubGlobal('fetch',fetch);
  render(<DistributionCatalog view="helmcharts" result={inventory} subscriptions={subscriptions} clusters={clusters} />);
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unused'}});
  expect(screen.getByText('other')).toBeVisible();
  expect(screen.queryByText('apps')).toBeNull();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'overlap'}});
  expect(screen.queryByText('other')).toBeNull();
  fireEvent.click(screen.getByText('引用订阅 · 2'));
  expect(screen.getByText('3 个站点 · 1 个重叠')).toBeVisible();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'查看站点与配置'}));
  const dialog=within(screen.getByRole('dialog'));
  expect(dialog.getByRole('link',{name:'ns-b/b'})).toHaveAttribute('href',expect.stringContaining('clusterRef=id-b'));
  fireEvent.change(dialog.getByLabelText('核对目标站点'),{target:{value:'ns-b/b'}});
  expect(await dialog.findByText('limits')).toBeVisible();
  expect(await dialog.findByText('ns-b/local')).toBeVisible();
  expect(dialog.queryByText('ns-c/ignored')).toBeNull();
  expect(dialog.getByText(/实际生效情况未知/)).toBeVisible();
  expect(dialog.getByText(/发布归属待核实/)).toBeVisible();
  expect(dialog.getByRole('link',{name:/default\/gateway/})).toHaveAttribute('href',expect.stringContaining('namespace=ns-b'));
  expect(dialog.getByText(/1\.2/)).toBeVisible();
  fireEvent.click(dialog.getByRole('button',{name:'关闭'}));
  expect(screen.queryByRole('dialog')).toBeNull();
});

it('never infers an overlap from ambiguous legacy bindings, missing records or failed reads',()=>{
  const ambiguous={data:[...clusters.data,{...cluster('b'),namespace:'copy',clusterId:'copy'}],loading:false};
  const {rerender}=render(<DistributionCatalog view="helmcharts" result={inventory} subscriptions={subscriptions} clusters={ambiguous}/>);
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'overlap'}});
  expect(screen.getByText('没有匹配当前条件的资源。')).toBeVisible();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'shared'}});
  fireEvent.click(screen.getByText('引用订阅 · 2'));
  expect(screen.getByText(/绑定归属待核实/)).toBeVisible();
  rerender(<DistributionCatalog view="helmcharts" result={inventory} subscriptions={{...subscriptions,error:'403'}} clusters={clusters}/>);
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unused'}});
  expect(screen.getByText('没有匹配当前条件的资源。')).toBeVisible();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unknown'}});
  expect(screen.getAllByText(/引用关系未知/)).toHaveLength(2);
});

it('resolves the reverse link by template identity and distinguishes a missing resource from denied access',()=>{
  const subscription={...sub,feeds:[source,feed],feedCount:2};
  const {rerender}=render(<AppResources subscriptions={[subscription]} charts={{data:[],loading:false}} manifests={[manifest]} clusters={clusters}/>);
  fireEvent.click(screen.getByText('声明资源 · 2'));
  expect(screen.getByRole('link',{name:'catalog/generated'})).toHaveAttribute('href',expect.stringContaining('view=manifests&resource=catalog%2Fgenerated'));
  fireEvent.click(screen.getByText(/资源引用检查/));
  fireEvent.change(screen.getByLabelText('筛选引用问题'),{target:{value:'missing'}});
  expect(screen.getByText(/未找到对应的 HelmChart/)).toBeVisible();
  rerender(<AppResources subscriptions={[subscription]} charts={{error:'403',loading:false}} manifests={[manifest]} clusters={clusters}/>);
  expect(screen.queryByText(/未找到对应的 HelmChart/)).toBeNull();
  fireEvent.change(screen.getByLabelText('筛选引用问题'),{target:{value:'unknown'}});
  expect(screen.getByText(/HelmChart 引用未知/)).toBeVisible();
});

it('supports a precise Manifest deep link and filters shared and duplicated templates independently',()=>{
  window.history.replaceState({},'', '/subscriptions?view=manifests&resource=catalog%2Fgenerated');
  const otherSource={...manifest,name:'other',templateName:'different'};
  render(<AppResources onlyManifests subscriptions={[{...sub,feeds:[feed]},{...other,feeds:[feed]}]}
    manifests={[manifest,otherSource,{...otherSource,name:'copy'}]} clusters={clusters}/>);
  expect(screen.getByText('generated')).toBeVisible();
  expect(screen.queryByText('copy')).toBeNull();
  fireEvent.click(screen.getByText('显示全部'));
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'shared'}});
  expect(screen.getByText('generated')).toBeVisible();
  expect(screen.queryByText('copy')).toBeNull();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unknown'}});
  expect(screen.getAllByText(/模板重复/)).toHaveLength(2);
  expect(screen.queryByText('generated')).toBeNull();
});

it('treats incomplete metadata and stale permission results as unknown and does not match empty namespaced identities',()=>{
  const incomplete={...manifest,templateNamespace:undefined};
  const current={...sub,feeds:[{...feed,namespace:undefined}]};
  const {rerender}=render(<AppResources subscriptions={[current]} manifests={[incomplete]} charts={inventory} clusters={clusters}/>);
  expect(screen.queryByText(/引用订阅 ·/)).toBeNull();
  expect(screen.getByText(/引用关系未知/)).toHaveTextContent('资源标识不完整');
  rerender(<AppResources subscriptions={[{...sub,feedCount:2,feeds:[source]}]} manifests={[manifest]} charts={inventory} clusters={clusters}/>);
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unused'}});
  expect(screen.queryByText('generated')).toBeNull();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'unknown'}});
  expect(screen.getByText('generated')).toBeVisible();
  rerender(<AppResources subscriptions={[sub]} manifests={[manifest]} charts={inventory} clusters={clusters} manifestError="403"/>);
  expect(screen.getByText(/引用关系未知/)).toHaveTextContent('403');
});

it('retains cluster-scoped identities and avoids reporting multiple references for one subscription',()=>{
  const global={apiVersion:'v1',kind:'Namespace',name:'public'};
  render(<AppResources subscriptions={[{...sub,feedCount:2,feeds:[global,global]}]} charts={inventory} clusters={clusters}
    manifests={[{...manifest,templateAPIVersion:global.apiVersion,templateName:global.name,templateKind:global.kind,templateNamespace:undefined}]} />);
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  expect(screen.getByText('2 个站点 · 0 个重叠')).toBeVisible();
  fireEvent.change(screen.getByLabelText('筛选引用关系'),{target:{value:'shared'}});
  expect(screen.queryByText('generated')).toBeNull();
});

it('preserves exact bindings when the subscription declares multiple Charts and release attribution is uncertain',async()=>{
  const fetch=vi.fn(async (url:string,_init?:RequestInit)=>{
    const path=url.split('/api/')[1];
    const record={name:'inst',namespace:'ns-a',clusterName:'a',subscriptionName:'sub',subscriptionNamespace:'apps',targetNamespace:'default'};
    return path==='helmreleases' ? new Response(JSON.stringify({helmReleases:[record]})) : new Response('',{status:403});
  });
  vi.stubGlobal('fetch',fetch);
  render(<DistributionCatalog view="helmcharts" result={inventory} clusters={clusters}
    subscriptions={{loading:false,data:[{...sub,feedCount:2,feeds:[source,{...source,name:'collector'}]}]}}/>);
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  fireEvent.click(screen.getByRole('button',{name:'查看站点与配置'}));
  const dialog=within(screen.getByRole('dialog'));
  fireEvent.change(dialog.getByLabelText('核对目标站点'),{target:{value:'ns-a/a'}});
  expect(await dialog.findByText(/无法唯一确定 Chart/)).toBeVisible();
  expect(dialog.queryByText(/default\/inst/)).toBeNull();
  expect(dialog.getByRole('link',{name:'ns-a/a'})).toBeVisible();
  expect(await dialog.findAllByText(/覆盖规则未知/)).toHaveLength(2);
  expect(dialog.queryByText(/未发现可确认的关联规则/)).toBeNull();
  for (const [,init] of fetch.mock.calls) expect(init?.method || 'GET').toBe('GET');
});

it('keeps an empty binding list distinct from missing, partial and invalid site inventories',()=>{
  const renderOne=(s:Subscription, data=clusters.data)=><DistributionCatalog view="helmcharts" result={inventory}
    subscriptions={{loading:false,data:[s]}} clusters={{loading:false,data}}/>;
  const {rerender}=render(renderOne({...sub,bindingClusters:null,bindingClusterCount:null}));
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  expect(screen.getByText('站点范围待核实')).toBeVisible();
  expect(screen.getByText(/绑定名单未上报/)).toBeVisible();
  rerender(renderOne({...sub,bindingClusters:[],bindingClusterCount:0}));
  expect(screen.getByText('0 个站点 · 0 个重叠')).toBeVisible();
  rerender(renderOne({...sub,bindingClusters:['ns-a/a']}));
  expect(screen.getByText(/绑定名单不完整/)).toBeVisible();
  expect(screen.getByText('已核实 1 个站点 · 0 个重叠')).toBeVisible();
  rerender(renderOne({...sub,bindingClusters:['a'],bindingClusterCount:1},[{...cluster('a'),namespace:''}]));
  expect(screen.getByText('站点范围待核实')).toBeVisible();
  expect(screen.queryByRole('button',{name:'查看站点与配置'})).toBeNull();
});

it('does not associate the wrong Chart with an otherwise matching site and subscription',async()=>{
  vi.stubGlobal('fetch',vi.fn(async(url:string)=>{
    const record={name:'inst',namespace:'ns-a',clusterName:'a',subscriptionName:'sub',subscriptionNamespace:'apps',
      targetNamespace:'default',chart:'retired',chartVersion:'old-version'};
    return new Response(JSON.stringify(url.endsWith('/helmreleases')?{helmReleases:[record]}:
      url.endsWith('/globalizations')?[]:{localizations:[]}));
  }));
  render(<DistributionCatalog view="helmcharts" clusters={clusters} result={{loading:false,data:[{...inventory.data[0],chart:'current'}]}}
    subscriptions={{loading:false,data:[sub]}}/>);
  fireEvent.click(screen.getByText('引用订阅 · 1'));
  fireEvent.click(screen.getByRole('button',{name:'查看站点与配置'}));
  fireEvent.change(screen.getByLabelText('核对目标站点'),{target:{value:'ns-a/a'}});
  expect(await screen.findByText(/与当前 Chart 声明不同/)).toBeVisible();
  expect(screen.queryByText(/old-version/)).toBeNull();
});
