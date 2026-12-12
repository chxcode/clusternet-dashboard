import { expect, it } from 'vitest';
import { resolveGroup, groupIndex, type FleetGroup } from './fleetGroups';
import type { Cluster, Subscription } from './api';

const stations:Cluster[] = ['east','east','east-2'].map((region,i) => ({
  name:'edge-'+i, namespace:'ns-'+i, clusterId:'id-'+i, labels:{region}, online:true,status:'Ready',
}));
const group:FleetGroup = {id:'1',name:'华东',mode:'labels',labels:'region=east',ids:[]};
const sub:Subscription = {name:'demo',status:'ok',bindingClusterCount:3,bindingClusters:['edge-0','ns-1/edge-1','ns-2/edge-2'],
  desiredReleases:3, completedReleases:3, observedReleases:3, completionKnown:true};

it('matches exact labels and projects distinct bindings, preserving source counts',()=>{
  const {members} = resolveGroup(group,stations);
  expect(members).toEqual(stations.slice(0,2));
  const index = groupIndex(stations,members);
  expect(index.bindings(sub)).toEqual({keys:['ns-0/edge-0','ns-1/edge-1'],unknown:false});
  expect(index.release({name:'r',namespace:'ns-0',clusterId:'id-2'})).toBeUndefined();
  expect(index.release({name:'r',namespace:'ns-0',clusterName:'edge-0'})).toBe(true);
  expect(index.release({name:'r',clusterId:'id-2'})).toBe(false);
  expect(sub.bindingClusters).toHaveLength(3);
});
it('does not infer membership from ambiguous or incomplete evidence',()=>{
  const all = stations.concat({...stations[0],namespace:'other'});
  const index = groupIndex(all,stations.slice(0,2));
  expect(index.bindings(sub)).toEqual({keys:['ns-1/edge-1'],unknown:true});
  expect(index.bindings({...sub,bindingClusters:null})).toEqual({keys:[],unknown:true});
  expect(index.bindings({...sub,bindingClusters:['ns-1/edge-1']})).toEqual({keys:['ns-1/edge-1'],unknown:true});
  expect(index.release({name:'r',clusterName:'edge-0'})).toBeUndefined();
  const ids = resolveGroup({...group,mode:'ids',ids:['id-0','id-1','missing']},all);
  expect(ids.members).toEqual([stations[1]]);
  expect(ids.unresolved).toBe(2);
  for (const labels of ['region','region=east,region=east','']) expect(resolveGroup({...group,labels},stations).invalid).toBe(true);
  expect(resolveGroup(undefined,stations).members).toEqual([]);
});
it('preserves explicit zero matches but rejects a stale UID and an incomplete list',()=>{
  const index=groupIndex(stations,stations.slice(0,2));
  const detail={summary:sub,feeds:[],targetClusters:[]};
  expect(index.project({...detail,coverage:{registeredClusters:3,labelMatchedClusters:0}}).coverage?.labelMatchedClusters).toBe(0);
  expect(index.project({...detail,coverage:{registeredClusters:3,labelMatchedClusters:1}}).coverage?.labelMatchedClusters).toBeUndefined();
  expect(index.project({...detail,coverage:{registeredClusters:3,labelMatchedClusters:1,matchedTargets:[
    {name:'edge-0',namespace:'ns-0',uid:'other'}]}}).coverage?.labelMatchedClusters).toBeUndefined();
});
