import { WorkspaceLink } from './WorkspaceLink';
import { useCallback, useEffect, useState } from 'react';
import { fetchClusterApplications, fetchRegistrations, type Cluster } from './api';
import { qualified } from './applicationRelationsModel';
import { ReportedTime } from './ClusterEvidence';
import { EvidenceLine } from './CoverageBreakdown';
import { inspectApplication, reportIdentity } from './coverageEvidence';
import { loadRules, selector, type Rule } from './coverageRules';
import { coverageKey } from './preferenceStore';
import { formatQuantity } from './quantities';
import { approvalFor } from './registrationEvidence';
import { pathForPage } from './routing';
import { useResource } from './useResource';

type Props = {
  cluster: Cluster;
  allClusters?: Cluster[];
  preferenceScope?: string;
  revision?: number;
  sourceError?: string;
  onRefresh?: () => void;
};

type AcceptanceProps = Props & {current:boolean};

function RequiredApps({cluster, allClusters, revision=0, rule, sourceError, current}:AcceptanceProps & {rule:Rule}) {
  const load = useCallback((signal:AbortSignal)=>fetchClusterApplications(cluster.namespace!,cluster.name,cluster.uid,signal),
    [cluster.namespace,cluster.name,cluster.uid]);
  const apps = useResource(load,!!cluster.namespace,revision);
  // Apply the selected requirements even when the new site is outside the
  // rule's usual scope. A missing business label is itself an acceptance gap.
  const required = rule.scope === 'labels' ? selector(rule.labels) : [];
  const missing = required.filter(([key,value])=>cluster.labels?.[key]!==value);
  const error = sourceError || apps.error || (!cluster.namespace ? '站点命名空间未知' : '');
  const unique = reportIdentity(allClusters ?? [])(cluster);
  const rows = rule.subscriptions.map(key=>{
    const matches = apps.data?.filter(app=>qualified(app)===key);
    const app = !error && !apps.loading && matches?.length===1 ? matches[0] : undefined;
    return {key,app,check:inspectApplication(app,unique)};
  });
  const failed = missing.length>0 || rows.some(r=>r.check.issues.some(i=>i!=='unknown'));
  const pending = rows.some(r=>r.check.issues.includes('unknown') || r.check.readiness!=='已就绪');
  const state = error || !current || !unique ? '待核实' : failed ? '待验收' : apps.loading ? '检查中' : pending ? '待核实' : '通过';
  return <>
    <h4>业务验收 · {state}</h4>
    {!unique && !error && <p className="audit-gap">站点标识缺失、重复或已变化，无法确定回报归属。</p>}
    {!current && !error && <p className="audit-gap">站点连接异常或心跳时效无法确认，以下历史回报仅供核对。</p>}
    {!!required.length && !sourceError && <p className={missing.length?'audit-gap':''}>{missing.length
      ? '缺少或不符 · '+missing.map(pair=>pair.join('=')).join('，') : '标签已满足 · '+rule.labels}</p>}
    {error ? <p role="alert">验收证据未知 · {error}</p> : apps.loading ? <p role="status">正在检查应用…</p> :
      rows.map(({key,app,check})=><div className="audit-required" key={key}>
        {app ? <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status')+'?'+new URLSearchParams({namespace:app.namespace!,name:app.name})}>{key}</WorkspaceLink>
          : <span>{key} · 订阅缺失或身份冲突</span>}
        <EvidenceLine value={check}/>
      </div>)}
  </>;
}

function Acceptance({storageKey,...props}:AcceptanceProps & {storageKey:string}) {
  const [snapshot,setSnapshot] = useState(()=>loadRules(storageKey));
  const [name,setName] = useState('');
  useEffect(()=>{
    function reload(event:StorageEvent) {
      if (!event.key || event.key===storageKey) setSnapshot(loadRules(storageKey));
    }
    window.addEventListener('storage',reload);
    return ()=>window.removeEventListener('storage',reload);
  },[storageKey]);
  const {rules,temporary} = snapshot;
  const matches = rules.filter(rule=>rule.name===name);
  const selected = matches.length===1 ? matches[0] : undefined;
  return <section className="audit-accept">
    {rules.length>0 && <label>验收规则
      <select value={name} onChange={event=>setName(event.target.value)}>
        <option value="">选择一条覆盖规则</option>
        {rules.map((rule,index)=><option key={index} value={rule.name}>{rule.name}</option>)}
      </select>
    </label>}
    {selected ? <RequiredApps {...props} rule={selected}/> :
      <h4>{temporary || name ? '业务验收 · 待核实' : '业务验收 · 未配置'}</h4>}
    {(temporary || (name && !selected)) && <p role="alert">规则不可读、已删除或同名，请核对。</p>}
    <p>选择规则后直接检查本站点的业务标签和必需应用，即使它还未进入规则范围。仅核对父端记录。</p>
    <WorkspaceLink className="inventory-link" href={pathForPage('subscriptions')+'?view=coverage'}>管理应用覆盖规则</WorkspaceLink>
  </section>;
}

export function ClusterOnboarding(props:Props) {
  const {cluster,allClusters,preferenceScope='',revision=0,onRefresh,sourceError} = props;
  const [open,setOpen] = useState(false);
  const [retry,setRetry] = useState(0);
  const version = revision+retry;
  const registrations = useResource(fetchRegistrations,open && !!cluster.clusterId,version,preferenceScope);
  const approved = !sourceError && !registrations.error && !registrations.loading && registrations.data
    ? approvalFor(cluster,allClusters,registrations.data) : undefined;
  const capacity = cluster.evidence?.capacity;
  const now = Date.now();
  const age = now - Date.parse(cluster.lastObservedTime ?? '');
  const seconds = cluster.evidence?.heartbeatFrequencySeconds;
  const threshold = seconds && seconds>0 ? seconds*3 : undefined;
  const observed = Number.isFinite(age) && age>=0;
  const stale = observed && !!threshold && age>threshold*1000;
  const checks = [
    { label:'注册 ID', value:cluster.clusterId ? '已提供' : undefined },
    { label:'Agent 版本', value:cluster.agentVersion },
    { label:'最近上报', value:observed ? <ReportedTime value={cluster.lastObservedTime} now={now}/> : undefined,
      failed:stale, unknown: !threshold },
    { label:'集群连接', value:cluster.online ? '在线' : cluster.status === 'Unknown' ? undefined : '未就绪', failed:!cluster.online && cluster.status !== 'Unknown' },
    { label:'CPU 容量', value:formatQuantity('cpu', capacity?.cpu) },
    { label:'内存容量', value:formatQuantity('memory', capacity?.memory) },
  ];
  const complete = checks.filter(c => c.value && c.value !== '未上报' && !c.failed && !c.unknown).length;
  const reason = !cluster.clusterId ? '注册 ID 缺失 · 待核实' : registrations.error ? '审批未知 · '+registrations.error
    : registrations.loading ? '核对审批中…' : approved?.label || '审批待核实';
  const passed = complete===checks.length && !!approved?.request;
  const key = coverageKey(preferenceScope);
  return <details className="cw-local audit-onboarding" onToggle={e=>setOpen(e.currentTarget.open)}>
    <summary><span>接入检查</span><small>基础记录 {complete} / {checks.length}</small></summary>
    <header><h4>基础接入 · {passed ? '通过' : '待核实'}</h4>
      <button type="button" onClick={()=>onRefresh ? onRefresh() : setRetry(v=>v+1)}>重新检查</button>
    </header>
    {sourceError && <p role="alert">站点信息未更新 · {sourceError}</p>}
    <p>{reason} {approved?.request && <WorkspaceLink className="inventory-link"
      href={pathForPage('managed-clusters')+'?'+new URLSearchParams({view:'registrations',registration:approved.request.uid || approved.request.name})}>{approved.request.name}</WorkspaceLink>}</p>
    <ul aria-label="接入检查结果">
      {checks.map(check => <li key={check.label}><span>{check.label}</span>
        <strong className={check.failed ? 'cw-check-fail' : !check.value || check.value === '未上报' ? 'cw-muted' : ''}>
          {check.value || '未上报'}
        </strong>
      </li>)}
    </ul>
    <p className={stale?'audit-gap':''}>{stale && '心跳过期 · '}{threshold
      ? '面板在超过 3 个心跳周期（'+threshold+' 秒）时提示过期。' : '心跳周期未知，无法核对时效。'}
      容量按父端最近记录显示。{observed && <ReportedTime value={cluster.lastObservedTime}/>}</p>
    {open && <Acceptance {...props} key={JSON.stringify([key,cluster.uid,cluster.clusterId])} storageKey={key} revision={version}
      current={cluster.online && observed && !!threshold && !stale}/>}
  </details>;
}
