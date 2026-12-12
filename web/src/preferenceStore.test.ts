import { afterEach, expect, it } from 'vitest';
import { loadBundle, mergePreferences, siteKey, coverageKey, type Bundle } from './preferenceStore';

const p = (note:string)=>({alias:'A',note,favorite:false});
const initial:Bundle = { profiles:{'uid:a':p('a')}, groups:[], rules:[], views:[] };
afterEach(()=>localStorage.clear());

it('keeps legacy views, original notes and rules intact on import and skips identical items',()=>{
  const {profiles,views}=initial;
  localStorage.setItem(siteKey('old'),JSON.stringify({profiles,views}));
  localStorage.setItem(coverageKey('old'),'[]');
  expect(loadBundle('old')).toEqual(initial);
  expect(mergePreferences(undefined,initial,initial)).toMatchObject({data:initial, conflicts:[], skipped:1});
  expect(loadBundle('sync:private').profiles).toEqual({});
  localStorage.setItem(coverageKey('old'),'{');
  expect(()=>loadBundle('old')).toThrow();
});
it('merges independent updates, keeps deletions, and asks before overwriting a remote edit',()=>{
  const left={...initial,profiles:{'uid:a':p('left'),'uid:b':p('b')}};
  const right={...initial,profiles:{'uid:a':p('right'),'uid:c':p('c')}};
  const preview=mergePreferences(initial,left,right);
  expect(preview.conflicts).toHaveLength(1);
  expect(preview.data.profiles).toEqual({...right.profiles,'uid:b':p('b')});
  expect(mergePreferences(initial,left,right,new Set([preview.conflicts[0].id])).data.profiles['uid:a'].note).toBe('left');
  expect(mergePreferences(initial,{...initial,profiles:{}},initial).data.profiles).toEqual({});
  expect(mergePreferences(initial,initial,{...initial,profiles:{}}).data.profiles).toEqual({});
});
it('requires a decision for two separately created groups with the same display name',()=>{
  const group={id:'a',name:'生产',mode:'labels' as const,ids:[],labels:'env=prod'};
  const local={...initial,groups:[group]};
  const remote={...initial,groups:[{...group,id:'b',labels:'stage=live'}]};
  const result=mergePreferences(initial,local,remote);
  expect(result.conflicts).toHaveLength(1);
  expect(result.data.groups).toEqual(remote.groups);
  expect(mergePreferences(initial,local,remote,new Set([result.conflicts[0].id])).data.groups).toEqual(local.groups);
});
