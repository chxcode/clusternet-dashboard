import type { Cluster } from './api';
import { formatQuantity } from './quantities';

export function ClusterOnboarding({ cluster }: { cluster:Cluster }) {
  const capacity = cluster.evidence?.capacity;
  const checks = [
    { label:'注册 ID', value:cluster.clusterId ? '已提供' : undefined },
    { label:'Agent 版本', value:cluster.agentVersion },
    { label:'状态上报记录', value:cluster.lastObservedTime && Number.isFinite(Date.parse(cluster.lastObservedTime)) ? '已收到' : undefined },
    { label:'集群连接', value:cluster.online ? '在线' : cluster.status === 'Unknown' ? undefined : '未就绪', failed:!cluster.online && cluster.status !== 'Unknown' },
    { label:'CPU 容量', value:formatQuantity('cpu', capacity?.cpu) },
    { label:'内存容量', value:formatQuantity('memory', capacity?.memory) },
  ];
  const complete = checks.filter(c => c.value && c.value !== '未上报' && !c.failed).length;
  return <details className="cw-local">
    <summary><span>接入检查</span><small>{complete} / {checks.length} 项满足</small></summary>
    <ul aria-label="接入检查结果">
      {checks.map(check => <li key={check.label}><span>{check.label}</span>
        <strong className={check.failed ? 'cw-check-fail' : !check.value || check.value === '未上报' ? 'cw-muted' : ''}>
          {check.value || '未上报'}
        </strong>
      </li>)}
    </ul>
    <p>依据父集群最近记录，仅检查集群信息与资源上报。应用分发请查看关联订阅。</p>
  </details>;
}
