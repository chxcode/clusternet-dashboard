import { canonical } from './preferenceStore';
import { useState } from 'react';
import { Check, Layers3, Plus, Settings2, Trash2, X } from 'lucide-react';
import type { Cluster } from './api';
import type { ClusterPreferences } from './ClusterPreferences';
import { resolveGroup, type FleetGroup } from './fleetGroups';
import { Modal } from './WorkspaceActions';
import './fleet.css';

type Props = {
  active: string; preferences:ClusterPreferences;
  clusters?: Cluster[]; count?:number; disabled?: boolean;
  onSelect:(id:string)=>void;
};
const seed:FleetGroup = { id:'',name:'',mode:'labels',ids:[],labels:'' };
function newId() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), n=>n.toString(16).padStart(2,'0')).join('');
}

function GroupEditor({active,preferences,clusters=[],disabled,onSelect,close}:Props & {close:()=>void}) {
  const [draft,setDraft] = useState(preferences.groups.find(g=>g.id===active) || seed);
  const [original,setOriginal]=useState(draft);
  const stale=!!original.id && canonical(original)!==canonical(preferences.groups.find(g=>g.id===original.id));
  const [error,setError] = useState('');
  const [deleting,setDeleting] = useState(false);
  const [search,setSearch] = useState('');
  const {members,invalid,unresolved} = resolveGroup(draft,clusters);
  const ids = new Map<string, number>();
  for (const c of clusters) if (c.clusterId) ids.set(c.clusterId,1+(ids.get(c.clusterId)??0));
  const unavailable = draft.ids.filter(id=>ids.get(id)!==1);
  const label=(c:Cluster)=>[preferences.profile(c.uid).alias,c.namespace,c.name].filter(Boolean).join(' / ');
  function save() {
    const name=draft.name.trim();
    if (preferences.groups.some(g=>g.name===name && g.id!==draft.id)) {setError('分组名称重复，请换一个名称。');return;}
    const group={...draft,id:draft.id||newId(),name,
      ids:draft.mode==='ids'?draft.ids:[],labels:draft.mode==='labels'?draft.labels.trim():''};
    if (!preferences.saveGroup(group)) {setError('无法保存，请检查浏览器存储。');return;}
    onSelect(group.id);
    close();
  }
  return <Modal title="管理集群分组" close={close}>
    <div className="fleet-form">
      <p>仅筛选查看范围，不影响发布目标或订阅。{preferences.synced?'共用账号可见，保存后请提交同步。':'分组保存在当前浏览器。'}</p>
      {!!preferences.groups.length && <div className="fleet-tabs">
        <button aria-pressed={!draft.id} onClick={()=>{setDraft(seed);setOriginal(seed);setDeleting(false);setError('');}}><Plus size={14}/>新建分组</button>
        {preferences.groups.map(g=><button key={g.id} aria-pressed={draft.id===g.id} onClick={()=>{setDraft(g);setOriginal(g);setDeleting(false);setError('');}}>{g.name}</button>)}
      </div>}
      <label>分组名称<input value={draft.name} maxLength={40} placeholder="例如 华东站点" onChange={e=>setDraft({...draft,name:e.target.value})}/></label>
      <div className="fleet-tabs">
        <button aria-pressed={draft.mode==='labels'} onClick={()=>setDraft({...draft,mode:'labels'})}>按标签匹配</button>
        <button aria-pressed={draft.mode==='ids'} onClick={()=>setDraft({...draft,mode:'ids'})}>手动选站点</button>
      </div>
      {draft.mode==='labels' ? <>
        <label>精确标签条件<input value={draft.labels} placeholder="region=east,env=prod" maxLength={512}
          onChange={e=>setDraft({...draft,labels:e.target.value})}/></label>
        <p>用逗号分隔多个条件。满足所有条件的站点会自动加入。</p>
      </> : <>
        <input type="search" aria-label="查找站点" placeholder="查找名称、别名或注册 ID" value={search} onChange={e=>setSearch(e.target.value)}/>
        <div className="fleet-options">{clusters.filter(c=>(label(c)+' '+(c.clusterId||'')).toLowerCase().includes(search.trim().toLowerCase())).map(c=>{
          const id = c.clusterId || '';
          const valid = ids.get(id)===1;
          return <label key={c.namespace+'/'+c.name}>
            <input type="checkbox" disabled={!valid} checked={valid && draft.ids.includes(id)}
              onChange={e=>setDraft({...draft,ids:e.target.checked?[...draft.ids,id]:draft.ids.filter(x=>x!==id)})}/>
            {label(c)}{!valid && ' · 注册 ID 缺失或重复'}</label>;
        })}
        {unavailable.map(id=><label key={id}><input type="checkbox" checked onChange={()=>setDraft({...draft,ids:draft.ids.filter(x=>x!==id)})}/>
          待核实 · {id}</label>)}</div>
      </>}
      <div className="fleet-preview">
        <strong>{disabled?'集群清单不可用':invalid?'请填写有效的 Kubernetes 标签或选取站点':'成员预览 · '+members.length+' 个站点'}</strong>
        {!!unresolved && <p>{unresolved} 个注册 ID 待核实</p>}
        <ul>{members.map(c=><li key={c.namespace+'/'+c.name}><Check size={13}/>{label(c)}</li>)}</ul>
      </div>
      {stale && <p role="alert">分组已在其他页面变更，请重新选择后编辑。</p>}
      {error && <p role="alert">{error}</p>}
      <div className="fleet-foot">
        {draft.id && <button className="fleet-remove" disabled={stale} onClick={()=>{
          if (!deleting) {setDeleting(true);return;}
          if (!preferences.removeGroup(draft.id)) {setError('删除失败，请检查浏览器存储。');return;}
          close();
        }}><Trash2 size={14}/>{deleting?'确认删除此分组':'删除'}</button>}
        <button onClick={close}>取消</button>
        <button className="fleet-primary" disabled={disabled||stale||invalid||!draft.name.trim()} onClick={save}>保存并查看</button>
      </div>
    </div>
  </Modal>;
}

export function FleetSelector(props:Props) {
  const {active,preferences,count,onSelect}=props;
  const [open,setOpen] = useState(false);
  return <div className={'fleet-select'+(active?' active':'')}>
    <Layers3 size={15}/>
    <select value={active} aria-label="查看集群分组" onChange={e=>onSelect(e.target.value)}>
      <option value="">全部集群</option>
      {active && !preferences.groups.some(g=>g.id===active) && <option value={active}>分组不可用</option>}
      {preferences.groups.map(g=><option value={g.id} key={g.id}>{g.name}</option>)}
    </select>
    <span>{count??'—'}</span>
    <button type="button" disabled={props.disabled} onClick={()=>setOpen(true)} aria-label="管理集群分组" title="管理集群分组"><Settings2 size={15}/></button>
    {active && <button type="button" title="返回全部集群" aria-label="返回全部集群" onClick={()=>onSelect('')}><X size={14}/></button>}
    {open && <GroupEditor {...props} close={()=>setOpen(false)}/>}
  </div>;
}
