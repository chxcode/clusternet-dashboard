import { WorkspaceLink } from './WorkspaceLink';
import { ChevronDown } from 'lucide-react';
import type { Cluster } from './api';
import { pathForPage } from './routing';

const fields = [
  {name:'kubernetes', title:'Kubernetes', get:(c:Cluster)=>c.kubernetesVersion},
  {name:'agent', title:'Clusternet Agent', get:(c:Cluster)=>c.agentVersion},
  {name:'sync', title:'同步模式', get:(c:Cluster)=>c.evidence?.syncMode},
];

export function environmentFilter(params: URLSearchParams) {
  const field = fields.find(f=>f.name===params.get('environment'));
  const value = params.get('version');
  if (!field || value===null) return;
  return { text: field.title+' · '+(value || '未上报'), matches:(c:Cluster)=>(field.get(c) || '')===value };
}

export function Environment({ clusters }: { clusters:Cluster[] }) {
  if (!clusters.length) return null;
  return <details className="ov-panel ov-environment">
    <summary>环境分布<ChevronDown size={16}/></summary>
    <div>{fields.map(field=>{
      const counts = new Map<string,number>();
      for (const cluster of clusters) {
        const value = field.get(cluster) || '';
        counts.set(value,(counts.get(value)??0)+1);
      }
      return <section key={field.name}>
        <h3>{field.title}</h3>
        {[...counts].sort((a,b)=>b[1]-a[1]).map(([value,count])=>
          <WorkspaceLink key={value} href={pathForPage('managed-clusters')+'?'+new URLSearchParams({environment:field.name,version:value})}>
            <span>{value || '未上报'}</span> <strong>{count}</strong>
            <progress value={count} max={clusters.length} aria-label={field.title+' '+(value || '未上报')}/>
          </WorkspaceLink>)}
      </section>;
    })}</div>
  </details>;
}
