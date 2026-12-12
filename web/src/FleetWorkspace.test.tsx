import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import App from './App';
import { siteKey } from './preferenceStore';

const clusters = ['east','east','east-2'].map((region,i)=>({
  namespace:'ns-'+i,name:'edge-'+i,clusterId:'id-'+i,uid:'uid-'+i,online:true,status:'True',labels:{region},
  evidence:{capacity:{cpu:'3',memory:i===1?undefined:'1G'}},
}));
const sub = {namespace:'demo',name:'ingress',bindingClusterCount:3,bindingClusters:clusters.map(c=>c.namespace+'/'+c.name),
  completionKnown:true,desiredReleases:3,completedReleases:3,observedReleases:3};
function mount(url='/overview') {
  window.history.replaceState({},'',url);
  vi.stubGlobal('fetch',vi.fn(async(input:RequestInfo|URL)=>{
    const path=String(input);
    const data = path.endsWith('/context') ? {name:'parent',configured:true} :
      path.endsWith('/clusters') ? {clusters} : path.endsWith('/subscriptions') ? {subscriptions:[sub]} :
      path.endsWith('/demo/ingress') ? {summary:sub,feeds:[],targetClusters:clusters} : {};
    return new Response(JSON.stringify(data));
  }));
  render(<App/>);
}
afterEach(()=>{window.history.replaceState({},'','/'); localStorage.clear(); vi.unstubAllGlobals();});
it('persists group scope across inventory, application details and history without changing targets',async()=>{
  mount();
  const button=await screen.findByRole('button',{name:'管理集群分组'});
  await screen.findByText('9 核');
  fireEvent.click(button);
  fireEvent.change(screen.getByLabelText('分组名称'),{target:{value:'华东'}});
  fireEvent.change(screen.getByLabelText('精确标签条件'),{target:{value:'region=east'}});
  expect(screen.getByText('成员预览 · 2 个站点')).toBeVisible();
  fireEvent.click(screen.getByRole('button',{name:'保存并查看'}));
  const saved=window.location.search;
  expect(saved).toMatch(/^\?group=.+/);
  expect(screen.getByRole('link',{name:'子集群'}).getAttribute('href')).toContain(saved);
  expect(screen.getByText('6 核')).toBeVisible();
  expect(screen.getByText('1/2 个集群已上报')).toBeVisible();
  fireEvent.click(screen.getByRole('link',{name:'子集群'}));
  expect(await screen.findByText('edge-0')).toBeVisible();
  expect(screen.queryByText('edge-2')).toBeNull();
  expect(window.location.search).toBe(saved);
  fireEvent.click(screen.getByRole('link',{name:'应用分发'}));
  const table=await screen.findByRole('table',{name:'订阅列表'});
  expect(within(table).getByText('2 个集群')).toBeVisible();
  expect(within(table).getByText('3 个集群')).toBeVisible();
  fireEvent.click(within(table).getByRole('link',{name:'ingress'}));
  await screen.findByText('组内已确认绑定');
  expect(window.location.search).toContain(saved.slice(1));
  expect(screen.queryByText('edge-2')).toBeNull();
  act(()=>{window.history.pushState({},'','/clusters'+saved+'&clusterName=edge-2'); window.dispatchEvent(new PopStateEvent('popstate'));});
  expect(screen.getByText(/链接中的站点不在/)).toBeVisible();
  fireEvent.click(screen.getByRole('button',{name:'返回全部集群'}));
  expect(await screen.findByText('edge-2')).toBeVisible();
  expect(vi.mocked(fetch).mock.calls.every(([,init])=>!init?.method || init.method==='GET')).toBe(true);
});
it('does not silently widen an unavailable scope and previews explicit members',async()=>{
  mount('/clusters?group=lost');
  expect(await screen.findByText(/分组已删除/)).toBeVisible();
  await waitFor(()=>expect(screen.getByRole('button',{name:'刷新'})).toBeEnabled());
  expect(screen.queryByText('edge-0')).toBeNull();
  fireEvent.click(screen.getByRole('button',{name:'管理集群分组'}));
  fireEvent.click(screen.getByRole('button',{name:'手动选站点'}));
  fireEvent.change(screen.getByLabelText('分组名称'),{target:{value:'重点站点'}});
  fireEvent.click(screen.getByRole('checkbox',{name:'ns-1 / edge-1'}));
  fireEvent.click(screen.getByText('保存并查看'));
  expect(await screen.findByText('edge-1')).toBeVisible();
  expect(screen.queryByText('edge-0')).toBeNull();
  expect(JSON.parse(localStorage.getItem(siteKey(JSON.stringify(['parent',''])))!).groups[0].ids).toEqual(['id-1']);
});
