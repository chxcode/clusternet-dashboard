import { expect, it } from 'vitest';
import type { Cluster, SubscriptionDetail } from './api';
import { auditEvidence, inspectSubscription } from './coverageEvidence';

const site = {name:'edge', namespace:'east', uid:'e', clusterId:'one', online:true, status:'Online'} satisfies Cluster;
const other = {...site, namespace:'west', uid:'w', clusterId:'two'};
const feeds = ['camera','logs','agent'].map(name => ({kind:'Deployment', apiVersion:'apps/v1', name}));
const detail: SubscriptionDetail = {
  summary: {name:'video',namespace:'apps', uid:'s', bindingClusters:['east/edge'], bindingClusterCount:1,
    desiredReleases:1,completedReleases:1, observedReleases:1,status:'Completed', completionKnown:true},
  coverage:{registeredClusters:2, labelMatchedClusters:1, matchedTargets:[other]},
  targetClusters:[{...site, observed:true, feedReports:[
    {...feeds[0], available:true, replicaStatus:{replicas:2,readyReplicas:0}},
    {...feeds[1], available:true},
  ]}],
  feeds,
};

it('keeps mismatch after binding, zero readiness and partial reports as independent problems', () => {
  const inspect = inspectSubscription([site,other],detail);
  expect(inspect(site).issues).toEqual(expect.arrayContaining(['unmatched','partial','notReady']));
  expect(inspect(site).readiness).toContain('0/2');
  expect(inspect(other).issues).toEqual(['unbound']);
  expect(inspect(other).readiness).toBe('未执行');
});

it('keeps identity conflicts and incomplete selector evidence unknown', () => {
  const draft = {...detail, coverage:{registeredClusters:2,labelMatchedClusters:1},targetClusters:[{...detail.targetClusters[0], clusterId:'two'}]};
  const actual = inspectSubscription([site,other],draft)(site);
  expect(actual.issues).toEqual(['unknown']);
  expect(actual.readiness).toContain('未知');
  const legacy = {...detail, summary:{...detail.summary,bindingClusters:['edge']}};
  expect(inspectSubscription([site,other],legacy)(other).bound).toBeUndefined();
});

it('does not infer readiness from synchronization, missing metrics, old feeds or zero reported replicas', () => {
  const target = detail.targetClusters[0];
  expect(auditEvidence(true,true,[feeds[2]],target).issues).toContain('noReport');
  for (const replicaStatus of [undefined,{replicas:0,readyReplicas:0}]) {
    const check = auditEvidence(true,true,[feeds[0]],{...target,feedReports:[{...feeds[0],available:true,replicaStatus}]});
    expect(check.issues).not.toContain('notReady');
    expect(check.readiness).not.toContain('已就绪');
  }
  const report = {...feeds[0], available:true,replicaStatus:{readyReplicas:2,replicas:2}};
  expect(auditEvidence(true,true,[feeds[0]],{...target,feedReports:[report]}).issues).toEqual([]);
  expect(auditEvidence(true,true,[feeds[0]],{...target,feedReports:[report,report]}).issues).toEqual(['unknown']);
});

it('requires evidence from this incarnation and does not silently join stale targets',()=>{
  const replaced = {...site,uid:'new-instance'};
  const inspect = inspectSubscription([replaced,other],{...detail,coverage:{registeredClusters:2,labelMatchedClusters:1,matchedTargets:[site]}});
  expect(inspect(replaced).issues).toEqual(['unknown']);
  expect(inspect(replaced).report).toBeUndefined();
});

it('distinguishes a replicated workload from supporting resources with no readiness metric',()=>{
  const target=detail.targetClusters[0];
  const config={kind:'ConfigMap',apiVersion:'v1',name:'settings'};
  const report={...feeds[0],available:true,replicaStatus:{readyReplicas:2,replicas:2}};
  const received={...target,feedReports:[report,{...config,available:true}]};
  expect(auditEvidence(true,true,[feeds[0],config],received).readiness).toBe('已就绪');
  expect(auditEvidence(true,true,[config],received).readiness).toContain('不适用');
});

it('honors unavailable replicas even when every existing replica is ready or the ready count was omitted',()=>{
  const target=detail.targetClusters[0];
  const samples:Record<string,number>[]=[
    {replicas:1,readyReplicas:1,unavailableReplicas:2},
    {replicas:1,unavailableReplicas:2},
    {replicas:0,unavailableReplicas:2},
    {unavailableReplicas:2},
  ];
  for (const replicaStatus of samples) {
    const value=auditEvidence(true,true,[feeds[0]],{...target,feedReports:[{...feeds[0],available:true,replicaStatus}]});
    expect(value.issues).toContain('notReady');
    expect(value.readiness).toContain('不可用副本 2');
  }
});

it('keeps contradictory counters, omitted readiness and reported zero separate from healthy workloads',()=>{
  const target=detail.targetClusters[0];
  const samples:Record<string,number>[]=[{replicas:1,readyReplicas:2},{replicas:0,readyReplicas:1},{replicas:2}];
  for (const replicaStatus of samples) {
    const value=auditEvidence(true,true,[feeds[0]],{...target,feedReports:[{...feeds[0],available:true,replicaStatus}]});
    expect(value.issues).toEqual(['unknown']);
    expect(value.readiness).toContain('未知');
  }
  const value=auditEvidence(true,true,feeds.slice(0,2),{...target,feedReports:[
    {...feeds[0],available:true,replicaStatus:{replicas:1,readyReplicas:1}},
    {...feeds[1],available:true,replicaStatus:{replicas:0}},
  ]});
  expect(value.readiness).toContain('上报副本数为 0');
  expect(value.issues).toEqual(['unknown']);
});

it('retains qualified bindings without attributing a report to two sites sharing a registration ID',()=>{
  const duplicate={...other,clusterId:site.clusterId};
  const sites=[site,duplicate];
  const feedReports=[{...feeds[0],available:true,replicaStatus:{replicas:1,readyReplicas:1}}];
  const inspect=inspectSubscription(sites,{
    summary:{...detail.summary,bindingClusters:['east/edge','west/edge'],bindingClusterCount:2},
    feeds:[feeds[0]],coverage:{registeredClusters:2,labelMatchedClusters:2,matchedTargets:sites},
    targetClusters:sites.map(s=>({...s,observed:true,feedReports})),
  });
  for (const s of sites) {
    expect(inspect(s)).toMatchObject({bound:true,matched:true,issues:['unknown'],readiness:'未知'});
    expect(inspect(s).report).toBeUndefined();
  }
});
