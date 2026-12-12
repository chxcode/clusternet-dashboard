import { Cpu, MemoryStick, Layers3 } from 'lucide-react';
import { summarizeResources } from './quantities';
import type { Cluster } from './api';
import type { DataResult } from './useResource';

export function CapacityPanel({ clusters }: {clusters: DataResult<Cluster[]>}) {
  const totals = clusters.data && summarizeResources(clusters.data);
  return <section className="ov-capacity" aria-label="资源总量">
    <svg className="ov-waves" aria-hidden="true" viewBox="0 0 460 230" preserveAspectRatio="none" fill="none">
      {Array.from({length:32},(_,i) => <path key={i} d={'M -40 '+ (180+i*4) + ' C 157 ' + (20+i*8) + ' 254 ' + (396-i*5) + ' 485 ' + (26+i*6)} stroke="white" strokeOpacity=".15" strokeWidth=".85"/>)}
    </svg>
    <header><Layers3 size={17}/><h2>资源总量</h2></header>
    {clusters.error && <p role="status">{totals ? '刷新失败 · 显示上次数据' : '资源读取失败'}</p>}
    {totals ? <>
      <div className="capacity-pair">
        {(['cpu','memory'] as const).map(key => {
          const { capacity, allocatable } = totals[key];
          const Icon = key === 'cpu' ? Cpu : MemoryStick;
          return <section key={key}>
            <span><Icon size={14}/>{key === 'cpu' ? 'CPU' : '内存'}</span>
            <strong>{capacity.value}</strong>
            <small>{capacity.count}/{totals.total} 个集群已上报</small>
            <div>可分配 <b>{allocatable.value}</b></div>
            {allocatable.count !== capacity.count && <small>可分配量上报 {allocatable.count}/{totals.total}</small>}
          </section>;
        })}
      </div>
      <footer>含离线集群最近上报 · 可分配量为上限，非实时空闲量</footer>
    </> : !clusters.error && <p>读取集群资源中…</p>}
  </section>;
}
