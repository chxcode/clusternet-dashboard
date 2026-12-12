import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { SubscriptionDetail } from './api';
import { SubscriptionDetailView } from './SubscriptionDetail';

const detail: SubscriptionDetail = {
  summary: { name: 'sample', namespace: 'apps', status: 'Progressing', desiredReleases: 2,
    completedReleases: 0, observedReleases: 1, completionKnown: false, bindingClusterCount: 2, bindingClusters: [] },
  feeds: [{ apiVersion: 'apps.clusternet.io/v1alpha1', kind: 'HelmChart', name: 'sample', namespace: 'apps' }],
  targetClusters: [
    { namespace: 'clusters', name: 'child-a', online: true, status: 'Online', observed: true, available: true },
    { namespace: 'clusters', name: 'child-b', online: false, status: 'Offline', observed: false },
  ],
};

describe('SubscriptionDetailView', () => {
  it('renders resource identifiers and keeps connection and controller feedback separate', () => {
    render(<SubscriptionDetailView detail={detail} />);
    expect(screen.getByText('HelmChart / sample')).toBeInTheDocument();
    expect(within(screen.getByRole('row', { name: /child-a/ })).getByText('已回报 · 已同步')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'child-a' })).toHaveAttribute('href', expect.stringMatching(/clusters\?clusterName=child-a&clusterNamespace=clusters$/));
    expect(within(screen.getByRole('row', { name: /child-b/ })).getByText('未回报')).toBeInTheDocument();
  });

  it('distinguishes an empty filter from a subscription with no targets', () => {
    const { rerender } = render(<SubscriptionDetailView detail={detail} filter="online-not-observed" />);
    expect(screen.getByText('没有与当前筛选条件匹配的目标集群。')).toBeInTheDocument();
    expect(screen.getByText('匹配 0 / 共 2 个')).toBeInTheDocument();
    rerender(<SubscriptionDetailView detail={{ ...detail, targetClusters: [] }} />);
    expect(screen.getByText('此订阅尚无绑定的目标集群。')).toBeInTheDocument();
    rerender(<SubscriptionDetailView detail={{ ...detail, targetClusters: [], summary: { ...detail.summary, bindingClusters: null } }} />);
    expect(screen.getByText('控制器尚未提供可读取的绑定名单。')).toBeInTheDocument();
    expect(screen.queryByText('匹配 0 / 共 0 个')).toBeNull();
  });

  it('expands the selected target and distinguishes missing reports, unknown synchronization and explicit zero replicas', () => {
    const named = (name: string) => ({ kind: 'Deployment', name, apiVersion: 'apps/v1', namespace: 'apps' });
    render(<SubscriptionDetailView detail={{ ...detail,
      feeds: [named('one'), named('two'), named('three')],
      targetClusters: [{ ...detail.targetClusters[0], available: undefined, feedReports: [
        { ...named('one'), available: false, replicaStatus: { readyReplicas: 0 } },
        { ...named('two') },
      ] }],
    }} />);
    const toggle = screen.getByRole('button', { name: /child-a 的 Feed 回报/ });
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const reports = within(screen.getByRole('list', { name: 'child-a 的 Feed 回报' }));
    const [one, two, three] = reports.getAllByRole('listitem').map(el => within(el));
    expect(one.getByText('已回报 · 未同步')).toBeInTheDocument();
    expect(one.getByText('就绪副本')).toBeInTheDocument();
    expect(one.getByText('0')).toBeInTheDocument();
    expect(two.getByText('已回报 · 同步状态未知')).toBeInTheDocument();
    expect(three.getByText('未回报')).toBeInTheDocument();
    fireEvent.click(toggle);
    expect(screen.queryByRole('list', { name: 'child-a 的 Feed 回报' })).not.toBeInTheDocument();
  });

  it('paginates a large membership and resets the page on filter changes', () => {
    const many = { ...detail, targetClusters: Array.from({ length: 25 }, (_, n) => ({ ...detail.targetClusters[0], name: 'zone-' + n })) };
    const { rerender } = render(<SubscriptionDetailView detail={many} />);
    expect(screen.queryByText('zone-20')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    expect(screen.getByText('zone-20')).toBeInTheDocument();
    rerender(<SubscriptionDetailView detail={many} filter="observed" />);
    expect(screen.getByText('zone-0')).toBeInTheDocument();
    expect(screen.queryByText('zone-20')).not.toBeInTheDocument();
  });

  it('keeps unassignable reports out of the missing filter and withholds their status', () => {
    const ambiguous = { ...detail, targetClusters: [{ ...detail.targetClusters[1], unattributedFeeds: detail.feeds }] };
    const { rerender } = render(<SubscriptionDetailView detail={ambiguous} />);
    fireEvent.click(screen.getByRole('button', { name: /归属待确认/ }));
    expect(screen.getByText(/集群标识不足以匹配此目标/)).toBeInTheDocument();
    expect(screen.queryByText('未回报')).not.toBeInTheDocument();
    rerender(<SubscriptionDetailView detail={ambiguous} filter="not-observed" />);
    expect(screen.getByText('匹配 0 / 共 1 个')).toBeInTheDocument();
  });

  it('exposes partial failures before expansion and allows comparison by resource', () => {
    const feeds = ['gateway','inference','collector'].map(name => ({name, namespace:'apps',kind:'Deployment',apiVersion:'apps/v1'}));
    const mixed = { ...detail, feeds, targetClusters: [{ ...detail.targetClusters[0], available: undefined,
      feedReports: [{ ...feeds[0], available:false }, feeds[1]] }, detail.targetClusters[1]] };
    render(<SubscriptionDetailView detail={mixed} filter="partial" />);
    const row = screen.getByRole('row', { name:/child-a/ });
    expect(row).toHaveTextContent('已回报 2/3');
    expect(row).toHaveTextContent('1 未同步');
    expect(row).toHaveTextContent('1 未回报');
    expect(screen.queryByText('child-b')).toBeNull();
    fireEvent.click(screen.getByRole('button',{ name:'资源矩阵' }));
    const cells = within(screen.getByRole('row',{ name:/child-a/ })).getAllByRole('cell');
    expect(cells.slice(-3).map(cell=>cell.textContent)).toEqual(['未同步','同步状态未知','未回报']);
    fireEvent.click(within(cells[cells.length - 3]).getByRole('button'));
    expect(screen.getByText('已回报 · 未同步')).toBeVisible();
  });
});

it('uses current feed identity in expanded evidence and signals zero ready even when synchronized', () => {
  const current = {apiVersion:'apps/v1',kind:'Deployment',namespace:'apps',name:'current'};
  const historical = {...current,name:'historical'};
  render(<SubscriptionDetailView detail={{...detail, feeds:[current], targetClusters:[
    {...detail.targetClusters[0],feedReports:[{...historical,available:false}]},
    {...detail.targetClusters[1],observed:true,feedReports:[{...current,available:true,replicaStatus:{replicas:1,readyReplicas:0}}]},
  ]}}/>);
  fireEvent.click(screen.getByRole('button',{name:'child-a 的 Feed 回报 · 未回报'}));
  expect(screen.queryByText(/historical/)).toBeNull();
  expect(within(screen.getByRole('list',{name:'child-a 的 Feed 回报'})).getByText('未回报')).toBeVisible();
  fireEvent.click(screen.getByRole('button',{name:'资源矩阵'}));
  const cell = within(screen.getByRole('row',{name:/child-b/})).getByRole('button');
  expect(cell).toHaveTextContent('已同步');
  expect(cell).toHaveTextContent('就绪 0');
});
