import { useState } from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { type ClusterFilterValue, ClusterFilters } from './ClusterFilters';
import { filterClusters } from './clusterFiltering';
import { ClusterList } from './ClusterList';
import { useClusterPreferences } from './ClusterPreferences';

function App({scope = 'alpha', uid = 'uid1'}: {scope?:string; uid?:string}) {
  const preferences = useClusterPreferences(scope);
  const clusters = [{name:'edge-1',namespace:'east',uid,status:'Online',online:true}, {name:'edge-2',uid:'uid2',status:'Offline',online:false}];
  const [value,setValue] = useState<ClusterFilterValue>({status:'all',app:'all',labelQuery:''});
  return <>
    <ClusterFilters clusters={clusters} value={value} onChange={setValue} preferences={preferences} />
    <ClusterList clusters={filterClusters(clusters,value,preferences)} loading={false} preferences={preferences} />
  </>;
}

afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); });

it('keeps identity visible, searches aliases and scopes notes and favorites to a workspace, account and UID', () => {
  const {rerender} = render(<App/>);
  fireEvent.click(screen.getByRole('button',{name:'查看 edge-1 的集群诊断'}));
  fireEvent.click(screen.getByText('站点备注'));
  fireEvent.change(screen.getByLabelText('站点别名'),{target:{value:'Harbor'}});
  fireEvent.change(screen.getByLabelText('业务备注'),{target:{value:'Network access by appointment'}});
  fireEvent.click(screen.getByLabelText('收藏此集群'));
  fireEvent.click(screen.getByRole('button',{name:'保存到本机'}));
  expect(screen.getByText('Harbor')).toBeVisible();
  expect(screen.getByText('edge-1')).toBeVisible();
  fireEvent.change(screen.getByRole('searchbox'), {target:{value:'harbor'}});
  expect(screen.queryByText('edge-2')).toBeNull();
  expect(screen.getByText('edge-1')).toBeVisible();
  fireEvent.change(screen.getByRole('searchbox'), {target:{value:''}});
  fireEvent.click(screen.getByRole('button',{name:'仅看收藏'}));
  expect(screen.queryByText('edge-2')).toBeNull();
  fireEvent.click(screen.getByRole('button',{name:'仅看收藏'}));
  rerender(<App scope="other"/>);
  expect(screen.queryByText('Harbor')).toBeNull();
  expect(screen.queryByDisplayValue('Network access by appointment')).toBeNull();
  rerender(<App uid="recreated"/>);
  expect(screen.queryByText('Harbor')).toBeNull();
  rerender(<App/>);
  expect(screen.getByText('Harbor')).toBeVisible();
  expect(screen.getByDisplayValue('Network access by appointment')).toBeInTheDocument();
});

it('saves a named shortcut to filters, supports reopening and deletion without changing the source', () => {
  const {unmount} = render(<App/>);
  fireEvent.change(screen.getByLabelText('按状态筛选'), {target:{value:'attention'}});
  fireEvent.click(screen.getByText('我的视图'));
  fireEvent.change(screen.getByLabelText('视图名称'), {target:{value:'On call'}});
  fireEvent.click(screen.getByRole('button',{name:'保存当前筛选'}));
  unmount();
  render(<App/>);
  fireEvent.click(screen.getByText('我的视图'));
  fireEvent.click(screen.getByRole('button',{name:'On call'}));
  expect(screen.queryByText('edge-1')).toBeNull();
  expect(screen.getByText('edge-2')).toBeVisible();
  fireEvent.click(screen.getByRole('button',{name:'删除视图 On call'}));
  expect(screen.queryByText('On call')).toBeNull();
  expect(screen.getByLabelText('按状态筛选')).toHaveValue('attention');
});

it('never claims a local save succeeded if storage rejected it', () => {
  vi.spyOn(Storage.prototype,'setItem').mockImplementation(()=>{throw new Error('QuotaExceeded');});
  render(<App/>);
  fireEvent.click(screen.getByRole('button',{name:'查看 edge-1 的集群诊断'}));
  fireEvent.click(screen.getByText('站点备注'));
  fireEvent.change(screen.getByLabelText('站点别名'),{target:{value:'Harbor'}});
  fireEvent.click(screen.getByRole('button',{name:'保存到本机'}));
  expect(screen.getByRole('alert')).toHaveTextContent('没有保存');
  expect(screen.queryByText('Harbor')).toBeNull();
});

it('separates missing evidence from a reported problem in onboarding', () => {
  render(<App/>);
  fireEvent.click(screen.getByRole('button',{name:'查看 edge-2 的集群诊断'}));
  fireEvent.click(screen.getByText('接入检查'));
  const checks = within(screen.getByRole('list',{name:'接入检查结果'}));
  expect(checks.getByText('注册 ID').parentElement).toHaveTextContent('未上报');
  expect(checks.getByText('集群连接').parentElement).toHaveTextContent('未就绪');
});

it('refreshes clean note forms and prevents a stale open draft from overwriting another tab',()=>{
  render(<App/>);
  fireEvent.click(screen.getByRole('button',{name:'查看 edge-1 的集群诊断'}));
  fireEvent.click(screen.getByText('站点备注'));
  fireEvent.change(screen.getByLabelText('业务备注'),{target:{value:'first'}});
  fireEvent.click(screen.getByRole('button',{name:'保存到本机'}));
  const key=Object.keys(localStorage).find(k=>k.includes('site.v1'))!;
  const update=(text:string)=>{
    const value=JSON.parse(localStorage.getItem(key)!);
    value.profiles['uid:uid1'].note=text;
    localStorage.setItem(key,JSON.stringify(value));
    fireEvent(window,new StorageEvent('storage',{key}));
  };
  update('second');
  expect(screen.getByLabelText('业务备注')).toHaveValue('second');
  fireEvent.click(screen.getByLabelText('收藏此集群'));
  update('third');
  expect(screen.getByRole('button',{name:'保存到本机'})).toBeDisabled();
  fireEvent.click(screen.getByText('载入最新备注'));
  expect(screen.getByLabelText('业务备注')).toHaveValue('third');
});
