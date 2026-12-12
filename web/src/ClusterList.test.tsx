import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ClusterList } from './ClusterList';

describe('ClusterList', () => {
  it('puts abnormal clusters first and retains the precise heartbeat and labels', () => {
    render(<ClusterList clusters={[
      { name: 'online-child', status: 'Online', online: true },
      { name: 'offline-child', status: 'Offline', online: false, lastObservedTime: '2026-06-08T10:00:00Z',
        labels: { app: 'sample-app', customer: 'demo-app', 'example.com/zone': 'west' } },
    ]} loading={false} />);
    const rows = within(screen.getByRole('table')).getAllByRole('row');
    expect(rows[1]).toHaveTextContent('offline-child');
    expect(rows[1]).toHaveTextContent('未就绪');
    expect(rows[2]).toHaveTextContent('在线');
    expect(within(rows[1]).getByTitle('2026-06-08T10:00:00Z')).toHaveAttribute('datetime', '2026-06-08T10:00:00Z');

    const summary = within(rows[1]).getByText('另 1 个标签');
    expect(summary.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(summary);
    expect(summary.closest('details')).toHaveAttribute('open');
    expect(within(rows[1]).getByText('example.com/zone=west')).toBeInTheDocument();
    expect(within(rows[1]).getByText('customer=demo-app')).toBeInTheDocument();
    expect(within(rows[1]).getByText('app=sample-app')).toBeInTheDocument();
  });

  it('distinguishes empty inventory from zero matches and keeps stale data visible', () => {
    const clear = vi.fn();
    const { rerender } = render(<ClusterList clusters={[]} loading={false} totalCount={0} />);
    expect(screen.getByText('当前没有发现子集群')).toBeInTheDocument();
    rerender(<ClusterList clusters={[]} loading={false} totalCount={42} onClear={clear} />);
    expect(screen.getByText('匹配 0 / 共 42 个')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    expect(clear).toHaveBeenCalledOnce();
    rerender(<ClusterList clusters={[{ name: 'last-good', status: 'Online', online: true }]} totalCount={1} loading={false} error="HTTP 503" />);
    expect(screen.getByRole('alert')).toHaveTextContent('上次读取');
    expect(screen.getByText('last-good')).toBeInTheDocument();
  });

  it('paginates locally and clamps to a valid page when inventory shrinks', () => {
    const clusters = Array.from({ length: 22 }, (_, i) => ({ name: `child-${String(i).padStart(2, '0')}`, online: true, status: 'Online' }));
    const { rerender } = render(<ClusterList clusters={clusters} loading={false} />);
    expect(screen.getAllByRole('rowheader')).toHaveLength(20);
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    expect(screen.getAllByRole('rowheader')).toHaveLength(2);
    expect(screen.getByText('child-21')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '下一页' })).toBeDisabled();
    rerender(<ClusterList clusters={clusters.slice(0, 1)} loading={false} />);
    expect(screen.getByText('child-00')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '下一页' })).not.toBeInTheDocument();
  });

  it('restores exact target, page and diagnostic disclosure, and shows the independent kubectl mode', () => {
    const onQuery = vi.fn();
    const clusters = ['west','east'].flatMap(namespace => ['edge-1','edge-10'].map(name => ({
      name, namespace, online: true, status: 'Online', clusterId: namespace + '-' + name,
    })));
    const props = { clusters, loading: false, onQuery, childKubectl: 'readwrite' as const };
    const { rerender } = render(<ClusterList {...props} params={new URLSearchParams('clusterName=edge-1&clusterNamespace=east&inspect=east%2Fedge-1')} />);
    expect(screen.getByRole('rowheader', { name: /edge-1.*east/ })).toBeVisible();
    expect(screen.queryByText('west')).toBeNull();
    expect(screen.queryByText('edge-10')).toBeNull();
    expect(screen.getByRole('link', { name: '查看相关发布' })).toHaveAttribute('href', expect.stringContaining('/releases?clusterName=edge-1&clusterNamespace=east'));
    expect(screen.getByRole('link', { name: '在 edge-1 上运行 kubectl 命令' })).toHaveTextContent('可写');
    fireEvent.click(screen.getByRole('button', { name:'收起 edge-1 的集群诊断' }));
    expect(onQuery).toHaveBeenCalledWith({ inspect:'' });
    fireEvent.click(screen.getByRole('button', { name: '移除目标集群筛选' }));
    expect(onQuery).toHaveBeenCalledWith(expect.objectContaining({ clusterName:'',clusterNamespace:'',page:'',inspect:'' }));
    rerender(<ClusterList {...props} clusters={Array.from({length:21}, (_,i)=>({...clusters[0],name:'node-'+String(i).padStart(2,'0')}))}
      params={new URLSearchParams('page=2&inspect=west%2Fnode-20')} />);
    expect(screen.getByRole('region',{name:'node-20 的集群诊断'})).toBeVisible();
    fireEvent.click(screen.getByRole('button',{name:'上一页'}));
    expect(onQuery).toHaveBeenCalledWith({ page:'', inspect:'' });
  });

  it('retains density and optional columns across visits, independent of cluster identity', () => {
    const props = { loading:false, clusters:[{name:'n',status:'Online',online:true, lastObservedTime:new Date(Date.now()-3*60_000).toISOString()}] };
    const { unmount }=render(<ClusterList {...props} />);
    expect(screen.getByText('3 分钟前')).toBeVisible();
    fireEvent.click(screen.getByRole('button', {name:'紧凑模式'}));
    fireEvent.click(screen.getByRole('button', {name:'列设置'}));
    fireEvent.click(screen.getByRole('checkbox',{name:'版本'}));
    unmount();
    render(<ClusterList {...props} />);
    expect(screen.getByRole('button', {name:'紧凑模式'})).toHaveAttribute('aria-pressed','false');
    expect(screen.queryByRole('columnheader', {name:'版本'})).toBeNull();
    localStorage.clear();
  });
});
