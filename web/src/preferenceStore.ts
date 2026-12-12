import { validPairs } from './labelSyntax';
import { selector, validRule, type Rule } from './coverageRules';
import { getBasePath } from './basePath';
import type { ClusterFilterValue } from './ClusterFilters';
import { resolveGroup, type FleetGroup } from './fleetGroups';

type Profile = { alias:string; note:string; favorite:boolean };
type View = { name:string; filter:ClusterFilterValue };
export type Saved = { profiles:Record<string,Profile>; views:View[]; groups:FleetGroup[] };
export type Bundle = Saved & { rules:Rule[] };
export type Snapshot = { data: Bundle; version:string };
export const blank:Saved = {profiles:{},views:[],groups:[]};
export const isSyncedScope = (scope:string) => scope.startsWith('sync:');
export const siteKey = (scope:string) => 'clusternet.site.v1.' + JSON.stringify([getBasePath(),scope]);
export const coverageKey = (scope:string) => 'clusternet.coverage.v1.' + JSON.stringify([getBasePath(),scope]);
export const snapshotKey = (scope:string) => 'clusternet.snapshot.v1.' + scope;

const strings = (input:unknown):input is string[] => Array.isArray(input) && input.every(v=>typeof v==='string' && !!v);
function unique<T>(items:T[], id:(item:T)=>string) {
  return new Set(items.map(id)).size===items.length;
}
function validateSites(value:Saved):Saved {
  if (!value.profiles || typeof value.profiles !== 'object' || Array.isArray(value.profiles) ||
      !Object.entries(value.profiles).every(([id,p])=>id.startsWith('uid:') && typeof p?.alias==='string' && typeof p.note==='string' && typeof p.favorite==='boolean') ||
      !Array.isArray(value.views) || !value.views.every(v=>typeof v?.name==='string' &&
        typeof v.filter?.app==='string' && typeof v.filter.labelQuery==='string' &&
        ['online','offline','unknown','attention','all'].includes(v.filter.status) &&
        (v.filter.favorites===undefined || typeof v.filter.favorites==='boolean')) ||
      !Array.isArray(value.groups) || !value.groups.every(g=>typeof g?.id==='string' && !!g.id && typeof g.name==='string' &&
        !!g.name.trim() && typeof g.labels==='string' && strings(g.ids) && !resolveGroup(g,[]).invalid) ||
      !unique(value.groups,g=>g.id) || !unique(value.views,v=>v.name)) throw new Error('偏好数据格式异常。');
  return {profiles:value.profiles,views:value.views,groups:value.groups};
}

export function readSites(key:string) {
  const raw=localStorage.getItem(key);
  if (raw===null) return blank;
  const saved=JSON.parse(raw);
  return validateSites({groups:[],...saved});
}

function validateBundle(data:Bundle) {
  if (!Array.isArray(data.rules) || !data.rules.every(validRule) || !unique(data.rules,r=>r.name)) throw new Error('覆盖规则格式异常。');
  const invalid=data.rules.find(r=>r.scope==='labels'&&!validPairs(selector(r.labels)));
  if (invalid) throw new Error('请修正覆盖规则「'+invalid.name+'」中的标签后重试。');
  return {...validateSites(data),rules:data.rules.map(r=>({...r,labels:r.scope==='labels'?r.labels:'',ids:r.scope==='ids'?r.ids:[]}))};
}
export function loadBundle(scope:string):Bundle {
  const rules = JSON.parse(localStorage.getItem(coverageKey(scope)) ?? '[]');
  return validateBundle({...readSites(siteKey(scope)),rules});
}
export function snapshot(data:Snapshot):Snapshot {
  if (typeof data.version!=='string' || !data.version) throw new Error('缺少偏好版本。');
  return {version:data.version, data:validateBundle(data.data)};
}
export function lastSync(scope:string) {
  const raw=localStorage.getItem(snapshotKey(scope));
  if (raw!==null) return snapshot(JSON.parse(raw));
}
export function notifySaved(key:string) {
  window.dispatchEvent(new StorageEvent('storage',{key,newValue:localStorage.getItem(key)}));
}

// Synchronized copies never share keys with the original local settings.
export function keepCopy(scope:string, value:Snapshot) {
  if (!isSyncedScope(scope)) throw new Error('同步范围无效。');
  const {rules,...sites}=value.data;
  const entries = [
    [siteKey(scope),JSON.stringify(sites)], [coverageKey(scope),JSON.stringify(rules)],
    [snapshotKey(scope),JSON.stringify(value)],
  ];
  const previous = entries.map(([key])=>localStorage.getItem(key));
  let written=0;
  try {
    for (const [key,raw] of entries) {localStorage.setItem(key,raw); written++;}
  } catch (error) {
    for (let i=written-1;i>=0;i--) {
      const key=entries[i][0], old=previous[i];
      if (old===null) localStorage.removeItem(key);
      else localStorage.setItem(key,old);
    }
    throw error;
  }
  for (const [key] of entries) notifySaved(key);
}

export function canonical(value:unknown):string {
  if (value===undefined) return '';
  if (value===null || typeof value!=='object') return JSON.stringify(value);
  if (Array.isArray(value)) return '['+value.map(canonical).join(',')+']';
  return '{'+Object.entries(value).sort(([a],[b])=>a<b?-1:a>b?1:0)
    .map(([k,v])=>JSON.stringify(k)+':'+canonical(v)).join(',')+'}';
}

// Three-way merge by stable record identity. During first import there is no
// common ancestor, so missing local items cannot delete any server data.
export function mergePreferences(base:Bundle|undefined, local:Bundle, remote:Bundle, takeLocal=new Set<string>()) {
  const conflicts:{id:string; title:string; local:unknown; remote:unknown}[]=[];
  const changes:string[]=[];
  let skipped=0;
  function merge<T>(kind:string,b:Map<string,T>,l:Map<string,T>,r:Map<string,T>,display?:(value:T)=>string) {
    const result=new Map(r);
    for (const key of new Set([...l.keys(),...b.keys(),...r.keys()])) {
      const before=b.get(key), left=l.get(key), right=r.get(key);
      const id=kind+' · '+key;
      const item=left??right??before;
      const title=(item && display && display(item)) ? kind+' · '+display(item) : id;
      if (canonical(left)===canonical(right)) { skipped++; continue; }
      if (canonical(left)===canonical(before)) {
        changes.push((right===undefined?'本机移除 ': '从服务端读取 ')+title);
        continue;
      }
      if (canonical(right)!==canonical(before)) {
        conflicts.push({id,title,local:left,remote:right});
        if (!takeLocal.has(id)) continue;
      }
      if (left===undefined) result.delete(key);
      else result.set(key,left);
      changes.push((!left?'删除 ':right?'更新 ':'新增 ')+title);
    }
    return result;
  }
  const byName=<T extends {name:string}>(values?:T[])=>new Map(values?.map(v=>[v.name,v]));
  // Independently created groups may have the same name and different IDs.
  // Match those as a conflict during import without rewriting either ID.
  const existing=new Set(base?.groups.map(g=>g.id));
  const localNew=new Map(local.groups.filter(g=>!existing.has(g.id)).map(g=>[g.name,g.id]));
  const byID=(list?:FleetGroup[])=>new Map(list?.map(v=>[existing.has(v.id)?v.id:localNew.get(v.name)??v.id,v]));
  const data:Bundle={
    profiles:Object.fromEntries(merge('站点',new Map(Object.entries(base?.profiles??{})),new Map(Object.entries(local.profiles)),new Map(Object.entries(remote.profiles)),p=>p.alias)),
    views:[...merge('视图',byName(base?.views),byName(local.views),byName(remote.views)).values()],
    groups:[...merge('分组',byID(base?.groups),byID(local.groups),byID(remote.groups),g=>g.name).values()],
    rules:[...merge('规则',byName(base?.rules),byName(local.rules),byName(remote.rules)).values()],
  };
  return {data,conflicts,changes,skipped};
}
