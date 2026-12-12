import { useEffect, useMemo, useState } from 'react';
import { Cloud, CloudUpload } from 'lucide-react';
import { apiPath } from './basePath';
import { apiFetch } from './session';
import { Modal } from './WorkspaceActions';
import { canonical, siteKey, keepCopy, lastSync, loadBundle, mergePreferences, snapshot, type Bundle, type Snapshot } from './preferenceStore';

type Review = {local:Bundle; base?:Snapshot; remote:Snapshot};
async function request(shared:string,value?:Snapshot) {
  const response=await apiFetch(apiPath('/preferences'), {
    method:value?'PUT':'GET', cache:'no-store',credentials:'same-origin',
    headers:{'X-Preference-Scope':shared.slice(5),...(value && {'Content-Type':'application/json'})},
    body:value && JSON.stringify(value),
  });
  if (!response.ok) {
    const reason:Record<number,string>={
      400:'部分偏好无法保存，请检查名称、规则和长度。',403:'无同步权限，请联系管理员。',
      409:'其他设备已修改配置，请重新读取并核对冲突。',413:'偏好超出存储上限，请减少内容。',
    };
    throw new Error(reason[response.status] || '服务暂时不可用，请重新读取后重试。');
  }
  return snapshot(await response.json());
}

function copyState(scope:string) {
  try {
    const base=lastSync(scope);
    if (!base) return '仅本机';
    return canonical(base.data)===canonical(loadBundle(scope)) ? '已同步':'未同步';
  } catch {return '未同步';}
}

export function usePreferenceScope(local:string, token?:string) {
  const shared=token ? 'sync:'+token : '';
  const [revision,setRevision]=useState(0);
  useEffect(()=>{
    function changed() {setRevision(n=>n+1);}
    window.addEventListener('storage',changed);
    return ()=>window.removeEventListener('storage',changed);
  },[]);
  // Bind the legacy browser slot to the first verified store seen for this
  // account. A different parent behind the same host gets a fresh local slot.
  const ownerKey=siteKey(local)+'.owner';
  useEffect(()=>{
    try {
      if (shared && !localStorage.getItem(ownerKey)) localStorage.setItem(ownerKey,shared);
    } catch { /* If storage is blocked, sync preview will report it. */ }
  },[shared,ownerKey]);
  const state=useMemo(()=>shared ? copyState(shared) : '仅本机',[shared,revision]);
  let source=local;
  if (shared) {
    try {
      const owner=localStorage.getItem(ownerKey);
      if (owner && owner!==shared) source='local:'+shared;
    } catch { source='local:'+shared; }
  }
  return { shared, state, current:state==='仅本机'?source:shared };
}

function describe(item:unknown) {
  if (item===undefined) return '已删除';
  return JSON.stringify(item,null,2);
}

type Props = ReturnType<typeof usePreferenceScope> & {account:string};
export function PreferenceSync({shared, current, state, account}:Props) {
  const [open,setOpen]=useState(false);
  const [review,setReview]=useState<Review>();
  const [choices,setChoices]=useState<Record<string,string>>({});
  const [busy,setBusy]=useState(false);
  const [notice,setNotice]=useState('');
  const [error,setError]=useState('');
  const localOnly=state==='仅本机';
  const result=review && mergePreferences(review.base?.data,review.local,review.remote.data,
    new Set(Object.keys(choices).filter(id=>choices[id]==='local')));
  const resolved=result?.conflicts.every(c=>choices[c.id]);
  const upload=review && canonical(result?.data)!==canonical(review.remote.data);
  function close() {
    if (busy) return;
    setOpen(false); setReview(undefined); setNotice(''); setError(''); setChoices({});
  }
  async function preview() {
    setError('');setNotice('');setBusy(true);setReview(undefined);setChoices({});
    try {
      const local=loadBundle(current);
      const base=lastSync(shared);
      if (!!base===localOnly) throw new Error('同步状态已变化，请重新打开窗口。');
      setReview({local,base,remote:await request(shared)});
    } catch (cause) {
      setError(cause instanceof Error && !(cause instanceof TypeError) && !(cause instanceof SyntaxError) ? cause.message :
        '读取失败，请检查网络和浏览器中的偏好数据。');
    } finally {setBusy(false);}
  }
  async function commit() {
    if (!review || !result || busy || !resolved) return;
    setError('');setBusy(true);
    function checkDraft() {
      if (canonical(loadBundle(current))!==canonical(review!.local) ||
          lastSync(shared)?.version!==review!.base?.version) throw new Error('本机偏好已变化，请重新读取。');
    }
    try {
      checkDraft();
      const next=upload?await request(shared,{version:review.remote.version,data:result.data}):review.remote;
      checkDraft();
      keepCopy(shared,next);
      setNotice('偏好已同步。本机原件保留，后续修改请再次提交同步。');
    } catch (cause) {
      const reason=cause instanceof Error && !(cause instanceof TypeError) && !(cause instanceof DOMException)
        ? cause.message : '网络或浏览器存储异常，请检查后重试。';
      setError(reason+' 本机内容已保留，请重新读取服务端确认结果。');
    } finally {setBusy(false);setReview(undefined);}
  }
  const pending=state==='未同步' || !!error;
  return <>
    <button type="button" className={'fleet-sync'+(pending?' pending':'')} onClick={()=>setOpen(true)} title="偏好同步">
      {pending?<CloudUpload size={15}/>:<Cloud size={15}/>}偏好同步 · {pending?'未同步':state}
    </button>
    {open && <Modal title="偏好同步" close={close}>
      <div className="fleet-form">
        <p>此工作区使用共用账号 <strong>{account}</strong>。同步后，使用该账号的人都可以查看和修改站点别名、备注、收藏、筛选视图、分组及覆盖规则。请勿记录凭证。</p>
        <p>{localOnly?'请确认原浏览器中的数据属于当前父集群，再预览本机与服务端的差异。确认后才会启用同步副本，本机原件保留。':'手动同步。请在修改后提交，或读取其他设备上的更新。已同步表示上次确认后本机没有改动。'}</p>
        {notice && <p role="status">{notice}</p>}
        {error && <p role="alert">{error}</p>}
        {result && <>
          <div className="fleet-preview">
            <strong>变更 {result.changes.length} · 冲突 {result.conflicts.length} · 相同跳过 {result.skipped}</strong>
            {result.changes.map(c=><span key={c}>{c}</span>)}
          </div>
          {result.conflicts.map(c=><div key={c.id}>
            <strong>{c.title}</strong>
            <details open><summary>两端内容</summary>
              <p>本机</p><pre>{describe(c.local)}</pre>
              <p>服务端</p><pre>{describe(c.remote)}</pre>
            </details>
            <select aria-label={'选择保留版本 '+c.title} value={choices[c.id]||''}
              onChange={e=>setChoices({...choices,[c.id]:e.target.value})}>
              <option value="">请选择保留版本</option><option value="local">保留本机</option><option value="remote">保留服务端</option>
            </select>
          </div>)}
        </>}
        <div className="fleet-foot">
          <button onClick={close} disabled={busy}>取消</button>
          <button onClick={preview} className={review?'':'fleet-primary'} disabled={busy}>
            {busy?'处理中…':localOnly && !review?'预览导入':'重新读取'}</button>
          {review && <button className="fleet-primary" disabled={!resolved||busy} onClick={commit}>
            {upload?'确认提交同步':localOnly?'使用同步副本':'应用服务端版本'}
          </button>}
        </div>
      </div>
    </Modal>}
  </>;
}
