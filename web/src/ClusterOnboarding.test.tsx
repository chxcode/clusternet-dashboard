import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ClusterOnboarding } from './ClusterOnboarding';
import { RegistrationCatalog } from './ResourceCatalog';
import type {Cluster, ClusterApplication, Registration} from './api';
import { coverageKey } from './preferenceStore';

const cluster:Cluster = {name:'edge', namespace:'east', uid:'u', clusterId:'one', online:true,status:'Online',
  agentVersion:'v1',lastObservedTime:new Date().toISOString(),evidence:{heartbeatFrequencySeconds:120, capacity:{cpu:'2',memory:'2Gi'}}};
const reg:Registration = {name:'request-east',uid:'r',clusterID:'one',managedCluster:'edge',dedicatedNamespace:'east',result:'Approved'};
const feed = {kind:'Deployment',name:'gateway',apiVersion:'apps/v1'};
afterEach(()=>{vi.restoreAllMocks(); localStorage.clear();});

it('links a registration only after unambiguous approval, ID and identity checks',()=>{
  const page=(clusters:Cluster[], record=reg)=><RegistrationCatalog result={{data:[record],loading:false}}
    clusters={{data:clusters,loading:false}}/>;
  const view=render(page([]));
  fireEvent.click(screen.getByRole('button',{name:'详情'}));
  expect(screen.getByText('已批准 · 等待创建 ManagedCluster')).toBeVisible();
  view.rerender(page([cluster,{...cluster,namespace:'west',clusterId:'two'}]));
  expect(screen.getByRole('link',{name:'east/edge'})).toHaveAttribute('href',expect.stringContaining('clusterRef=one'));
  view.rerender(page([{...cluster,clusterId:'two'}]));
  expect(screen.getByText(/身份冲突/)).toBeVisible();
  expect(screen.queryByRole('link',{name:'east/edge'})).toBeNull();
  view.rerender(page([cluster],{...reg,result:'Denied'}));
  expect(screen.getByText('审批未通过')).toBeVisible();
  view.rerender(page([cluster],{...reg,result:'Pending'}));
  expect(screen.getByText('等待审批')).toBeVisible();
});

it('keeps old capacities without passing stale heartbeats and does not infer approval or health',async()=>{
  const old = {...cluster,lastObservedTime:new Date(Date.now()-600_000).toISOString(),
    evidence:{heartbeatFrequencySeconds:30,capacity:{cpu:'2'}}};
  vi.spyOn(globalThis,'fetch').mockResolvedValue(new Response(JSON.stringify({registrations:[]})));
  render(<ClusterOnboarding cluster={old} allClusters={[old]} preferenceScope="desk"/>);
  fireEvent.click(screen.getByText('接入检查'));
  expect(await screen.findByText(/未找到对应注册记录/)).toBeVisible();
  expect(screen.getByText(/心跳过期/)).toBeVisible();
  expect(screen.getByText(/10 分钟前/)).toBeVisible();
  const list=within(screen.getByRole('list',{name:'接入检查结果'}));
  expect(list.getByText('CPU 容量').parentElement).toHaveTextContent('2 核');
  expect(list.getByText('内存容量').parentElement).toHaveTextContent('未上报');
  expect(screen.getByText('业务验收 · 未配置')).toBeVisible();
});

it('includes a site missing its expected labels, then verifies binding, reports and ready replicas separately',async()=>{
  localStorage.setItem(coverageKey('desk'),JSON.stringify([{name:'Production',scope:'labels',labels:'env=prod',ids:[],subscriptions:['apps/video']}]));
  let app:ClusterApplication = {name:'video',namespace:'apps',feeds:[feed],matched:false,bound:false};
  const call=vi.spyOn(globalThis,'fetch').mockImplementation(async url=>new Response(JSON.stringify(
    String(url).includes('/registrations') ? {registrations:[reg]} : [app])));
  const refresh = vi.fn();
  const page=(revision:number,sourceError?:string)=><ClusterOnboarding cluster={revision ? {...cluster,labels:{env:'prod'}} : cluster}
    allClusters={[cluster]} preferenceScope="desk" revision={revision} onRefresh={refresh} sourceError={sourceError}/>;
  const view=render(page(0));
  expect(call).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('接入检查'));
  expect(await screen.findByText('基础接入 · 通过')).toBeVisible();
  fireEvent.change(screen.getByLabelText('验收规则'),{target:{value:'Production'}});
  expect(await screen.findByText(/缺少或不符 · env=prod/)).toBeVisible();
  expect(await screen.findByText('标签未匹配')).toBeVisible();
  expect(screen.getByRole('link',{name:'apps/video'})).toHaveAttribute('href',expect.stringContaining('namespace=apps&name=video'));
  fireEvent.click(screen.getByRole('button',{name:'重新检查'}));
  expect(refresh).toHaveBeenCalledOnce();
  app = {...app,matched:true,bound:true};
  view.rerender(page(1));
  expect(await screen.findByText('未回报')).toBeVisible();
  expect(screen.queryByText('业务验收 · 通过')).toBeNull();
  app = {...app, feedReports:[{...feed,available:true,replicaStatus:{replicas:1,readyReplicas:1}}]};
  view.rerender(page(2));
  expect(await screen.findByText('业务验收 · 通过')).toBeVisible();
  app = {...app, feedReports:[{...feed,available:true,replicaStatus:{replicas:1,readyReplicas:1,unavailableReplicas:2}}]};
  view.rerender(page(3));
  expect(await screen.findByText(/不可用副本 2/)).toBeVisible();
  expect(screen.getByText('业务验收 · 待验收')).toBeVisible();
  expect(screen.queryByText('业务验收 · 通过')).toBeNull();
  view.rerender(page(4,'读取失败'));
  expect(screen.queryByText('业务验收 · 通过')).toBeNull();
  expect(screen.queryByText('基础接入 · 通过')).toBeNull();
});

it('distinguishes a request with no status from conflicting assignments',()=>{
  const pending:Registration={name:'request-east',uid:'r',clusterID:'one'};
  const page=(record:Registration, sites:Cluster[]=[]) => <RegistrationCatalog result={{loading:false,data:[record]}}
    clusters={{loading:false,data:sites}}/>;
  const view=render(page(pending));
  fireEvent.click(screen.getByRole('button',{name:'详情'}));
  expect(screen.getByText('等待审批 · 结果未上报')).toBeVisible();
  view.rerender(page({...pending,dedicatedNamespace:'east'}));
  expect(screen.getByText('审批结果待核实')).toBeVisible();
  view.rerender(page({...pending,namespaceEvidence:'occupied'}));
  expect(screen.getByText('审批结果待核实')).toBeVisible();
  view.rerender(page(pending,[cluster]));
  expect(screen.getByText('审批结果待核实')).toBeVisible();
});

it('retains previous readiness evidence but never accepts an offline site or stale heartbeat',async()=>{
  localStorage.setItem(coverageKey('desk'),JSON.stringify([{name:'Production',scope:'all',labels:'',ids:[],subscriptions:['apps/video']}]));
  const app:ClusterApplication = {name:'video',namespace:'apps',feeds:[feed],matched:true,bound:true,
    feedReports:[{...feed,available:true,replicaStatus:{replicas:1,readyReplicas:1}}]};
  vi.spyOn(globalThis,'fetch').mockImplementation(async url=>new Response(JSON.stringify(
    String(url).includes('/registrations') ? {registrations:[reg]} : [app])));
  const page=(site:Cluster)=><ClusterOnboarding cluster={site} allClusters={[site]} preferenceScope="desk"/>;
  const view=render(page(cluster));
  fireEvent.click(screen.getByText('接入检查'));
  fireEvent.change(await screen.findByLabelText('验收规则'),{target:{value:'Production'}});
  expect(await screen.findByText('业务验收 · 通过')).toBeVisible();
  for (const site of [{...cluster,online:false,status:'Offline'},
    {...cluster,lastObservedTime:new Date(Date.now()-500_000).toISOString()},
    {...cluster,lastObservedTime:undefined}]) {
    view.rerender(page(site));
    expect(screen.getByText('业务验收 · 待核实')).toBeVisible();
    expect(screen.getByText('已就绪')).toBeVisible();
    expect(screen.getByText(/历史回报/)).toBeVisible();
  }
  view.rerender(<ClusterOnboarding cluster={cluster} allClusters={[cluster,{...cluster,namespace:'west',uid:'second'}]} preferenceScope="desk"/>);
  expect(screen.getByText('业务验收 · 待核实')).toBeVisible();
  expect(screen.getByText('已绑定')).toBeVisible();
  expect(screen.getByText('未知 · 目标缺失或身份冲突')).toBeVisible();
  expect(screen.queryByText('已就绪')).toBeNull();
});
