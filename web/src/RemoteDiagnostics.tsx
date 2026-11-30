import { useCallback, useState, type FormEvent, type KeyboardEvent } from 'react';
import { ArrowLeft, ChevronRight, Terminal } from 'lucide-react';
import { pathForPage } from './routing';
import { clusterListHref, readRemoteResult, readRemoteTarget, type RemoteEvent, type RemotePod, type RemoteResult, type RemoteSource, type RemoteTarget } from './remoteDiagnosticsApi';
import { useResource } from './useResource';
import './remoteDiagnostics.css';

function Events({ events }: { events: RemoteEvent[] }) {
  if (!events.length) return <p className="remote-muted">没有查到保留的事件。</p>;
  return <ul className="remote-events">{events.map((event, i) => <li key={i}>
    <div><strong className={event.type === 'Warning' ? 'remote-warning' : ''}>{event.reason || event.type}</strong>{' '}
      <small>{event.object}{event.count > 1 && ' × ' + event.count}</small></div>
    <p>{event.message}</p>{event.lastSeen && <time dateTime={event.lastSeen}>{new Date(event.lastSeen).toLocaleString('zh-CN')}</time>}
  </li>)}</ul>;
}

function PodTable({ pods, selected, onSelect }: { pods: RemotePod[]; selected?: string; onSelect?: (pod: RemotePod) => void }) {
  return <div className="inventory-table-scroll"><table className="inventory-table remote-pod-table" aria-label="Pod 查询结果">
    <thead><tr><th>Pod</th><th>阶段</th><th>就绪</th><th>重启</th></tr></thead>
    <tbody>{pods.map(pod => <tr key={pod.uid} className={selected === pod.uid ? 'remote-selected' : ''}>
      <td>{onSelect ? <button className="release-open" type="button" aria-pressed={selected === pod.uid}
        onClick={() => onSelect(pod)}>{pod.name}<ChevronRight size={13} aria-hidden="true" /></button> : pod.name}
        {pod.containers?.filter(c => c.reason).map(c => <small key={c.name}>{c.name} · {c.reason}</small>)}</td>
      <td>{pod.phase || '未知'}</td><td>{pod.ready}/{pod.total}</td><td>{pod.restarts}</td>
    </tr>)}</tbody>
  </table></div>;
}

function Output({ result }: { result: RemoteResult }) {
  return <>{result.kind === 'logs' ? (result.logs ? <pre className="remote-output" tabIndex={0} aria-label="日志输出">{result.logs}</pre> : <p className="remote-muted">没有返回日志内容。</p>)
    : result.kind === 'events' ? <Events events={result.events ?? []} />
    : result.pods?.length ? <PodTable pods={result.pods} /> : <p className="remote-muted">没有匹配的 Pod。</p>}
    {result.truncated && <p className="remote-muted">已达到本次读取上限，仅显示部分结果。</p>}</>;
}

function CommandPanel({ source, namespace, terminal = false }: { source: RemoteSource; namespace: string; terminal?: boolean }) {
  const [value, setValue] = useState('kubectl get pods');
  const [run, setRun] = useState<{ command: string }>();
  const [history, setHistory] = useState<string[]>([]);
  const [recall, setRecall] = useState<{ index: number; draft: string }>();
  const load = useCallback((signal: AbortSignal) =>
    readRemoteResult('command', { ...source, namespace, command: run!.command }, signal), [source, namespace, run]);
  const result = useResource(load, !!run, 0);
  function execute(event: FormEvent) {
    event.preventDefault();
    const command = value.trim();
    if (!command || (run && result.loading)) return;
    setRun({ command });
    setRecall(undefined);
    setHistory(previous => previous[previous.length - 1] === command ? previous : [...previous.slice(-19), command]);
  }
  function recallCommand(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || !history.length || !(event.key === 'ArrowUp' || event.key === 'ArrowDown')) return;
    if (!recall && event.key === 'ArrowDown') return;
    event.preventDefault();
    const draft = recall?.draft ?? value;
    const index = Math.max(0, (recall?.index ?? history.length) + (event.key === 'ArrowUp' ? -1 : 1));
    if (index >= history.length) {
      setValue(draft);
      setRecall(undefined);
    } else {
      setValue(history[index]);
      setRecall({ index, draft });
    }
  }
  return <section className={terminal ? "inventory-panel remote-command terminal-panel" : "inventory-panel remote-command"} aria-label="只读命令">
    <header className="inventory-heading"><h2><Terminal size={16} aria-hidden="true" /> 只读 kubectl</h2><span>命名空间 · {namespace}</span></header>
    <div className="remote-body">
      <form onSubmit={execute}><label htmlFor="remote-command">命令</label><div className="remote-command-line">
        <div className="remote-command-input">{terminal && <span aria-hidden="true">$</span>}
          <input id="remote-command" autoComplete="off" spellCheck={false} value={value} autoFocus={terminal}
            aria-describedby={terminal ? 'terminal-keys' : undefined} onKeyDown={recallCommand}
            onChange={e => { setValue(e.target.value); setRecall(undefined); }} />
        </div>
        <button type="submit" className="remote-primary" disabled={!value.trim() || (!!run && result.loading)}>执行</button>
      </div></form>
      {terminal && <small id="terminal-keys" className="terminal-keys">Enter 执行 · ↑ ↓ 调取本次命令</small>}
      <details open={terminal || undefined}><summary>支持的命令与范围</summary>
        <p>{'releaseUID' in source ? '命令查询当前命名空间内已授权的资源，包含其他发布的资源。' : '命令在当前选定的命名空间内执行。'}</p>
        <code>kubectl get pods [名称]</code><code>kubectl get events</code><code>kubectl logs POD -c 容器 --tail=200 [--previous]</code>
      </details>
      {run && <div className="remote-command-result" aria-label="命令结果">
        <div className="remote-result-heading"><strong>执行结果</strong><code>{run.command}</code>
          <button type="button" className="text-button" onClick={() => setRun(undefined)}>清除输出</button>
        </div>
        {result.loading && <p role="status">正在执行只读查询…</p>}
        {result.error && <p className="remote-error" role="alert">{result.error}</p>}
        {result.data && !result.error && <Output result={result.data} />}
      </div>}
    </div>
  </section>;
}

function PodDetail({ source, namespace, pod }: { source: RemoteSource; namespace: string; pod: RemotePod }) {
  const [container, setContainer] = useState(pod.containers?.[0]?.name ?? '');
  const [previous, setPrevious] = useState(false);
  const [logRun, setLogRun] = useState(0);
  const [eventRun, setEventRun] = useState(0);
  const loadEvents = useCallback((signal: AbortSignal) => readRemoteResult('events', {
    ...source, namespace, podName: pod.name, podUID: pod.uid,
  }, signal), [source, namespace, pod.name, pod.uid]);
  const loadLogs = useCallback((signal: AbortSignal) => readRemoteResult('logs', {
    ...source, namespace, podName: pod.name, podUID: pod.uid, container, previous,
  }, signal), [source, namespace, pod.name, pod.uid, container, previous]);
  const events = useResource(loadEvents, true, eventRun);
  const logs = useResource(loadLogs, logRun > 0, logRun);
  return <section className="remote-pod-detail" aria-label={'诊断 Pod ' + pod.name}>
    <h3>{pod.name}</h3>
    <div className="remote-section-title"><h4>Pod 事件</h4><button className="text-button" type="button" onClick={() => setEventRun(n => n + 1)} disabled={events.loading}>刷新事件</button></div>
    {events.loading && <p role="status">正在读取 Pod 事件…</p>}
    {events.error && <p className="remote-error" role="alert">{events.error}</p>}
    {events.data && !events.loading && !events.error && <Output result={events.data} />}
    <h4>容器日志</h4>
    <div className="remote-log-controls">
      <label>容器<select value={container} onChange={e => {setContainer(e.target.value); setLogRun(0);}}>
        {pod.containers?.map(c => <option key={c.name}>{c.name}</option>)}</select></label>
      <label>实例<select value={previous ? 'previous' : 'current'} onChange={e => {setPrevious(e.target.value === 'previous'); setLogRun(0);}}>
        <option value="current">当前实例</option><option value="previous">上一次退出的实例</option></select></label>
      <button className="remote-secondary" type="button" disabled={!container || (logRun > 0 && logs.loading)} onClick={() => setLogRun(n => n + 1)}>读取日志</button>
    </div>
    {logRun > 0 && <>{logs.loading && <p role="status">正在读取最近 200 行日志…</p>}
      {logs.error && <p className="remote-error" role="alert">{logs.error}</p>}
      {logs.data && !logs.error && !logs.loading && <Output result={logs.data} />}</>}
  </section>;
}

function DiagnosticsInNamespace({ source, target, namespace, refresh }: {
  source: RemoteSource; target: RemoteTarget; namespace: string; refresh: number;
}) {
  const [requestedPod, setPod] = useState('');
  const [retry, setRetry] = useState(0);
  const load = useCallback((signal: AbortSignal) => readRemoteResult('pods', { ...source, namespace }, signal), [source, namespace]);
  const result = useResource(load, true, refresh + retry);
  const pods = result.data?.pods ?? [];
  const selected = pods.find(pod => pod.uid === requestedPod) ?? (!requestedPod && pods.length === 1 ? pods[0] : undefined);
  const release = 'releaseUID' in source;
  return <>
    <section className="inventory-panel" aria-label={release ? '发布关联 Pod' : '命名空间 Pod'}>
      <header className="inventory-heading"><h2>{release ? '发布关联 Pod' : '命名空间 Pod'}</h2>
        <div className="remote-list-actions">
          {result.updatedAt && !result.error && !result.loading && <span>最近读取 <time dateTime={new Date(result.updatedAt).toISOString()}>{new Date(result.updatedAt).toLocaleTimeString('zh-CN', { hour12: false })}</time></span>}
          <button className="text-button" type="button" onClick={() => setRetry(n => n + 1)} disabled={result.loading}>刷新 Pod</button>
        </div></header>
      {release && target.releaseName && <p className="remote-selector">匹配标签 <code>app.kubernetes.io/instance={target.releaseName}</code></p>}
      {result.loading ? <p className="remote-note" role="status">正在读取子集群 Pod…</p> : result.error
        ? <p className="remote-note remote-error" role="alert">{result.error}</p>
        : !pods.length ? <p className="remote-note">{release ? '没有查到带此发布标签的 Pod。Pod 可能尚未创建、已经清理，或 Chart 未使用此标签。' : '当前命名空间没有 Pod。'}</p>
        : <><PodTable pods={pods} selected={selected?.uid} onSelect={pod => setPod(pod.uid)} />
          {result.data?.truncated && <p className="remote-note">Pod 数量超过单次读取上限，仅显示部分结果。</p>}
          {selected ? <PodDetail key={selected.uid} source={source} namespace={namespace} pod={selected} />
            : <p className="remote-note">选择 Pod 查看事件和容器日志。</p>}</>}
    </section>
  </>;
}

function TargetWorkspace({ source, target, refresh, terminal }: { source: RemoteSource; target: RemoteTarget; refresh: number; terminal: boolean }) {
  const [chosen, setChosen] = useState('');
  const namespaces = target.namespaces ?? [];
  const namespace = 'releaseUID' in source ? target.namespace : namespaces.includes(chosen) ? chosen : namespaces[0];
  return <>
    <div className="remote-scope"><div><span>目标子集群</span><strong>{target.clusterName || target.clusterId}</strong>
      {target.clusterName && <code>{target.clusterId}</code>}</div>
      {'releaseUID' in source && <div><span>Helm 发布</span><strong>{target.releaseName || '未提供'}</strong></div>}
      <div>{'releaseUID' in source ? <><span>目标命名空间</span><strong>{namespace || '未提供'}</strong></>
        : <label>目标命名空间<select value={namespace || ''} onChange={e => setChosen(e.target.value)}>
          {namespaces.map(ns => <option key={ns}>{ns}</option>)}</select></label>}</div>
    </div>
    {namespace ? <div key={namespace} className="remote-namespace">
      {!terminal && <DiagnosticsInNamespace source={source} target={target} namespace={namespace} refresh={refresh} />}
      <CommandPanel source={source} namespace={namespace} terminal={terminal} />
    </div>
      : <p className="workspace-message" role="status">没有可用于远程诊断的命名空间。</p>}
  </>;
}

export function RemoteDiagnostics({ source, revision, terminal = false }: { source: RemoteSource; revision: number; terminal?: boolean }) {
  const [retry, setRetry] = useState(0);
  const load = useCallback((signal: AbortSignal) => readRemoteTarget(source, signal), [source]);
  const result = useResource(load, true, revision + retry);
  const fromRelease = 'releaseUID' in source;
  const back = fromRelease ? pathForPage('releases') + '?' + new URLSearchParams({ name: source.releaseName, namespace: source.releaseNamespace }) : clusterListHref();
  return <div className="remote-diagnostics"><a className="inventory-link remote-back" href={back}><ArrowLeft size={14} aria-hidden="true" />
    {fromRelease ? '返回发布详情' : '返回子集群列表'}</a>
    {result.loading ? <p className="workspace-message" role="status">正在确认诊断目标…</p>
      : result.error ? <p className="workspace-message remote-error" role="alert">{result.error}
        <button type="button" className="text-button" onClick={() => setRetry(n => n + 1)}>重试</button></p>
      : result.data && <TargetWorkspace source={source} target={result.data} refresh={revision} terminal={terminal} />}
  </div>;
}
