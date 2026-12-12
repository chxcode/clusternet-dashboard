import { ViewingGroup, WorkspaceLink } from './WorkspaceLink';
import { FleetSelector } from './FleetSelector';
import { projectGroup } from './fleetGroups';
import { PreferenceSync, usePreferenceScope } from './PreferenceSync';
import { CoverageChecks } from './CoverageChecks';
import { environmentFilter } from './Environment';
import { Fragment, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { Activity, Boxes, ChevronRight, GitFork, Layers3, LayoutDashboard, ListChecks, LogOut, Menu, Network, RefreshCw, ScanHeart, ShieldCheck, Tag, X } from 'lucide-react';
import { fetchClusters, fetchContext, fetchDiagnostics, fetchFeedInventories, fetchGlobalizations, fetchHelmReleases, fetchLocalizations, fetchManifests, fetchSubscriptionDetail, fetchSubscriptions, type Subscription } from './api';
import type { ComponentProps } from 'react';
import { CatalogNavigation, distributionView } from './CatalogNavigation';
import { fetchBases, fetchHelmCharts, fetchRegistrations, fetchTriageStates } from './api';
import { Releases } from './Releases';
import { HostConnections } from './HostConnections';
import { RemoteDiagnostics } from './RemoteDiagnostics';
import { clusterListHref, sourceFromParams, type RemoteSource } from './remoteDiagnosticsApi';
import { ClusterFilters, type ClusterFilterValue } from './ClusterFilters';
import { ClusterList } from './ClusterList';
import { DiagnosticsPanel } from './Diagnostics';
import { filterClusters, matchesCluster } from './clusterFiltering';
import { Overview } from './Overview';
import { PropagationFilterControls } from './PropagationFilterControls';
import { PropagationSummary } from './PropagationSummary';
import { propagationFilters } from './propagationFiltering';
import { SubscriptionDetailView } from './SubscriptionDetail';
import { SubscriptionPicker } from './SubscriptionPicker';
import { pageFromPath, pathForPage, type DashboardPage } from './routing';
import { useResource, type DataResult } from './useResource';
import { ThemeControls } from './ThemeControls';
import { Login } from './Login';
import { loginRequiredAtLoad, onLoginRequired, signOut } from './session';
import { BrandMark } from './BrandMark';
import { AutoRefresh, NewRelease, QuickSearch } from './WorkspaceActions';
import { ClusterApplications, SubscriptionRelations } from './ApplicationRelations';
import { useClusterPreferences } from './ClusterPreferences';
import './styles.css';

const pages = [
  { id: 'overview', label: '运行总览', icon: LayoutDashboard },
  { id: 'managed-clusters', label: '子集群', icon: Network },
  { id: 'subscriptions', label: '应用分发', icon: Boxes },
  { id: 'propagation-status', label: '分发详情', icon: GitFork },
  { id: 'releases', label: 'Helm 发布记录', icon: Layers3 },
  { id: 'diagnostics', label: '集群诊断', icon: ScanHeart },
] as const;
const groups: Partial<Record<DashboardPage,string>> = {
  'managed-clusters': '集群管理', subscriptions: '应用管理', diagnostics:'运维工具',
};

function workspaceLocation() { return window.location.pathname + window.location.search; }
function lastUpdate(sources: DataResult<unknown>[]) {
  const times = sources.map(source => source.updatedAt).filter((t): t is number => t !== undefined);
  return times.length ? new Date(Math.min(...times)).toLocaleTimeString('zh-CN', { hour12: false }) : undefined;
}

// The command window brings the terminal emulator, which other pages do not need.
const KubectlTerminal = lazy(() => import('./KubectlTerminal').then(module => ({ default: module.KubectlTerminal })));

// Load publication tooling (including the YAML parser) only on demand.
const RegistrationCatalog = lazy(()=>import('./ResourceCatalog').then(m=>({default:m.RegistrationCatalog})));
const DistributionCatalog = lazy(()=>import('./ResourceCatalog').then(m=>({default:m.DistributionCatalog})));
const LazyAppResources = lazy(() => import('./AppResources').then(module => ({ default:module.AppResources })));
function AppResources(props: ComponentProps<typeof LazyAppResources>) {
  return <Suspense fallback={<p role="status">加载分发资源…</p>}><LazyAppResources {...props}/></Suspense>;
}

function RemoteUnavailable({ message }: { message: string }) {
  return <p className="workspace-message" role="status">{message}{' '}
    <WorkspaceLink className="inventory-link" href={clusterListHref()}>返回子集群列表</WorkspaceLink></p>;
}

const clusterTitles: ReadonlyMap<string, string> = new Map([
  ['remote', '子集群远程诊断'], ['terminal', 'kubectl 命令窗口'], ['hosts', '子集群主机连接'], ['registrations', '子集群注册'],
  ['kubectl', '子集群 kubectl 命令'],
]);

function ClusterWorkspace({ view, source, revision, diagnostics, hosts, nodeTerminal, kubectl }: {
  view: string; source?: RemoteSource; revision: number; diagnostics?: boolean; hosts?: boolean; nodeTerminal?: boolean; kubectl?: boolean;
}) {
  if (view === 'kubectl') {
    if (!kubectl) return <RemoteUnavailable message="此工作区未启用 kubectl 命令窗口。" />;
    if (!source || !('clusterId' in source)) return <RemoteUnavailable message="该链接缺少有效的目标子集群。" />;
    return <Suspense fallback={<p className="workspace-message" role="status">正在加载命令窗口…</p>}>
      <KubectlTerminal clusterId={source.clusterId} />
    </Suspense>;
  }
  if (view === 'hosts') {
    if (!hosts && !nodeTerminal) return <RemoteUnavailable message="此工作区未配置主机连接。" />;
    if (!source || !('clusterId' in source)) return <RemoteUnavailable message="该链接缺少有效的目标子集群。" />;
    return <HostConnections clusterId={source.clusterId} revision={revision} directory={!!hosts} nodeTerminal={!!nodeTerminal} />;
  }
  if (!diagnostics) return <RemoteUnavailable message="此工作区未启用子集群远程诊断。" />;
  if (!source || (view === 'terminal' && !('clusterId' in source))) return <RemoteUnavailable message="该链接缺少有效的诊断目标。" />;
  return <RemoteDiagnostics source={source} revision={revision} terminal={view === 'terminal'} />;
}

// A dashboard that requires a login shows its form first, and again as soon as
// any request finds the login ended. The workspace is not kept behind the
// form, so signing in starts a fresh one.
export default function App() {
  const [locked, setLocked] = useState(loginRequiredAtLoad);
  useEffect(() => onLoginRequired(() => setLocked(true)), []);
  if (locked) return <Login onDone={() => setLocked(false)} />;
  return <Workspace onSignedOut={() => setLocked(true)} />;
}

function Workspace({ onSignedOut }: { onSignedOut: () => void }) {
  const [location, setLocation] = useState(workspaceLocation);
  const [refresh, setRefresh] = useState(0);
  const [mobileNav, setMobileNav] = useState(false);
  const [signOutFailed, setSignOutFailed] = useState(false);
  const menuButton = useRef<HTMLButtonElement>(null);
  const url = new URL(location, window.location.origin);
  const page = pageFromPath(url.pathname);
  const params = url.searchParams;
  const context = useResource(fetchContext, true, refresh);
  const ready = context.data?.configured === true;
  const parentName = context.data?.displayName || (context.data?.inCluster ? '集群内连接' : context.data?.name)
    || (context.loading ? '读取中' : '未配置');
  const version = context.data?.version || (context.loading ? '读取中' : '未知');
  // A refresh starts with the context request. Keep each cluster's cached data under its own identity.
  const dataRevision = context.updatedAt ?? 0;
  const scope = context.data?.name ?? '';
  const localScope = JSON.stringify([scope,context.data?.account ?? '']);
  const sync = usePreferenceScope(localScope, ready && context.data?.preferenceSync && context.data.account
    ? context.data.preferenceScope : undefined);
  const unavailable=!!context.data?.preferenceUnavailable;
  const preferenceScope=unavailable?'unavailable':sync.current;
  const groupID = params.get('group') || '';
  const preferences = useClusterPreferences(preferenceScope);
  const overview = page === 'overview';
  const propagation = page === 'propagation-status';
  const clusterView = page === 'managed-clusters' ? params.get('view') : null;
  const registrationPage = clusterView === 'registrations';
  const hostDirectoryReady = clusterView === 'hosts' && context.data?.hostConnections === true;
  const remotePage = clusterView === 'remote' || clusterView === 'terminal' || clusterView === 'hosts' || clusterView === 'kubectl';
  const remoteSource = useMemo(() => sourceFromParams(new URL(location, window.location.origin).searchParams), [location]);
  const coverage = page==='subscriptions' && params.get('view')==='coverage';
  const manifestPage = page==='subscriptions' && params.get('view')==='manifests';
  const resourcesPage = manifestPage || page==='subscriptions' && !!distributionView(params.get('view'));
  const environment = environmentFilter(params);
  const title = coverage ? '应用覆盖检查' : resourcesPage ? '分发资源' : clusterTitles.get(clusterView ?? '') || pages.find(item => item.id === page)!.label;
  const distributionTab = page === 'subscriptions' ? distributionView(params.get('view')) : undefined;
  const subscriptionList = page === 'subscriptions' && !distributionTab && !coverage;
  const registrations = useResource(fetchRegistrations, ready && registrationPage, dataRevision, scope);
  const helmCharts = useResource(fetchHelmCharts, ready && (distributionTab === 'helmcharts' || subscriptionList), dataRevision, scope);
  const bases = useResource(fetchBases, ready && distributionTab === 'bases', dataRevision, scope);
  const showGroup = overview || coverage || propagation || page==='releases' ||
    (subscriptionList && !manifestPage) || (page==='managed-clusters' && !registrationPage && !remotePage);
  const clusters = useResource(fetchClusters, ready && (showGroup || registrationPage || manifestPage || distributionTab==='helmcharts'), dataRevision, scope);
  const releases = useResource(fetchHelmReleases, ready && (overview || page === 'releases'), dataRevision, scope);
  const trackReleases = !!context.data?.releaseTriage;
  const deleteEnabled = !!context.data?.releaseDeletion;
  const operations = [context.data?.clusterPropertyEditing && '集群属性', context.data?.labelEditing && '集群标签', trackReleases && '失败发布跟进',
            context.data?.chartVersionEditing && 'HelmChart 版本', deleteEnabled && '删除失败发布', context.data?.chartDeployment && '部署 HelmChart', context.data?.chartSourceEditing && '编辑 Chart 配置', context.data?.nativePublishing && '发布工作负载',
            context.data?.failedRegistrationDeletion && '删除未批准的注册请求'].filter(Boolean);
  const access = !operations.length ? '只读' : operations.length===1 && context.data?.labelEditing ? '标签编辑已启用' : '操作已启用';
  const refreshReleases = () => setRefresh(n => n + 1);
  const followUp = useResource(fetchTriageStates, ready && trackReleases && page === 'releases', dataRevision, scope);
  const subscriptions = useResource(fetchSubscriptions, ready && (overview || coverage || subscriptionList || propagation || distributionTab === 'helmcharts'), dataRevision, scope);
  const manifests = useResource(fetchManifests, ready && (overview || subscriptionList), dataRevision, scope);
  const globalizations = useResource(fetchGlobalizations, ready && (overview || distributionTab === 'globalizations'), dataRevision, scope);
  const localizations = useResource(fetchLocalizations, ready && (overview || distributionTab === 'localizations'), dataRevision, scope);
  const feedInventories = useResource(fetchFeedInventories, ready && (overview || distributionTab === 'feedinventories'), dataRevision, scope);
  const diagnostics = useResource(fetchDiagnostics, ready && page === 'diagnostics', dataRevision, scope);
  const selectedName = params.get('name') || '';
  const selectedNamespace = params.get('namespace') || 'default';
  const loadDetail = useCallback((signal: AbortSignal) =>
    fetchSubscriptionDetail(selectedNamespace, selectedName, signal), [selectedNamespace, selectedName]);
  const detail = useResource(loadDetail, ready && propagation && !!selectedName, dataRevision, scope);

  const group = useMemo(()=>projectGroup(groupID,preferences.groups,clusters.data,subscriptions.data,releases.data,detail.data),
    [groupID,preferences.groups,clusters.data,subscriptions.data,releases.data,detail.data]);
  const viewedClusters = group ? group.members : clusters.data;
  const viewedSubscriptions = group ? group.subscriptions : subscriptions.data;
  const viewedDetail = group ? group.detail : detail.data;
  const viewedReleases = group ? group.releases : releases.data;
  const releaseRows = trackReleases && followUp.data ? viewedReleases?.map(release => ({
    ...release, triage: release.triageIncident ? followUp.data?.[release.triageIncident] : undefined,
  })) : viewedReleases;
  const outside = group && viewedClusters && page==='managed-clusters' &&
    (params.has('inspect') || params.has('clusterName')) &&
    !viewedClusters.some(c=>(!params.has('inspect')||params.get('inspect')===(c.namespace||'')+'/'+c.name) &&
      matchesCluster(params,c.name,c.namespace,c.clusterId));
  const outsideRelease = group && page==='releases' && params.has('name') &&
    releases.data?.some(r=>r.name===params.get('name') && r.namespace===params.get('namespace') && !group.releases?.includes(r));
  const materialSources = [manifests, globalizations, localizations, feedInventories];
  const materials = {
    data: manifests.data && globalizations.data && localizations.data && feedInventories.data
      ? { manifests: manifests.data.length, globalizations: globalizations.data.length, localizations: localizations.data.length, feedInventories: feedInventories.data.length }
      : undefined,
    loading: materialSources.some(source => source.loading),
    error: materialSources.find(source => source.error)?.error,
  };
  const distributionSources = { globalizations, localizations, feedinventories: feedInventories, helmcharts: helmCharts, bases };
  const sourcesByPage: Record<DashboardPage, DataResult<unknown>[]> = {
    overview: [clusters, releases, subscriptions, ...materialSources],
    'managed-clusters': remotePage ? [] : registrationPage ? [registrations] : [clusters], releases: trackReleases ? [releases, followUp] : [releases],
    subscriptions: coverage ? [clusters,subscriptions] : distributionTab === 'helmcharts' ? [helmCharts,subscriptions]
      : distributionTab ? [distributionSources[distributionTab]] : [subscriptions, manifests,helmCharts],
    'propagation-status': selectedName ? [subscriptions, detail] : [subscriptions], diagnostics: [diagnostics],
  };
  const sources = ready ? sourcesByPage[page] : [context];
  if (ready && showGroup && !sources.includes(clusters)) sources.push(clusters);
  const busy = context.loading || sources.some(source => source.loading);
  const updated = ready ? lastUpdate(sources) : undefined;
  const partial = Boolean(context.error || sources.some(source => source.error));
  const refreshLabel = busy ? '正在更新…' : partial ? ('部分数据未更新' + (updated ? ' · ' + updated : '')) : updated ? '更新于 ' + updated : '';
  const status = params.get('status');
  const clusterFilter: ClusterFilterValue = {
    status: status === 'online' || status === 'offline' || status === 'unknown' || status === 'attention' ? status : 'all',
    favorites:params.get('favorites')==='1', app: params.get('app') || 'all', labelQuery: params.get('q') || '',
  };
  const filter = propagationFilters.find(value => value === params.get('filter')) || 'all';

  function navigate(href: string, replace = false) {
    const oldPath = window.location.pathname;
    if (workspaceLocation() !== href) window.history[replace ? 'replaceState' : 'pushState']({}, '', href);
    setLocation(workspaceLocation());
    setMobileNav(false);
    if (oldPath !== window.location.pathname) document.documentElement.scrollTop = 0;
  }
  function updateQuery(updates: Record<string, string>, replace = false) {
    const next = new URLSearchParams(window.location.search);
    for (const [key, value] of Object.entries(updates)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    const query = next.toString();
    navigate(window.location.pathname + (query ? '?' + query : ''), replace);
  }
  function handleLink(event: MouseEvent<HTMLDivElement>) {
    if (event.defaultPrevented || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const anchor = event.target instanceof Element ? event.target.closest('a[href]') : null;
    if (!(anchor instanceof HTMLAnchorElement) || anchor.target || anchor.hasAttribute('download')) return;
    const dest = new URL(anchor.href);
    if (dest.origin !== window.location.origin || !pages.some(item => pathForPage(item.id) === dest.pathname)) return;
    event.preventDefault();
    if (groupID && !dest.searchParams.has('group')) dest.searchParams.set('group', groupID);
    navigate(dest.pathname + dest.search);
  }
  function selectSubscription(sub: Subscription) {
    updateQuery({ namespace: sub.namespace || 'default', name: sub.name, filter: '' });
  }

  useEffect(() => {
    const onPop = () => { setLocation(workspaceLocation()); setMobileNav(false); };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);
  useEffect(() => { document.title = title + ' · Clusternet Dashboard'; }, [title]);
  useEffect(() => {
    if (!mobileNav) return;
    const escape = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { setMobileNav(false); menuButton.current?.focus(); }
    };
    window.addEventListener('keydown', escape);
    return () => window.removeEventListener('keydown', escape);
  }, [mobileNav]);

  return <ViewingGroup.Provider value={groupID}><div className="app-frame" onClick={handleLink}>
    <aside className={mobileNav ? 'sidebar is-open' : 'sidebar'}>
      <WorkspaceLink href={pathForPage('overview')} className="sidebar-brand">
        <BrandMark/><strong>Clusternet</strong>
      </WorkspaceLink>
      <button ref={menuButton} className="nav-trigger" type="button" aria-label={mobileNav ? '关闭导航' : '打开导航'}
        aria-controls="workspace-navigation" aria-expanded={mobileNav} onClick={() => setMobileNav(!mobileNav)}>
        {mobileNav ? <X size={20} /> : <Menu size={20} />}
      </button>
      <div className="sidebar-sections">
        <nav id="workspace-navigation" className="sidebar-nav" aria-label="工作区导航">
          {pages.map(({ id, label, icon: Icon }) =>
            <Fragment key={id}>
              {groups[id] && <div className="nav-label">{groups[id]}</div>}
              {id==='propagation-status' ? <>
                <WorkspaceLink href={pathForPage('subscriptions')+'?view=coverage'} aria-current={coverage?'page':undefined}>
                  <ListChecks size={18}/><span>应用覆盖检查</span></WorkspaceLink>
                <WorkspaceLink href={pathForPage('subscriptions')+'?view=manifests'} aria-current={resourcesPage?'page':undefined}>
                  <GitFork size={18}/><span>分发资源</span></WorkspaceLink>
              </> : <WorkspaceLink href={pathForPage(id)}
                aria-current={id==='subscriptions' ? (propagation || (subscriptionList && !manifestPage) ? 'page' : undefined)
                  : id===page && !registrationPage ? 'page' : undefined}>
                <Icon size={18} aria-hidden="true" /><span>{label}</span>
              </WorkspaceLink>}
              {id === 'managed-clusters' && <WorkspaceLink className="registration-shortcut" href={pathForPage(id) + '?view=registrations'}
                aria-current={registrationPage ? 'page' : undefined}><ListChecks size={15} aria-hidden="true" /><span>子集群注册</span></WorkspaceLink>}
            </Fragment>)}
        </nav>
        <div className="nav-access">父集群面板 · {access}
          {context.data?.childKubectl && <div>子集群 kubectl · {context.data.childKubectl==='readwrite'?'可写':'只读'}</div>}</div>
        <div className="sidebar-footer"><Tag size={15} aria-hidden="true" /><span className="dashboard-version"
          title={'Dashboard 版本 ' + version}>版本 {version}</span></div>
      </div>
    </aside>
    <main className="dashboard-content">
      <header className="workspace-bar">
        <div className="workspace-context"><Network size={16} aria-hidden="true" /><span>父集群</span>
          <ChevronRight size={13} aria-hidden="true" /><strong title={parentName}>{parentName}</strong></div>
        <div className="workspace-actions">
          {ready && !remotePage && <QuickSearch key={preferenceScope} preferences={preferences}/>}
          <span className="access-mode" title={operations.join('、') || '只读'}>
            <ShieldCheck size={14} /><span>父集群面板 · <span>{access}</span></span>
            {context.data?.childKubectl && <span className={context.data.childKubectl==='readwrite'?'child-write':''}>kubectl {context.data.childKubectl==='readwrite'?'可写':'只读'}</span>}
          </span>
          <ThemeControls />
          {context.data?.account && <button type="button" className={'theme-toggle' + (signOutFailed ? ' sign-out-failed' : '')}
            aria-label="退出登录" title={signOutFailed ? '退出失败，请重试' : '退出登录（' + context.data.account + '）'}
            onClick={async () => { if (await signOut()) onSignedOut(); else setSignOutFailed(true); }}>
            <LogOut size={15} aria-hidden="true" /><span>{signOutFailed ? '退出失败，重试' : '退出'}</span>
          </button>}
        </div>
      </header>
      <div className="page-inner">
        <header className="page-heading"><div className="fleet-heading"><h1>{title}</h1>
          {ready && showGroup && <FleetSelector key={preferenceScope} preferences={preferences} active={groupID}
            clusters={clusters.data} count={clusters.data && viewedClusters?.length} disabled={unavailable || !clusters.data || !!clusters.error}
            onSelect={id=>updateQuery({group:id,page:''})}/>}
          {sync.shared && !remotePage && <PreferenceSync key={sync.shared} {...sync} account={context.data!.account!}/>}
        </div><div className="refresh-controls">
          {!remotePage && <span aria-live="polite">{refreshLabel}</span>}
          <button type="button" className="refresh-button" aria-label="刷新" title="刷新" disabled={busy} onClick={() => setRefresh(n => n + 1)}>
            <RefreshCw size={14} className={busy ? 'spinning' : ''} />刷新
          </button>
          {!remotePage && ready && <AutoRefresh key={scope} onRefresh={()=>{if (!busy) setRefresh(n=>n+1);}}/>}
          {ready && (overview || page==='subscriptions' || propagation || page==='releases') &&
            <NewRelease key={JSON.stringify([preferenceScope,page])} native={context.data?.nativePublishing} helm={context.data?.chartDeployment} refresh={()=>setRefresh(n=>n+1)}/>}
        </div></header>
        {ready && unavailable && !remotePage && <p className="fleet-notice" role="alert">偏好存储暂时不可用，已暂停读取和编辑。原有数据仍保留，请刷新重试。</p>}
        {ready && group && showGroup && <>
          {group.invalid ? <p className="fleet-notice" role="alert">分组已删除或当前账号无法读取。请切换分组或返回全部集群。</p>
            : clusters.error ? <p className="fleet-notice">集群清单读取失败，无法确认最新分组范围。</p>
            : clusters.data && !group.members.length && <p className="fleet-notice">当前分组没有可确认的成员。请调整条件或返回全部集群。</p>}
          {group.unresolved>0 && <p className="fleet-notice">{group.unresolved} 个注册 ID 缺失或重复，未计入本组。</p>}
          {clusters.data && outsideRelease && <p className="fleet-notice">该 Helm 发布位于组外或归属待核实。请切换分组查看。</p>}
          {clusters.data && outside && <p className="fleet-notice">链接中的站点不在当前组内或身份已变化。请核对后切换分组。</p>}
          {(overview || page==='releases') && group.unknownReleases>0 && <p className="fleet-notice">{group.unknownReleases} 条 Helm 记录归属未知，未计入组内统计。</p>}
        </>}
        {ready && group && (registrationPage || resourcesPage) && <p className="fleet-notice">此页展示全局资源，不受查看分组限制。</p>}
        {context.error && <p className="feedback-error" role="alert">无法更新父集群信息 · {context.error}</p>}
        {!ready && !hostDirectoryReady ? <section className="workspace-message"><Activity size={22} />
          {context.loading ? '正在读取父集群配置…' : context.error ? '无法读取工作区，请重试刷新。' : '尚未配置 Kubernetes 客户端。配置父集群后重新启动服务即可查看数据。'}
        </section> : <>
          {overview && <Overview clusters={clusters} releases={releases} subscriptions={subscriptions} materials={materials} group={group} />}
          {page === 'managed-clusters' && !remotePage && <CatalogNavigation clusters view={registrationPage ? 'registrations' : ''} />}
          {registrationPage && <Suspense fallback={<p role="status">加载注册请求…</p>}><RegistrationCatalog clusters={clusters} result={registrations} deletionEnabled={context.data?.failedRegistrationDeletion} onRefresh={() => setRefresh(n => n + 1)} /></Suspense>}
          {remotePage && <ClusterWorkspace key={JSON.stringify([scope, remoteSource, clusterView])} view={clusterView}
            source={remoteSource} revision={dataRevision} diagnostics={context.data?.remoteDiagnostics} hosts={context.data?.hostConnections}
            nodeTerminal={context.data?.nodeTerminal} kubectl={!!context.data?.childKubectl} />}
          {page === 'managed-clusters' && !registrationPage && !remotePage && <>
            {environment && <button type="button" className="cw-exact" aria-label={'移除环境筛选 '+environment.text}
              onClick={()=>updateQuery({environment:'',version:'',page:'',inspect:''})}>{environment.text}<X size={14}/></button>}
            <ClusterFilters preferences={unavailable?undefined:preferences} clusters={viewedClusters || []} value={clusterFilter} onChange={(next, resetScope) => updateQuery({
              ...(resetScope && {environment:'',version:'',clusterName:'',clusterNamespace:'',clusterRef:''}), favorites:next.favorites?'1':'',
              status: next.status === 'all' ? '' : next.status, page:'', inspect:'', app: next.app === 'all' ? '' : next.app, q: next.labelQuery,
            }, next.labelQuery !== clusterFilter.labelQuery)} />
            <ClusterList allClusters={clusters.data} preferenceScope={preferenceScope} revision={dataRevision} clusterPropertyEditing={context.data?.clusterPropertyEditing} preferences={unavailable?undefined:preferences} key={JSON.stringify([preferenceScope, clusterFilter])} remoteDiagnostics={context.data?.remoteDiagnostics} hostConnections={context.data?.hostConnections || context.data?.nodeTerminal} params={params} onQuery={updateQuery} childKubectl={context.data?.childKubectl}
              renderDetails={cluster=><ClusterApplications cluster={cluster} revision={dataRevision} />}
              labelEditing={context.data?.labelEditing} onSaved={() => setRefresh(n => n + 1)} clusters={filterClusters(environment ? (viewedClusters ?? []).filter(environment.matches) : viewedClusters ?? [], clusterFilter, preferences)}
              totalCount={viewedClusters?.length} loading={clusters.data === undefined && clusters.loading}
              error={clusters.error} onClear={() => updateQuery({environment:'',version:'',favorites:'',clusterName:'',clusterNamespace:'',clusterRef:'',page:'',inspect:'',status:'',app:'',q:''})} />
          </>}
          {page === 'releases' && trackReleases && followUp.error && <p className="feedback-error" role="alert">工作台跟进记录读取失败 · {followUp.error}</p>}
          {page === 'releases' && trackReleases && !followUp.data && !followUp.error && <p role="status">正在读取工作台跟进记录…</p>}
          {page === 'releases' && <Releases key={scope} releases={releaseRows} error={releases.error}
            remoteDiagnostics={context.data?.remoteDiagnostics} triageEnabled={trackReleases && !!followUp.data && !followUp.error} onTriageSaved={refreshReleases}
            deleteEnabled={deleteEnabled} onDeleted={refreshReleases} onRefresh={refreshReleases} releasesUpdatedAt={releases.updatedAt}
            revision={dataRevision} params={params} onQuery={updateQuery} />}
          {coverage && !unavailable && <CoverageChecks revision={dataRevision} groupClusters={group?.members} groupName={group?.name} clusters={clusters} subscriptions={subscriptions} preferenceScope={preferenceScope}/>}
          {page === 'subscriptions' && !coverage && <CatalogNavigation view={manifestPage?'manifests':distributionTab} />}
          <Suspense fallback={<p role="status">加载分发资源…</p>}>
          {distributionTab === 'globalizations' && <DistributionCatalog key={JSON.stringify([scope,location])} view={distributionTab} result={globalizations} />}
          {distributionTab === 'localizations' && <DistributionCatalog key={JSON.stringify([scope,location])} view={distributionTab} result={localizations} />}
          {distributionTab === 'helmcharts' && <DistributionCatalog key={JSON.stringify([scope,location])} view={distributionTab} result={helmCharts} subscriptions={subscriptions} clusters={clusters}
            versionEditing={context.data?.chartVersionEditing} deploymentEnabled={context.data?.chartDeployment} sourceEditing={context.data?.chartSourceEditing} onVersionSaved={() => setRefresh(n => n + 1)} />}
          {distributionTab === 'bases' && <DistributionCatalog view={distributionTab} result={bases} />}
          {distributionTab === 'feedinventories' && <DistributionCatalog view={distributionTab} result={feedInventories} />}
          </Suspense>
          {subscriptionList && <AppResources key={location} clusters={clusters} group={manifestPage?undefined:group} onlyManifests={manifestPage} onlySubscriptions={!manifestPage} charts={helmCharts} headerPublishing nativePublishing={context.data?.nativePublishing} onPublished={() => setRefresh(n => n + 1)} subscriptions={subscriptions.data} manifests={manifests.data}
            subscriptionError={subscriptions.error} manifestError={manifests.error} />}
          {propagation && <>
            <WorkspaceLink className="back-subscriptions" href={pathForPage('subscriptions')}>← 返回应用分发</WorkspaceLink>
            <SubscriptionPicker subscriptions={viewedSubscriptions || []} loading={!subscriptions.data && subscriptions.loading}
              error={subscriptions.error} selectedSubscription={selectedName ? {name:selectedName, namespace:selectedNamespace} : undefined} onSelect={selectSubscription} />
            {selectedName ? <>
              {detail.error && <p className="feedback-error" role="alert">订阅详情未更新 · {detail.error}</p>}
              {viewedDetail ? <>
                {group && <p className="fleet-notice">{group.detailUnknown?'部分绑定信息待核实。':!viewedDetail.targetClusters.length?'该订阅没有可确认的组内目标。':''}回报和站点仅展示组内数据，订阅配置及期望发布数为全局值。</p>}
                <PropagationSummary detail={viewedDetail} grouped={!!group} />
                <PropagationFilterControls value={filter} onChange={value => updateQuery({filter:value === 'all' ? '' : value})} />
                <SubscriptionDetailView detail={viewedDetail} grouped={!!group} filter={filter} />
                <SubscriptionRelations key={JSON.stringify([scope,selectedNamespace,selectedName])} detail={viewedDetail} revision={dataRevision}/>
              </> : detail.loading && <p className="workspace-message" role="status">正在加载 {selectedNamespace} / {selectedName}…</p>}
            </> : <AppResources group={group} clusters={clusters} onlySubscriptions manifests={undefined} subscriptions={subscriptions.data} subscriptionError={subscriptions.error}/>}
          </>}
          {page === 'diagnostics' && <DiagnosticsPanel diagnostics={diagnostics.data} loading={!diagnostics.data && diagnostics.loading} error={diagnostics.error} />}
        </>}
      </div>
    </main>
  </div></ViewingGroup.Provider>;
}
