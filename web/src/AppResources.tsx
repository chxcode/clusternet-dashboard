import { WorkspaceLink } from './WorkspaceLink';
import { useState } from 'react';
import { FilePenLine, FilePlus2 } from 'lucide-react';
import { isKind, sourceFromManifest, type Origin } from './nativeWorkload';
import { WorkloadPublishDialog } from './WorkloadPublishDialog';
import type { Cluster, HelmChart, Manifest, Subscription } from './api';
import type { DataResult } from './useResource';
import { qualified } from './applicationRelationsModel';
import { manifestFeed, matchesImpact, referenceIndex, sourceCatalog } from './resourceImpact';
import { DeclaredResources, ReferenceAudit, ReferenceFilter, ReferenceList } from './ResourceReferences';
import { feedKey } from './propagationFiltering';
import { WorkloadDraftEditor } from './WorkloadDraftEditor';
import { pathForPage } from './routing';
import { currentBindingCount, SubscriptionPolicy } from './SubscriptionPolicy';
import { bindingLabel, type FleetProjection } from './fleetGroups';
import './releases.css';

type AppResourcesProps = {
  group?: FleetProjection;
  subscriptions: Subscription[] | undefined;
  manifests: Manifest[] | undefined;
  clusters?: DataResult<Cluster[]>;
  charts?: DataResult<HelmChart[]>;
  subscriptionError?: string;
  manifestError?: string;
  nativePublishing?: boolean;
  headerPublishing?: boolean;
  onlySubscriptions?: boolean;
  onlyManifests?: boolean;
  onPublished?: () => void;
};

export function AppResources({ group, subscriptions, manifests, charts, clusters, subscriptionError, manifestError, nativePublishing, onPublished, headerPublishing, onlySubscriptions, onlyManifests }: AppResourcesProps) {
  const [refFilter,setRefFilter] = useState('all');
  const [focused,setFocused] = useState(()=>new URLSearchParams(window.location.search).get('resource'));
  const catalog = sourceCatalog(charts || {loading:true},{data:manifests,error:manifestError,loading:!manifests});
  const refs = !onlySubscriptions && referenceIndex({data:subscriptions,error:subscriptionError,loading:!subscriptions},clusters);
  const manifestRows = refs ? (manifests || []).filter(item=>!focused || qualified(item)===focused).map(item=>{
    const feed = manifestFeed(item);
    const duplicate = (catalog.manifestIndex.get(feedKey(feed))?.length || 0) > 1;
    const problem = manifestError || (duplicate ? '模板重复，引用归属未知' : !item.name || !item.namespace ? '清单身份不完整' : undefined);
    return {item,impact:refs(feed,problem)};
  }).filter(row=>matchesImpact(row.impact,refFilter)) : [];
  const [origin, setOrigin] = useState<Origin>();
  const [query, setQuery] = useState('');
  const [kind,setKind] = useState('all');
  const [onlyPending,setOnlyPending] = useState(false);
  const [requestedPage,setPage] = useState(1);
  const filtered = ((group ? group.subscriptions : subscriptions) ?? []).filter(sub => {
    const helm = sub.feedKinds?.includes('HelmChart');
    const search = [sub.name,sub.namespace,...(sub.feedKinds??[])].join(' ').toLowerCase();
    return (!onlyPending || !sub.completionKnown || sub.completedReleases < sub.desiredReleases) &&
      (kind==='all' || (kind==='helm' ? helm : sub.feedKinds?.length && !helm)) &&
      search.includes(query.trim().toLowerCase());
  });
  const totalPages = Math.max(1,Math.ceil(filtered.length/10));
  const page = Math.min(requestedPage,totalPages);
  return (
    <div className="inventory-stack">
      {!onlyManifests && <section className="inventory-panel" aria-labelledby="subscription-list-title">
        <header className="inventory-heading">
          <h2 id="subscription-list-title">应用订阅</h2>
          <div className="sub-search">
            <input type="search" aria-label="搜索订阅" placeholder="名称、命名空间、资源类型" value={query} onChange={e=>{setQuery(e.target.value);setPage(1);}}/>
            <select aria-label="订阅类型" value={kind} onChange={e=>{setKind(e.target.value);setPage(1);}}>
              <option value="all">全部类型</option><option value="helm">包含 HelmChart</option><option value="native">非 Helm</option>
            </select>
            <label><input type="checkbox" checked={onlyPending} onChange={e=>{setOnlyPending(e.target.checked);setPage(1);}}/> {group?'全局未完成或未知':'未完成或未知'}</label>
          </div>
          {subscriptions && <span>{filtered.length} 个订阅</span>}
        </header>
        {subscriptionError && <p className="inventory-warning" role="alert">订阅读取失败 · {subscriptionError}</p>}
        {!subscriptions && !subscriptionError && <p className="inventory-empty" role="status">正在加载订阅…</p>}
        {subscriptions?.length === 0 && <p className="inventory-empty">当前没有订阅。</p>}
        {!!subscriptions?.length && !filtered.length && <p className="inventory-empty">没有匹配的订阅。</p>}
        {!!filtered.length && (
          <div className="inventory-table-scroll sub-list-scroll">
            <table className="inventory-table sub-inventory" aria-label="订阅列表">
              <thead><tr><th scope="col">订阅 / 命名空间</th><th scope="col">分发方式与目标选择</th><th scope="col">绑定与发布进度</th></tr></thead>
              <tbody>
                {filtered.slice((page-1)*10,page*10).map((sub) => {
                  const namespace = sub.namespace || 'default';
                  const detail = new URLSearchParams({ namespace, name: sub.name });
                  const bindings = currentBindingCount(sub);
                  const grouped = group?.bindings.get(sub);
                  return (
                    <tr key={namespace + '/' + sub.name}>
                      <td>
                        <WorkspaceLink className="inventory-link" href={pathForPage('propagation-status') + '?' + detail}>{sub.name}</WorkspaceLink>
                        <small>{namespace}</small>
                        <details className="inventory-config">
                          <summary>订阅配置</summary>
                          <dl>
                            <dt>调度器</dt><dd>{sub.schedulerName || '未提供'}</dd>
                            <dt>订阅者</dt><dd>{sub.subscriberCount ?? '未知'}</dd>
                            <dt>Feed 数</dt><dd>{sub.feedCount ?? '未知'}</dd>
                            {sub.feedKinds?.length ? <><dt>Feed 类型</dt><dd>{sub.feedKinds.join('、')}</dd></> : null}
                          </dl>
                        </details>
                        {charts && !subscriptionError && <DeclaredResources rows={catalog.declared(sub)}/>}
                        {nativePublishing && !!sub.feedKinds?.length && sub.feedKinds.every(isKind) &&
                          <button type="button" className="label-edit" onClick={() => setOrigin({ type: 'subscription', id: { namespace, name: sub.name } })}><FilePenLine size={14}/>编辑原生发布</button>}
                      </td>
                      <td><SubscriptionPolicy subscription={sub} /></td>
                      <td><dl className="sub-progress">
                        {grouped && <div><dt>组内绑定</dt><dd>{bindingLabel(grouped)}</dd></div>}
                        <div><dt>{group?'全局绑定':'当前已绑定'}</dt><dd>{bindings === undefined ? '未上报' : bindings + ' 个集群'}</dd></div>
                        <div><dt>{group?'全局回报 / 期望':'已回报 / 期望'}</dt><dd>{sub.observedReleases} / {sub.desiredReleases}</dd></div>
                        <div><dt>{group?'全局完成':'已确认完成'}</dt><dd>{sub.completionKnown ? sub.completedReleases + ' / ' + sub.desiredReleases : '完成数未知'}</dd></div>
                      </dl>{sub.completionKnown && <small>{sub.status}</small>}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {totalPages>1 && <nav className="sub-paging" aria-label="订阅分页">
          <button disabled={page===1} onClick={()=>setPage(page-1)}>上一页</button>{page} / {totalPages}
          <button disabled={page===totalPages} onClick={()=>setPage(page+1)}>下一页</button></nav>}
      </section>}
      {charts && subscriptions && !subscriptionError &&
          <ReferenceAudit declared={catalog.declared} subscriptions={subscriptions} chartError={charts.error} manifestError={manifestError}/>}
      {!onlySubscriptions && <section className="inventory-panel" aria-labelledby="manifest-list-title">
        <header className="inventory-heading">
          <h2 id="manifest-list-title">Manifest 清单</h2>
          <div className="native-actions"><WorkloadDraftEditor onPreparePublish={nativePublishing ? yaml => setOrigin({ type: 'new', yaml }) : undefined}/>
            {nativePublishing && !headerPublishing && <button type="button" className="label-edit" onClick={() => setOrigin({ type: 'new' })}><FilePlus2 size={14}/>新建原生发布</button>}</div>
          {manifests && <span>{manifests.length} 个清单</span>}
        </header>
        {manifestError && <p className="inventory-warning" role="alert">清单读取失败 · {manifestError}</p>}
        {!manifests && !manifestError && <p className="inventory-empty" role="status">正在加载清单…</p>}
        {manifests?.length === 0 && <p className="inventory-empty">当前没有 Manifest 清单。</p>}
        {!!manifests?.length && <div className="catalog-tools">
          <ReferenceFilter value={refFilter} onChange={setRefFilter}/>
          {focused && <><span>定位资源 · {focused}</span>
            <button type="button" className="inventory-link" onClick={()=>setFocused(null)}>显示全部</button></>}
        </div>}
        {!!manifests?.length && !manifestRows.length && <p className="inventory-empty">没有匹配当前条件的资源。</p>}
        {!!manifestRows.length && (
          <div className="inventory-table-scroll">
            <table className="inventory-table" aria-label="Manifest 清单列表">
              <thead><tr><th>名称 / 命名空间</th><th>模板资源</th><th>模板命名空间</th><th>API 版本</th></tr></thead>
              <tbody>
                {manifestRows.map(({item,impact}) => {
                  const source = nativePublishing && sourceFromManifest(item);
                  return (
                    <tr key={item.namespace + '/' + item.name}>
                      <td><strong>{item.name}</strong><small>{item.namespace || 'default'}</small>
                        <ReferenceList impact={impact}/></td>
                      <td>{item.templateKind || '—'} / {item.templateName || '—'}
                        {source && <div><button type="button" className="label-edit" onClick={() => setOrigin({ type: 'source', id: source })}><FilePenLine size={14}/>编辑工作负载</button></div>}</td>
                      <td>{item.templateNamespace || '—'}</td><td>{item.templateAPIVersion || '—'}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>}
      {nativePublishing && origin && <WorkloadPublishDialog origin={origin} onClose={() => setOrigin(undefined)} onPublished={onPublished}/>}
    </div>
  );
}
