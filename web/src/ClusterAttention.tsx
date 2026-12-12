import { WorkspaceLink } from './WorkspaceLink';
import { ArrowRight, ChevronRight, MonitorOff, CheckCircle2 } from 'lucide-react';
import type { Cluster } from './api';
import { pathForPage } from './routing';
import { clusterURL } from './clusterFiltering';
import type { DataResult } from './useResource';

export function ClusterAttention({ clusters }: {clusters: DataResult<Cluster[]>}) {
  const attention = clusters.data?.filter(cluster => !cluster.online);
  return <section className="ov-panel" aria-label="待排查集群">
    <header className="ov-panel-head">
      <h2>待排查集群 <span className="ov-count">{attention?.length ?? '—'}</span></h2>
      <WorkspaceLink className="ov-link" href={pathForPage('managed-clusters')+'?status=attention'}>查看全部 <ArrowRight size={14}/></WorkspaceLink>
    </header>
    {clusters.error && <p className="ov-notice ov-notice--error">{attention ? '刷新失败 · 显示上次数据' : '读取失败'}</p>}
    {attention && (attention.length ? <ul className="ov-issues">{attention.slice(0,3).map(cluster => {
      const observed = cluster.lastObservedTime && new Date(cluster.lastObservedTime);
      const unknown = cluster.status?.toLowerCase()==='unknown';
      return <li key={cluster.namespace+'/'+cluster.name}><WorkspaceLink href={clusterURL(cluster)}>
        <span className="ov-site-icon"><MonitorOff size={16}/></span>
        <span className="ov-object">
          <strong title={cluster.namespace}>{cluster.name}</strong>
          <small>{observed && !isNaN(observed.getTime()) ? '最近上报 ' + observed.toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}) : '最近上报时间未知'}</small>
        </span>
        <span className={unknown?'ov-state unknown':'ov-state'}>{unknown?'状态未知':'未就绪'}</span><ChevronRight size={14}/>
      </WorkspaceLink></li>;
    })}</ul> : <p className="ov-empty"><CheckCircle2 size={16}/>{clusters.data?.length ? '所有子集群在线' : '尚无已注册集群'}</p>)}
  </section>;
}
