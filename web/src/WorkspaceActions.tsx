import { WorkspaceLink } from './WorkspaceLink';
import type { ClusterPreferences } from './ClusterPreferences';
import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from 'react';
import { ArrowUpRight, Box, ChevronDown, FileCode2, Layers, Network, Plus, Search, X } from 'lucide-react';
import { fetchClusters, fetchHelmCharts, fetchHelmReleases, fetchSubscriptions, type HelmChart } from './api';
import { useResource } from './useResource';
import { clusterURL } from './clusterFiltering';
import { pathForPage } from './routing';
import { DeploymentDialog } from './DeploymentDialog';
const WorkloadPublishDialog = lazy(()=>import('./WorkloadPublishDialog').then(m=>({default:m.WorkloadPublishDialog})));

export function Modal({ title, children, close }: { title:string; children:ReactNode; close:()=>void }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    if (el.showModal) el.showModal();
    else el.open = true;
    el.querySelector('input')?.focus();
    return () => el.close?.();
  }, []);
  return <dialog ref={ref} className="workspace-dialog" aria-label={title} onCancel={event=>{event.preventDefault();close();}}
    onClick={event => { if (event.target === event.currentTarget) close(); }}>
    <div>
      <header><strong>{title}</strong><button type="button" aria-label="关闭" onClick={close}><X size={18}/></button></header>
      {children}
    </div>
  </dialog>;
}

function Palette({ close, preferences }: { close:()=>void; preferences:ClusterPreferences }) {
  const clusters = useResource(fetchClusters,true,0);
  const subs = useResource(fetchSubscriptions,true,0);
  const releases = useResource(fetchHelmReleases,true,0);
  const charts = useResource(fetchHelmCharts,true,0);
  const [query,setQuery] = useState('');
  const [focus,setFocus] = useState(0);
  const results = useRef<HTMLDivElement>(null);
  const sources = [clusters,subs,releases,charts];
  const match = (terms:(string|undefined)[]) => terms.join(' ').toLowerCase().includes(query.toLowerCase().trim());
  const items = [
    ...(clusters.data ?? []).filter(c=>match([c.name,c.namespace,c.clusterId,preferences.profile(c.uid).alias])).slice(0,8)
      .map(c=>({icon:Network,kind:'子集群',name:[preferences.profile(c.uid).alias,c.name].filter(Boolean).join(' · '),namespace:c.namespace,href:clusterURL(c)})),
    ...(subs.data ?? []).filter(s=>match([s.name,s.namespace])).slice(0,8)
      .map(s=>({icon:Box,kind:'订阅',name:s.name,namespace:s.namespace,href:pathForPage('propagation-status')+'?'+new URLSearchParams({namespace:s.namespace||'default',name:s.name})})),
    ...(releases.data ?? []).filter(r=>match([r.name,r.namespace,r.chart,r.clusterName,r.releaseName])).slice(0,8)
      .map(r=>({icon:Layers,kind:'Helm 发布',name:r.name,namespace:r.namespace,href:pathForPage('releases')+'?'+new URLSearchParams({namespace:r.namespace||'default',name:r.name})})),
    ...(charts.data ?? []).filter(c=>match([c.name,c.namespace,c.chart])).slice(0,8)
      .map(c=>({icon:FileCode2,kind:'HelmChart',name:c.name,namespace:c.namespace,href:pathForPage('subscriptions')+'?'+new URLSearchParams({view:'helmcharts',name:c.name,namespace:c.namespace})})),
  ];
  return <Modal title="快速查找" close={close}>
    <input type="search" aria-label="全局搜索" value={query} placeholder="搜索子集群、订阅、Helm 发布或 Chart"
      onChange={e=>{setQuery(e.target.value); setFocus(0);}}
      onKeyDown={e=>{
        if (!items.length) return;
        if (e.key==='Enter') results.current?.querySelectorAll('a')[focus]?.click();
        if (e.key==='ArrowDown' || e.key==='ArrowUp') {
          e.preventDefault();
          const next = (focus + (e.key==='ArrowUp' ? -1 : 1) + items.length) % items.length;
          setFocus(next);
          results.current?.querySelectorAll('a')[next]?.scrollIntoView?.({block:'nearest'});
        }
      }}/>
    <div ref={results} className="workspace-results">
      {items.map(({icon:Icon,...item},i)=><WorkspaceLink key={item.href} href={item.href} onClick={close} data-active={i===focus}>
        <Icon size={16}/><strong>{item.name}</strong><span>{item.namespace}</span><small>{item.kind}</small></WorkspaceLink>)}
    </div>
    {sources.some(s=>s.error) && <p role="alert">部分资源未能读取，搜索范围受限。</p>}
    {sources.some(s=>s.loading) ? <p>正在查询…</p> : !items.length ? <p>没有匹配的资源。</p> : <p>每类最多显示 8 项　↑ ↓ 选择　↵ 打开</p>}
  </Modal>;
}

export function QuickSearch({preferences}:{preferences:ClusterPreferences}) {
  const [open,setOpen] = useState(false);
  useEffect(()=>{
    const handle = (e:KeyboardEvent)=>{
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase()==='k' && !document.querySelector('dialog[open]') &&
          !(e.target instanceof Element && e.target.closest('input,textarea,[contenteditable],.xterm'))) {
        e.preventDefault(); setOpen(true);
      }
    };
    window.addEventListener('keydown',handle);
    return ()=>window.removeEventListener('keydown',handle);
  },[]);
  return <>
    <button className="quick-search" type="button" aria-label="快速查找" onClick={()=>setOpen(true)}>
      <Search size={16}/><span>搜索资源</span><kbd>{/Mac/.test(navigator.platform)?'⌘':'Ctrl'} K</kbd>
    </button>
    {open && <Palette preferences={preferences} close={()=>setOpen(false)}/>}
  </>;
}

type Stage = 'choose' | 'native' | 'charts' | HelmChart;
export function NewRelease({native,helm,refresh}:{native?:boolean;helm?:boolean;refresh:()=>void}) {
  const [stage,setStage] = useState<Stage>();
  const [query,setQuery] = useState('');
  const charts = useResource(fetchHelmCharts,stage==='charts' && !!helm,0);
  const close = ()=>{setStage(undefined);setQuery('');};
  if (!native && !helm) return null;
  const matches = charts.data?.filter(c=>(c.namespace+'/'+c.name).toLowerCase().includes(query.trim().toLowerCase()));
  return <>
    <button className="new-release" type="button" onClick={()=>setStage('choose')}><Plus size={16}/>新建发布</button>
    {stage==='choose' && <Modal title="新建发布" close={close}>
      {helm && <button type="button" onClick={()=>setStage('charts')}><Box/>Helm Chart 发布<ArrowUpRight/></button>}
      {native && <button type="button" onClick={()=>setStage('native')}><FileCode2/>原生 YAML 发布<ArrowUpRight/></button>}
    </Modal>}
    {stage==='charts' && helm && <Modal title="选择 Helm Chart" close={close}>
      <input type="search" aria-label="搜索 Chart" placeholder="搜索命名空间或名称" value={query} onChange={e=>setQuery(e.target.value)}/>
      {charts.loading && <p>正在读取 Chart…</p>}
      {charts.error && <p role="alert">读取失败 · {charts.error}</p>}
      {!charts.loading && !matches?.length && !charts.error && <p>没有匹配的 Chart。</p>}
      <div className="workspace-results">{matches?.map(c=><button type="button" key={c.namespace+'/'+c.name} onClick={()=>setStage(c)}>
        <Box size={16}/>{c.namespace}/{c.name}<small>{c.version}</small></button>)}</div>
    </Modal>}
    {typeof stage==='object' && helm && <DeploymentDialog chart={stage} onClose={()=>{close();refresh();}}/>}
    {stage==='native' && native && <Suspense fallback={<span role="status">加载编辑器…</span>}><WorkloadPublishDialog origin={{type:'new'}} onClose={close} onPublished={refresh}/></Suspense>}
  </>;
}

export function AutoRefresh({onRefresh}: {onRefresh:()=>void}) {
  const [delay,setDelay] = useState(0);
  const refresh = useRef(onRefresh);
  refresh.current = onRefresh;
  useEffect(()=>{
    if (!delay) return;
    const timer = window.setInterval(()=>{
      if (!document.hidden && !document.querySelector('dialog[open]')) refresh.current();
    },delay*1000);
    return ()=>window.clearInterval(timer);
  },[delay]);
  return <label className="auto-refresh" title="自动刷新">
    <select aria-label="自动刷新" value={delay} onChange={e=>setDelay(Number(e.target.value))}>
      <option value="0">手动</option><option value="30">30 秒</option><option value="60">1 分钟</option><option value="300">5 分钟</option>
    </select><ChevronDown size={12}/>
  </label>;
}
