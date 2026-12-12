import { WorkspaceLink } from './WorkspaceLink';
import { pathForPage } from './routing';
import './catalog.css';

export const distributionTabs = {
  globalizations: '全局覆盖', localizations: '局部覆盖', helmcharts: 'HelmChart',
  bases: 'Base', feedinventories: 'FeedInventory',
};
export type DistributionTab = keyof typeof distributionTabs;
export function distributionView(value: string | null): DistributionTab | undefined {
  return value && Object.prototype.hasOwnProperty.call(distributionTabs, value) ? value as DistributionTab : undefined;
}
export function CatalogNavigation({ clusters, view = '' }: { clusters?: boolean; view?: string }) {
  const tabs = clusters ? { '': '集群列表', registrations: '注册请求' } : { '': '应用订阅', manifests:'Manifest', ...distributionTabs };
  const base = pathForPage(clusters ? 'managed-clusters' : 'subscriptions');
  return <nav className="catalog-nav" aria-label={clusters ? '集群视图' : '分发资源视图'}>
    {Object.entries(tabs).map(([id, label]) => <WorkspaceLink key={id} aria-current={id === view ? 'page' : undefined}
      href={id ? base + '?view=' + id : base}>{label}</WorkspaceLink>)}
  </nav>;
}
