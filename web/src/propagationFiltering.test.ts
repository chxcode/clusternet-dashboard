import { describe, expect, it } from 'vitest';
import { filterTargets, targetReport } from './propagationFiltering';

const targets = [
  { name: 'observed-online', online: true, status: 'Online', observed: true },
  { name: 'missing-online', online: true, status: 'Online', observed: false },
  { name: 'missing-offline', online: false, status: 'Offline', observed: false },
];

describe('filterTargets', () => {
  it('filters target clusters by propagation status', () => {
    expect(filterTargets(targets, 'not-observed').map((target) => target.name)).toEqual(['missing-online', 'missing-offline']);
    expect(filterTargets(targets, 'online-not-observed').map((target) => target.name)).toEqual(['missing-online']);
    expect(filterTargets(targets, 'offline').map((target) => target.name)).toEqual(['missing-offline']);
  });
});

it('matches exact resources, keeps unknown, missing, ambiguous and unavailable separate', () => {
  const feeds = ['east','west','other'].map(namespace=>({name:'worker', namespace, kind:'Deployment',apiVersion:'apps/v1'}));
  const mixed = {...targets[0],feedReports:[{...feeds[0],available:false},feeds[1]],unattributedFeeds:[feeds[2]]};
  expect(filterTargets([mixed], 'partial', feeds)).toHaveLength(0);
  expect(filterTargets([mixed], 'unavailable', feeds)).toHaveLength(1);
  expect(filterTargets([mixed], 'ambiguous', feeds)).toHaveLength(1);
  expect(filterTargets([mixed], 'availability-unknown', feeds)).toHaveLength(1);
  expect(filterTargets([mixed], 'attention', feeds)).toHaveLength(1);
  const duplicate = {...mixed,feedReports:[feeds[0],feeds[0]],unattributedFeeds:[]};
  expect(filterTargets([duplicate], 'partial', feeds)).toHaveLength(1);
  expect(filterTargets([targets[0]], 'partial', feeds)).toHaveLength(0);
});

it('does not count a duplicate, ambiguous or legacy response as proof of complete coverage', () => {
  const feeds = ['gateway','inference'].map(name=>({name, kind:'Deployment', apiVersion:'apps/v1'}));
  const details = [{...feeds[0], available:true}, {...feeds[0],available:false}, {...feeds[1],available:true}];
  const conflict = targetReport({...targets[0], feedReports:details}, feeds);
  expect(conflict.ambiguous).toBe(true);
  expect(conflict.attention).toBe(true);
  expect(conflict.label).toContain('归属待确认');
  const legacy = targetReport({...targets[0],available:true}, feeds);
  expect(legacy.partial).toBe(false);
  expect(legacy.unknown).toBe(true);
  expect(legacy.label).toContain('未提供分项');
});

it('ignores replaced feeds in observed, partial, uncertain and health filters', () => {
  const current = {apiVersion:'apps/v1', kind:'Deployment', namespace:'apps', name:'B'};
  const old = {...current, name:'A'};
  const stale = {...targets[0], available:false, feedReports:[{...old, available:false, replicaStatus:{replicas:2,readyReplicas:0}}],
    unattributedFeeds:[old]};
  const summary = targetReport(stale,[current]);
  expect(summary.label).toBe('未回报');
  expect(summary.observed).toBe(false);
  for (const filter of ['observed','partial','unavailable','availability-unknown','ambiguous','not-ready'] as const) {
    expect(filterTargets([stale],filter,[current])).toHaveLength(0);
  }
  expect(filterTargets([stale],'not-observed',[current])).toEqual([stale]);
  expect(filterTargets([stale],'online-not-observed',[current])).toEqual([stale]);
  const complete = {...stale, feedReports:[...stale.feedReports,{...current, available:true}]};
  expect(targetReport(complete,[current])).toMatchObject({full:true, observed:true, attention:false, partial:false});
  expect(targetReport({...complete,observed:false},[current]).observed).toBe(true);
});

it('separates synchronized status from zero ready replicas and respects intentional scale-to-zero', () => {
  const feed = {apiVersion:'apps/v1', kind:'Deployment', namespace:'apps', name:'worker'};
  const withStatus = (replicaStatus:Record<string, number>) => ({
    ...targets[0], feedReports:[{...feed, available:true, replicaStatus}],
  });
  const positive = withStatus({replicas:3, readyReplicas:0});
  const list = [positive, withStatus({replicas:0,readyReplicas:0}), withStatus({readyReplicas:0}), withStatus({replicas:3})];
  expect(filterTargets(list,'not-ready',[feed])).toEqual([positive]);
  expect(filterTargets(list,'attention',[feed])).toEqual([positive]);
  expect(filterTargets(list,'unavailable',[feed])).toHaveLength(0);
  expect(targetReport(positive,[feed]).label).toContain('已同步');
  expect(targetReport(positive,[feed]).label).toContain('就绪副本为 0');
});
