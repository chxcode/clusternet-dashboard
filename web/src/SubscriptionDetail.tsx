import { WorkspaceLink } from './WorkspaceLink';
import { clusterParams } from './clusterFiltering';
import { Fragment, useState } from 'react';
import type { Feed, SubscriptionDetail, SubscriptionTargetCluster } from './api';
import { feedKey, filterTargets, statusLabels, targetConnectivity, targetReport, type PropagationFilter } from './propagationFiltering';
import { pathForPage } from './routing';
import './propagation.css';

type SubscriptionDetailViewProps = {
  detail: SubscriptionDetail;
  grouped?: boolean;
  filter?: PropagationFilter;
};

const pageSize = 20;
const connectivityLabels = { online: '在线', offline: '未就绪', unknown: '未知' };
const replicaLabels: Record<string, string> = {
  replicas: '副本数', currentReplicas: '当前副本', readyReplicas: '就绪副本', availableReplicas: '可用副本',
  unavailableReplicas: '不可用副本', updatedReplicas: '已更新副本', active: '活跃任务',
  succeeded: '成功任务', failed: '失败任务', observedGeneration: '已观测代数',
};

export function FeedReports({ report, feeds, name }: { report: ReturnType<typeof targetReport>; feeds: Feed[]; name: string }) {
  const reports = [...report.current.values()].filter(item => !report.unassigned.has(feedKey(item)));
  const uncertain = [...report.unassigned.values()];
  const missing = feeds.filter(feed => report.byResource.get(feedKey(feed)) === 'missing');
  if (report.legacy) return <p>父集群未提供分项回报。</p>;
  if (!reports.length && !missing.length && !uncertain.length) return <p>此目标没有 Feed 回报。</p>;
  return <ul className="pd-report-list" aria-label={name + ' 的 Feed 回报'}>
    {reports.map(item => {
      const replicas = item.replicaStatus || {};
      const counters = Object.entries(replicaLabels).filter(([field]) => replicas[field] !== undefined);
      const key = feedKey(item);
      return <li key={key}>
        <strong>{item.kind || '未知类型'} / {item.name || '未标识资源'}</strong>
        <small>{[item.namespace, item.apiVersion].filter(Boolean).join(' · ')}</small>
        <p>已回报 · {statusLabels[report.byResource.get(key)!]}</p>
        {report.zeroReady.has(key) && <p className="pd-unavailable">就绪副本为 0</p>}
        {counters.length > 0 && <dl className="pd-replicas">{counters.map(([field, label]) => <div key={field}>
          <dt>{label}</dt><dd>{replicas[field]}</dd></div>)}</dl>}
      </li>;
    })}
    {uncertain.map(feed => <li key={feedKey(feed)}>
      <strong>{feed.kind || '未知类型'} / {feed.name || '未标识资源'}</strong>
      <small>{[feed.namespace, feed.apiVersion].filter(Boolean).join(' · ')}</small>
      <p>回报归属待确认 · {report.current.has(feedKey(feed)) ? '存在重复或冲突的回报' : '集群标识不足以匹配此目标'}</p>
    </li>)}
    {missing.map(feed => <li key={feedKey(feed)}>
      <strong>{feed.kind || '未知类型'} / {feed.name || '未标识资源'}</strong>
      <small>{[feed.namespace, feed.apiVersion].filter(Boolean).join(' · ')}</small>
      <p>未回报</p>
    </li>)}
  </ul>;
}

function Targets({ targets, total, feeds, bindingsKnown }: { targets: SubscriptionTargetCluster[]; total: number; feeds: Feed[]; bindingsKnown: boolean }) {
  const [requestedPage, setPage] = useState(1);
  const [expanded, setExpanded] = useState('');
  const [matrix, setMatrix] = useState(false);
  const displayMatrix = matrix && feeds.length > 0;
  const pageCount = Math.max(1, Math.ceil(targets.length / pageSize));
  const page = Math.min(requestedPage, pageCount);
  const start = (page - 1) * pageSize;
  return (
    <section className={'pd-panel' + (displayMatrix ? ' pd-comparison' : '')} aria-label="目标集群">
      <header className="pd-heading">
        <h2>目标集群</h2>
        {bindingsKnown && <span>匹配 {targets.length} / 共 {total} 个</span>}
        {bindingsKnown && feeds.length > 0 && <button className="pd-view" type="button" aria-pressed={displayMatrix}
          onClick={() => setMatrix(!displayMatrix)}>资源矩阵</button>}
      </header>
      {bindingsKnown && <small>同步状态来自控制器回报。应用健康需结合就绪副本及实际运行情况判断。</small>}
      {!bindingsKnown ? <p className="pd-empty">控制器尚未提供可读取的绑定名单。</p> : targets.length ? (
        <>
          <div className="pd-table-scroll">
          <table className="pd-table">
            <thead><tr><th scope="col">集群 / 命名空间</th><th scope="col">连接</th>
              {displayMatrix ? feeds.map((feed, i) => <th key={i} scope="col">
                {feed.name || '未命名'}<small>{[feed.namespace,feed.kind,feed.apiVersion].filter(Boolean).join(' · ')}</small>
              </th>) : <th scope="col">资源回报</th>}
            </tr></thead>
            <tbody>{targets.slice(start, start + pageSize).map((target, index) => {
              const connection = targetConnectivity(target);
              const key = `${target.namespace}/${target.name}`;
              const open = expanded === key;
              const report = targetReport(target, feeds);
              const toggle = () => setExpanded(open ? '' : key);
              const detailId = 'pd-report-' + index;
              return <Fragment key={key}>
                <tr>
                  <th scope="row"><WorkspaceLink href={pathForPage('managed-clusters') + '?' + clusterParams(target.name, target.namespace, target.clusterId)}>{target.name}</WorkspaceLink>
                    <small>{target.namespace || '未提供命名空间'}</small></th>
                  <td><span className={'pd-connection pd-' + connection}>{connectivityLabels[connection]}</span></td>
                  {displayMatrix ? feeds.map((feed, i) => {
                    const state = report.byResource.get(feedKey(feed))!;
                    const zero = report.zeroReady.has(feedKey(feed));
                    const text = statusLabels[state] + (zero ? ' · 就绪 0' : '');
                    return <td key={i}><button type="button" className={'pd-cell pd-cell-' + (zero ? 'bad' : state)}
                      aria-controls={open ? detailId : undefined} aria-expanded={open} onClick={toggle}
                      aria-label={[target.name,feed.namespace,feed.kind,feed.name,text].filter(Boolean).join(' · ')}>
                      {text}
                    </button></td>;
                  }) : <td><button type="button" className={'pd-expand' + (report.unavailable || report.notReady ? ' pd-unavailable' : report.attention ? ' pd-attention' : '')}
                    aria-expanded={open} aria-controls={open ? detailId : undefined}
                    aria-label={target.name + ' 的 Feed 回报 · ' + report.label}
                    onClick={toggle}>{report.label}</button></td>}
                </tr>
                {open && <tr className="pd-report-row" id={detailId}><td colSpan={displayMatrix ? feeds.length + 2 : 3}>
                  <FeedReports report={report} name={target.name} feeds={feeds} />
                </td></tr>}
              </Fragment>;
            })}</tbody>
          </table>
          </div>
          {pageCount > 1 && (
            <nav className="pd-paging" aria-label="目标集群分页">
              <button type="button" disabled={page === 1} onClick={() => setPage(page - 1)}>上一页</button>
              <span aria-live="polite">{page} / {pageCount}</span>
              <button type="button" disabled={page === pageCount} onClick={() => setPage(page + 1)}>下一页</button>
            </nav>
          )}
        </>
      ) : <p className="pd-empty">{total ? '没有与当前筛选条件匹配的目标集群。' : '此订阅尚无绑定的目标集群。'}</p>}
    </section>
  );
}

export function SubscriptionDetailView({ detail, grouped, filter = 'all' }: SubscriptionDetailViewProps) {
  const { summary, feeds, targetClusters } = detail;
  return (
    <div className="pd-details">
      <Targets key={JSON.stringify([summary.namespace, summary.name, filter])}
        targets={filterTargets(targetClusters, filter, feeds)} total={targetClusters.length} feeds={feeds} bindingsKnown={Array.isArray(summary.bindingClusters)} />
      <aside className="pd-side">
        <section className="pd-panel" aria-label="订阅详情">
          <header className="pd-heading"><h2>{grouped?'订阅详情 · 全局':'订阅详情'}</h2></header>
          <strong className="pd-name">{summary.name}</strong><small>{summary.namespace || 'default'}</small>
          <dl className="pd-facts">
            <div><dt>期望发布</dt><dd>{summary.desiredReleases}</dd></div>
            <div><dt>已确认完成</dt><dd>{summary.completionKnown ? summary.completedReleases : '未知'}</dd></div>
            {summary.subscriberCount !== undefined && <div><dt>订阅者</dt><dd>{summary.subscriberCount}</dd></div>}
            {summary.schedulerName && <div><dt>调度器</dt><dd>{summary.schedulerName}</dd></div>}
          </dl>
        </section>
        <section className="pd-panel" aria-label="订阅资源">
          <header className="pd-heading"><h2>订阅资源</h2><span>{feeds.length} 个 Feed</span></header>
          {feeds.length ? <ul className="pd-feeds">{feeds.map(feed => (
            <li key={JSON.stringify([feed.apiVersion, feed.kind, feed.namespace, feed.name])}>
              <strong>{feed.kind || '未知类型'} / {feed.name || '未命名'}</strong>
              <small>{feed.namespace || '集群级'}{feed.apiVersion && ` · ${feed.apiVersion}`}</small>
            </li>
          ))}</ul> : <p className="pd-empty">此订阅没有 Feed。</p>}
        </section>
      </aside>
    </div>
  );
}
