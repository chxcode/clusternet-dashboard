import { render, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { PreferenceSync, usePreferenceScope } from './PreferenceSync';
import { lastSync, loadBundle, siteKey, notifySaved, type Snapshot, blank } from './preferenceStore';

function Workbench({token="scope1"}:{token?:string}) {
  const mode=usePreferenceScope('old',token);
  return <><output>{mode.current}</output><PreferenceSync {...mode} account="alice"/></>;
}
const alias=(name:string)=>({alias:name,note:'',favorite:false});
const stamp=(scope:string,name:string)=>{
  const key=siteKey(scope);
  localStorage.setItem(key,JSON.stringify({...blank,profiles:{'uid:c':alias(name)}}));
};
afterEach(()=>{localStorage.clear();vi.unstubAllGlobals();});
it('previews local migration, re-reads after stale writes and requires explicit decisions',async()=>{
  stamp('old','original');
  let remote:Snapshot={version:'v0',data:{...blank,rules:[]}};
  let writes=0;
  vi.stubGlobal('fetch',vi.fn(async(input:RequestInfo|URL,init?:RequestInit)=>{
    expect(String(input)).toMatch(/\/api\/preferences$/);
    expect(new Headers(init?.headers).get('X-Preference-Scope')).toBe('scope1');
    if(init?.method==='PUT'){
      writes++;
      const request=JSON.parse(String(init.body));
      if(request.version!==remote.version)return new Response('',{status:409});
      remote={version:'new-'+writes,data:request.data};
    }
    return new Response(JSON.stringify(remote));
  }));
  const v=render(<Workbench/>);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('偏好同步 · 仅本机'));
  fireEvent.click(screen.getByText('预览导入'));
  await screen.findByText('确认提交同步');
  expect(writes).toBe(0);
  fireEvent.click(screen.getByText('取消'));
  expect(lastSync('sync:scope1')).toBeUndefined();
  fireEvent.click(screen.getByText('偏好同步 · 仅本机'));
  fireEvent.click(screen.getByText('预览导入'));
  fireEvent.click(await screen.findByText('确认提交同步'));
  expect(await screen.findByText('sync:scope1')).toBeVisible();
  expect(writes).toBe(1);
  fireEvent.click(screen.getByLabelText('关闭'));
  stamp('sync:scope1','left'); notifySaved(siteKey('sync:scope1'));
  fireEvent.click(await screen.findByText('偏好同步 · 未同步'));
  fireEvent.click(screen.getByText('重新读取'));
  await screen.findByText('确认提交同步');
  remote={version:'v2',data:{...remote.data,profiles:{'uid:c':alias('right')}}};
  fireEvent.click(screen.getByText('确认提交同步'));
  expect(await screen.findByText(/其他设备已修改/)).toBeVisible();
  expect(loadBundle('sync:scope1').profiles['uid:c'].alias).toBe('left');
  fireEvent.click(screen.getByText('重新读取'));
  const choice=await screen.findByRole('combobox');
  expect(screen.getByText('应用服务端版本')).toBeDisabled();
  fireEvent.change(choice,{target:{value:'local'}});
  fireEvent.click(screen.getByText('确认提交同步'));
  await waitFor(()=>expect(remote.data.profiles['uid:c'].alias).toBe('left'));
  expect(loadBundle('old').profiles['uid:c'].alias).toBe('original');
  v.unmount();
  render(<Workbench/>);
  expect(await screen.findByText('偏好同步 · 已同步')).toBeVisible();
});

it('isolates the original browser slot on a different parent with the same account and path',()=>{
  stamp('old','parent-one');
  const v=render(<Workbench/>);
  expect(screen.getByText('old')).toBeVisible();
  v.rerender(<Workbench token="parent-two"/>);
  const scope=screen.getByRole('status').textContent!;
  expect(scope).not.toEqual('old');
  expect(loadBundle(scope).profiles).toEqual({});
  expect(loadBundle('old').profiles['uid:c'].alias).toBe('parent-one');
});
