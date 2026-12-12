import { WorkspaceLink } from './WorkspaceLink';
import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ArrowUpRight, X } from 'lucide-react';
import { fetchHelmReleases, type Subscription } from './api';
import { OverrideMatches, ReleaseLink } from './ApplicationRelations';
import { comparisonRows, qualified } from './applicationRelationsModel';
import { clusterURL } from './clusterFiltering';
import { pathForPage } from './routing';
import { currentBindingCount } from './SubscriptionPolicy';
import { useResource } from './useResource';
import { matchesImpact, type Declaration, type Impact } from './resourceImpact';
import './resourceImpact.css';

function subscriptionLink(s:Subscription) {
  if (!s.namespace || !s.name) return <span>{s.name || '订阅标识不完整'}</span>;
  const params = new URLSearchParams({ namespace:s.namespace, name:s.name });
  return <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status') + '?' + params}>{qualified(s)}</WorkspaceLink>;
}

export function ReferenceFilter({value,onChange}:{value:string; onChange:(choice:string)=>void}) {
  return <div className="reference-filter">
    <select aria-label="筛选引用关系" value={value} onChange={event=>onChange(event.target.value)}>
      <option value="all">全部引用关系</option>
      <option value="unused">未发现引用</option>
      <option value="shared">多个订阅共用</option>
      <option value="overlap">同站点重叠</option>
      <option value="unknown">待核实</option>
    </select>
    {value==='unused' && <small>仅核对可见订阅，删除前仍需核实实际使用情况。</small>}
    {value==='overlap' && <small>重叠表示多个订阅绑定同一目标，尚不能判定冲突。</small>}
  </div>;
}

export function ReferenceList({ impact }: { impact:Impact }) {
  const [open,setOpen] = useState(false);
  const { bindings, sites, problem, incomplete, overlaps } = impact;
  if (problem) return <small>引用关系未知 · 待核实 · {problem}</small>;
  if (!bindings.length) return <small title="只核对当前可见订阅，不能据此判断资源可删除。">{incomplete ? '引用关系未知 · 部分订阅信息不完整' : '未发现直接引用'}</small>;
  const unknown = matchesImpact(impact,'unknown');
  return <details className="catalog-details">
    <summary>引用订阅 · {bindings.length}{incomplete && '（部分）'}</summary>
    {unknown && !sites.length ? <small>站点范围待核实</small>
      : <small>{unknown && '已核实 '}{sites.length} 个站点 · {overlaps} 个重叠</small>}
    {incomplete && <small>待核实 · 部分订阅信息不完整</small>}
    <ul>{bindings.map(({sub,note}) => {
      const count = currentBindingCount(sub);
      return <li key={qualified(sub)}>{subscriptionLink(sub)}<small>{count == null ? '绑定数未知' : '绑定 ' + count + ' 个集群'}</small>
        {note && <small>绑定归属待核实 · {note}</small>}</li>;
    })}</ul>
    {!!sites.length && <button className="label-edit" type="button" onClick={()=>setOpen(true)}>查看站点与配置<ArrowUpRight size={14}/></button>}
    {open && sites.length > 0 && <ImpactDialog impact={impact} onClose={()=>setOpen(false)}/>}
  </details>;
}

function ImpactDialog({impact,onClose}:{impact:Impact;onClose:()=>void}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [id,setId] = useState('');
  const { source, sites, bindings, revision } = impact;
  const site = sites.find(s=>qualified(s.cluster)===id);
  useEffect(()=>{
    const node = dialog.current!;
    if (node.showModal) node.showModal();
    else node.setAttribute('open','');
    return ()=>node.close?.();
  },[]);
  return createPortal(<dialog className="label-editor resource-impact" ref={dialog} aria-labelledby="impact-title" onCancel={onClose}>
    <header>
      <h2 id="impact-title">资源影响范围</h2>
      <button type="button" className="label-icon" aria-label="关闭" onClick={onClose}><X size={18}/></button>
    </header>
    <p className="label-target">{source.kind} · {qualified(source)} · {source.apiVersion}</p>
    <p className="label-impact">按全局订阅的当前绑定去重。重叠表示同一站点有多个引用订阅，需核实是否存在配置冲突。</p>
    {matchesImpact(impact,'unknown') && <p>部分引用或绑定待核实，下方仅列出已确认的站点。</p>}
    <h3>引用订阅 {bindings.length} · 已确认站点 {sites.length}</h3>
    <ul className="impact-sites">{sites.map(s=><li key={qualified(s.cluster)}>
      <WorkspaceLink className="inventory-link" href={clusterURL(s.cluster)}>{qualified(s.cluster)}</WorkspaceLink>
      <div>{s.subscriptions.length > 1 && <strong>重叠</strong>}
        {s.subscriptions.map(sub=><span key={qualified(sub)}>{subscriptionLink(sub)}</span>)}</div>
    </li>)}</ul>
    <div className="relation-controls">
      <select aria-label="核对目标站点" value={site ? id : ''} onChange={event=>setId(event.target.value)}>
        <option value="">选择站点核对{source.kind === 'HelmChart' && '发布与'}覆盖规则</option>
        {sites.map(s=><option key={qualified(s.cluster)}>{qualified(s.cluster)}</option>)}
      </select>
    </div>
    {site && <>
      {source.kind === 'HelmChart' && <SiteReleases site={site} revision={revision} chart={impact.chart}/>}
      <h3>覆盖规则</h3>
      <OverrideMatches target={site.cluster} resource={source} revision={revision}/>
    </>}
  </dialog>,document.body);
}

function SiteReleases({site,revision,chart}:{site:Impact['sites'][number];revision:number;chart?:Impact['chart']}) {
  const releases = useResource(fetchHelmReleases,true,revision);
  if (releases.error) return <p>发布记录待核实 · {releases.error}</p>;
  if (!releases.data) return <p role="status">读取 Helm 发布记录…</p>;
  return <>
    <h3>Helm 发布记录</h3>
    <p>按站点和订阅身份核对。版本来自 HelmRelease 的声明，实际安装版本待核实。</p>
    {site.subscriptions.map(sub=>{
      const rows = comparisonRows({summary:sub,targetClusters:[site.cluster]},releases.data!);
      const chartCount = sub.feeds?.filter(f=>f.kind==='HelmChart').length;
      const ambiguous = chartCount !== 1 || (sub.feedCount != null && sub.feedCount !== sub.feeds?.length);
      return <div className="impact-release" key={qualified(sub)}>{subscriptionLink(sub)}
        {ambiguous ? <span>发布归属待核实 · 订阅下无法唯一确定 Chart</span> :
          rows.map(({release,issue,missing},index)=>{
            if (missing) return <span key={index}>当前未发现发布记录</span>;
            if (!release?.name) return <span key={index} title={issue}>发布归属待核实 · 标识不全或记录冲突</span>;
            if ((chart?.chart && release.chart && release.chart !== chart.chart) ||
                (chart?.targetNamespace && release.targetNamespace !== chart.targetNamespace)) {
              return <span key={index}>发布归属待核实 · 与当前 Chart 声明不同，请核对覆盖规则</span>;
            }
            return <span key={index}><ReleaseLink release={release}/> · {release.chartVersion || '版本未知'}</span>;
          })}
      </div>;
    })}
  </>;
}

export function DeclaredResources({rows}:{rows:Declaration[]}) {
  if (!rows.length) return null;
  const known = rows.filter(r=>r.source.name).length;
  return <details className="inventory-config">
    <summary>声明资源 · {known===rows.length ? known : '清单不完整'}</summary>
    {rows.map(({source,resource,missing,message},i)=>{
      const view = source.kind === 'HelmChart' ? 'helmcharts':'manifests';
      return <div key={i} className="declared-resource">
        <small>{source.kind} {qualified(source)} {source.apiVersion}</small>
        {resource ? <WorkspaceLink className="inventory-link" href={pathForPage('subscriptions')+'?'+new URLSearchParams({view,resource})}>{resource}</WorkspaceLink>
          : <small title={message}>{missing ? '清单中未找到' : '归属待核实'}</small>}
      </div>;
    })}
  </details>;
}

export function ReferenceAudit({subscriptions,declared,chartError,manifestError}:{
  subscriptions:Subscription[];declared:(sub:Subscription)=>Declaration[];chartError?:string;manifestError?:string;
}) {
  const [filter,setFilter] = useState('all');
  const issues = subscriptions.flatMap(sub=>declared(sub).filter(d=>d.message).map(d=>({...d,sub})));
  if (!issues.length && !chartError && !manifestError) return null;
  const rows = issues.filter(i=>filter==='all'||(filter==='missing'?i.missing:!i.missing));
  return <details className="relation-audit">
    <summary>全局资源引用检查 · {issues.length} 项待确认</summary>
    <p>仅核对当前清单中的资源标识。未找到模板不代表子集群资源已删除。</p>
    {chartError && <p>HelmChart 引用未知 · {chartError}</p>}
    {manifestError && <p>Manifest 引用未知 · {manifestError}</p>}
    <select aria-label="筛选引用问题" value={filter} onChange={event=>setFilter(event.target.value)}>
      <option value="all">全部问题</option><option value="missing">引用资源未找到</option><option value="unknown">归属待核实</option>
    </select>
    {!rows.length && <p>当前筛选下无匹配记录。</p>}
    {rows.map(({sub,source,message},i) => <div key={i}>
      {subscriptionLink(sub)} · {source.apiVersion} {source.kind} {qualified(source)} · {message}
    </div>)}
  </details>;
}
