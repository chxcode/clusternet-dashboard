import type { Feed, HelmChart, Manifest, Subscription } from './api';
import { qualified } from './applicationRelationsModel';
import { feedKey } from './propagationFiltering';
import { pathForPage } from './routing';
import { currentBindingCount } from './SubscriptionPolicy';
import type { DataResult } from './useResource';

const chartAPI = 'apps.clusternet.io/v1alpha1';
export const chartFeed = (chart: HelmChart): Feed => ({apiVersion:chartAPI, kind:'HelmChart', name:chart.name, namespace:chart.namespace});
export const manifestFeed = (m:Manifest): Feed => ({
  apiVersion:m.templateAPIVersion, kind:m.templateKind, name:m.templateName, namespace:m.templateNamespace,
});
const identifiable = (f:Feed) => !!f.apiVersion && !!f.kind && !!f.name && (f.kind !== 'HelmChart' || !!f.namespace);

export function referencesByFeed(subscriptions?: Subscription[], error?: string) {
  const references = new Map<string, Set<Subscription>>();
  let incomplete = false;
  for (const sub of subscriptions || []) {
    const feedCountUnknown = !sub.feeds && sub.feedCount !== 0;
    if (!sub.namespace || feedCountUnknown || (sub.feedCount != null && sub.feeds?.length !== sub.feedCount && sub.feedCount > 0)) incomplete = true;
    for (const feed of sub.feeds || []) {
      if (!identifiable(feed) || !sub.namespace) { incomplete = true; continue; }
      const key = feedKey(feed);
      const matches = references.get(key) || new Set<Subscription>();
      matches.add(sub);
      references.set(key, matches);
    }
  }
  return { references, incomplete, error, loaded: !!subscriptions };
}

function subscriptionLink(s: Subscription) {
  const params = new URLSearchParams({ namespace:s.namespace!, name:s.name });
  return <a className="inventory-link" href={pathForPage('propagation-status') + '?' + params}>{qualified(s)}</a>;
}

export function ReferenceList({ source, index, duplicates }: {
  source: Feed; index: ReturnType<typeof referencesByFeed>; duplicates?: boolean;
}) {
  if (index.error || !identifiable(source)) return <small>引用关系未知 · {index.error || '资源标识不完整'}</small>;
  if (!index.loaded) return <small>正在读取引用关系…</small>;
  if (duplicates) return <small>模板重复，引用归属未知</small>;
  const matches = index.references.get(feedKey(source));
  if (!matches) return <small>{index.incomplete ? '引用关系未知 · 部分订阅信息不完整' : '未发现直接引用'}</small>;
  return <details className="catalog-details">
    <summary>引用订阅 · {matches.size}{index.incomplete && '（部分）'}</summary>
    <ul>{[...matches].map(s => {
      const count = currentBindingCount(s);
      return <li key={qualified(s)}>{subscriptionLink(s)}<small>{count == null ? '绑定数未知' : '绑定 ' + count + ' 个集群'}</small></li>;
    })}</ul>
  </details>;
}

export function manifestCounts(data?: Manifest[]) {
  const counts = new Map<string, number>();
  for (const m of data || []) {
    const key = feedKey(manifestFeed(m));
    counts.set(key,(counts.get(key) || 0) + 1);
  }
  return counts;
}

// Compare identities only. A missing Manifest does not prove a live object is absent.
export function ReferenceAudit({ charts, manifests, counts, subscriptions }: {
  charts: DataResult<HelmChart[]>; manifests: DataResult<Manifest[]>; counts: Map<string,number>; subscriptions: Subscription[];
}) {
  const sources = new Set((charts.data || []).map(c => feedKey(chartFeed(c))));
  const issues: {sub:Subscription; source:Feed; message:string}[] = [];
  for (const sub of subscriptions) {
    for (const source of sub.feeds || []) {
      const key = feedKey(source);
      let message = '';
      if (!identifiable(source)) message = '资源标识不完整';
      else if (source.kind === 'HelmChart') {
        if (source.apiVersion !== chartAPI) message = '当前清单无法核对该 API 版本';
        else if (!charts.error && charts.data && !sources.has(key)) message = '未找到对应的 HelmChart';
      } else if (!manifests.error && manifests.data) {
        const count = counts.get(key) ?? 0;
        if (!count) message = '在 Manifest 中未找到对应模板';
        else if (count > 1) message = '同一模板对应多个 Manifest';
      }
      if (message) issues.push({sub,source,message});
    }
  }
  if (!issues.length && !charts.error) return null;
  return <details className="relation-audit">
    <summary>资源引用检查 · {issues.length} 项待确认</summary>
    <p>仅核对当前清单中的资源标识。未找到模板不代表子集群资源已删除。</p>
    {charts.error && <p>HelmChart 引用未知 · {charts.error}</p>}
    {issues.map(({sub,source,message},i) => <div key={i}>
      {sub.namespace ? subscriptionLink(sub) : sub.name} · {source.apiVersion} {source.kind} {qualified(source)} · {message}
    </div>)}
  </details>;
}
