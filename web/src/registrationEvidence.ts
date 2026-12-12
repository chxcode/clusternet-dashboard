import type { Cluster, Registration } from './api';

type Check = { label:string; cluster?:Cluster; request?:Registration };

// spec.clusterName can be reused. Only the registration ID and the assigned
// ManagedCluster identity corroborate the relationship in both directions.
function related(request:Registration, site:Cluster) {
  return (request.clusterID && request.clusterID === site.clusterId) ||
    (request.dedicatedNamespace && request.dedicatedNamespace === site.namespace && request.managedCluster === site.name);
}

export function registrationState(request:Registration, sites?:Cluster[]):Check {
  if (request.deleting) return {label:'请求删除中 · 待核实'};
  if (request.result === 'Denied' || request.result === 'Failed') return {label:'审批未通过'};
  if (request.result === 'Pending') return {label:'等待审批'};
  if (!request.result && !request.managedCluster && !request.dedicatedNamespace && !request.failureReason &&
    (!request.namespaceEvidence || request.namespaceEvidence === 'available') &&
    !sites?.some(site=>related(request,site))) {
    return {label:'等待审批 · 结果未上报'};
  }
  if (request.result !== 'Approved') return {label:'审批结果待核实'};
  if (!sites || !request.clusterID) return {label:'已批准 · 集群身份待核实'};
  const matches = sites.filter(site => related(request,site));
  if (!matches.length) return {label:'已批准 · 等待创建 ManagedCluster'};
  const site = matches[0];
  if (matches.length !== 1 || site.clusterId !== request.clusterID ||
    (request.managedCluster && request.managedCluster !== site.name) ||
    (request.dedicatedNamespace && request.dedicatedNamespace !== site.namespace)) {
    return {label:'集群身份冲突 · 待核实'};
  }
  if (!request.managedCluster || !request.dedicatedNamespace) return {label:'已批准 · 等待确认分配的集群身份'};
  return {label:'已批准 · 已接入',cluster:site};
}

export function approvalFor(site:Cluster, sites:Cluster[] | undefined, requests:Registration[]):Check {
  const matches = requests.filter(request=>related(request,site));
  if (!matches.length) return {label:'未找到对应注册记录 · 待核实'};
  if (matches.length > 1) return {label:'注册记录不唯一 · 待核实'};
  const request = matches[0];
  const result = registrationState(request,sites);
  if (!result.cluster || result.cluster.uid !== site.uid || result.cluster.namespace !== site.namespace ||
    result.cluster.name !== site.name) return {label:result.cluster ? '站点身份已变化 · 待核实' : result.label};
  return {...result,request};
}
