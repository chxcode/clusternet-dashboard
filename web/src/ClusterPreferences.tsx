import { useEffect, useState } from 'react';
import { Bookmark, Star, Trash2 } from 'lucide-react';
import { getBasePath } from './basePath';
import type { ClusterFilterValue } from './ClusterFilters';

type Profile = { alias:string; note:string; favorite:boolean };
type View = { name:string; filter:ClusterFilterValue };
type Saved = { profiles:Record<string,Profile>; views:View[] };
const empty: Profile = { alias:'', note:'', favorite:false };
const blank: Saved = { profiles:{}, views:[] };
const localWarning = '仅保存在本机浏览器，同一浏览器的其他使用者可能访问。请勿填写凭证或敏感信息。';
const failure = '浏览器存储不可用或数据格式异常，本次修改没有保存。';

function read(key: string): Saved {
  const raw = localStorage.getItem(key);
  if (!raw) return blank;
  const value: Saved = JSON.parse(raw);
  if (!value.profiles || typeof value.profiles !== 'object' || Array.isArray(value.profiles) ||
      !Object.values(value.profiles).every(p => typeof p?.alias === 'string' && typeof p.note === 'string' && typeof p.favorite === 'boolean') ||
      !Array.isArray(value.views) || !value.views.every(v => typeof v?.name === 'string' &&
        typeof v.filter?.app === 'string' && typeof v.filter.labelQuery === 'string' &&
        ['online','offline','unknown','attention','all'].includes(v.filter.status) &&
        (v.filter.favorites === undefined || typeof v.filter.favorites === 'boolean'))) {
    throw new Error(failure);
  }
  return value;
}

function load(key: string) {
  try { return { key, value:read(key) }; } catch { return { key, value:blank }; }
}

export function useClusterPreferences(scope: string) {
  const key = 'clusternet.site.v1.' + JSON.stringify([getBasePath(), scope]);
  const [snapshot, setSnapshot] = useState(() => load(key));
  const data = snapshot.key === key ? snapshot.value : blank;
  useEffect(() => {
    function refresh() { setSnapshot(load(key)); }
    refresh();
    window.addEventListener('storage', refresh);
    return () => window.removeEventListener('storage', refresh);
  }, [key]);

  // Start with the last saved value so an edit does not overwrite unrelated sites from another tab.
  function update(change: (saved: Saved) => Saved) {
    try {
      const value = change(read(key));
      localStorage.setItem(key, JSON.stringify(value));
      setSnapshot({ key, value });
      return true;
    } catch { return false; }
  }
  return {
    key,
    profile: (uid?:string) => uid ? data.profiles['uid:' + uid] ?? empty : empty,
    views: data.views,
    saveProfile(uid:string, profile:Profile) {
      return update(saved => {
        const profiles = { ...saved.profiles };
        if (!profile.alias && !profile.note && !profile.favorite) delete profiles['uid:' + uid];
        else profiles['uid:' + uid] = profile;
        return { ...saved, profiles };
      });
    },
    addView(view:View) {
      return update(saved => ({ ...saved, views: [...saved.views, view] }));
    },
    removeView(name:string) {
      return update(saved => ({ ...saved, views:saved.views.filter(v => v.name !== name) }));
    },
  };
}

export type ClusterPreferences = ReturnType<typeof useClusterPreferences>;

export function SiteNotes({ uid, preferences }: { uid:string; preferences:ClusterPreferences }) {
  const saved = preferences.profile(uid);
  const [draft, setDraft] = useState(saved);
  const [notice, setNotice] = useState('');
  const dirty = draft.note !== saved.note || draft.favorite !== saved.favorite || draft.alias !== saved.alias;
  return <details className="cw-local">
    <summary><span>站点备注</span>{saved.note && <small>已备注</small>}</summary>
    <form onChange={() => setNotice('')} onSubmit={event => {
      event.preventDefault();
      const profile = { alias:draft.alias.trim(), note:draft.note.trim(), favorite:draft.favorite };
      const success = preferences.saveProfile(uid, profile);
      if (success) setDraft(profile);
      setNotice(success ? '已保存到本机' : failure);
    }}>
      <p>{localWarning} 别名与备注不会修改集群标签。</p>
      <label>站点别名<input maxLength={60} value={draft.alias} autoComplete="off"
        onChange={e => setDraft({ ...draft, alias:e.target.value })}/></label>
      <label>业务备注<textarea rows={2} maxLength={500} value={draft.note}
        onChange={e => setDraft({ ...draft, note:e.target.value })}/></label>
      <label className="cw-favorite"><input type="checkbox" checked={draft.favorite}
        onChange={e => setDraft({ ...draft, favorite:e.target.checked })}/>收藏此集群</label>
      <button type="submit" disabled={!dirty}>保存到本机</button>
      {notice && <span role={notice === failure ? 'alert' : 'status'}>{notice}</span>}
    </form>
  </details>;
}

export function FilterViews({ preferences, value, onChange }: {
  preferences:ClusterPreferences; value:ClusterFilterValue; onChange:(next:ClusterFilterValue, resetScope?:boolean) => void;
}) {
  const [name, setName] = useState('');
  const [open, setOpen] = useState(false);
  const [error, setError] = useState('');
  return <>
    <button type="button" className="cw-show-stars" aria-pressed={!!value.favorites}
      onClick={() => onChange({ ...value, favorites:!value.favorites })}>
      <Star size={14} fill={value.favorites ? 'currentColor' : 'none'} />仅看收藏
    </button>
    <button type="button" className="cw-toggle-views" aria-expanded={open} onClick={() => setOpen(!open)}>
      <Bookmark size={14} />我的视图
    </button>
    {open && <div className="cw-views">
        <p>{localWarning} 视图仅保存搜索、状态、应用与收藏筛选，不影响调度。</p>
        {!!preferences.views.length && <ul>{preferences.views.map(view => <li key={view.name}>
          <button type="button" onClick={() => onChange(view.filter, true)}>{view.name}</button>
          <button type="button" aria-label={'删除视图 ' + view.name} onClick={() => setError(preferences.removeView(view.name) ? '' : failure)}>
            <Trash2 size={14}/>
          </button>
        </li>)}</ul>}
        <form onSubmit={event => {
          event.preventDefault();
          if (preferences.views.some(v => v.name === name.trim())) { setError('视图名称已存在，请换一个名称。'); return; }
          if (!preferences.addView({ name:name.trim(), filter:value })) { setError(failure); return; }
          setName('');
          setError('');
        }}>
          <input aria-label="视图名称" placeholder="视图名称" maxLength={40} value={name} onChange={e => setName(e.target.value)} />
          <button type="submit" disabled={!name.trim()}>保存当前筛选</button>
        </form>
        {error && <p role="alert">{error}</p>}
    </div>}
  </>;
}
