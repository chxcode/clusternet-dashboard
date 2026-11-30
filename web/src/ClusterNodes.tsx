import { lazy, Suspense, useCallback, useRef, useState } from 'react';
import { Server, Terminal } from 'lucide-react';
import { readClusterNodes } from './remoteDiagnosticsApi';
import { useResource } from './useResource';

// The terminal emulator is only downloaded when a web terminal is opened.
const SshTerminal = lazy(() => import('./SshTerminal').then(module => ({ default: module.SshTerminal })));

// The nodes of one child cluster, read through the parent. A node offers a
// web terminal when the dashboard found a host-network Pod on it to forward
// the SSH connection through. Otherwise the row says what the node lacks.
export function ClusterNodes({ clusterId, revision }: { clusterId: string; revision: number }) {
  const [retry, setRetry] = useState(0);
  const [selected, setSelected] = useState<string>();
  const trigger = useRef<HTMLButtonElement>(null);
  const load = useCallback((signal: AbortSignal) => readClusterNodes(clusterId, signal), [clusterId]);
  const result = useResource(load, true, revision + retry);
  const nodes = result.data?.nodes;
  // A refresh keeps an open terminal as long as its node is still listed.
  const open = nodes?.find(node => node.terminal && node.name === selected);
  return <section className="inventory-panel" aria-label="集群节点">
    <header className="inventory-heading"><div><h2>集群节点</h2><code className="host-cluster-id">{clusterId}</code></div>
      {nodes && !result.error && <span>{nodes.length} 个节点</span>}
    </header>
    {!nodes && result.loading && <p className="remote-note" role="status">正在通过父集群读取子集群的节点…</p>}
    {result.error && <p className="remote-note remote-error" role="alert">{result.error}{' '}
      <button className="text-button" type="button" onClick={() => setRetry(n => n + 1)}>重试</button></p>}
    {nodes && !nodes.length && <p className="remote-note">子集群没有上报节点。</p>}
    {!!nodes?.length && <>
      <ul className="host-list">{nodes.map(node => <li className="host-row" key={node.name}>
        <div className="host-name"><Server size={17} aria-hidden="true" /><strong>{node.name}</strong></div>
        <div className="host-destinations">
          <small className="remote-muted">{node.address ? node.address + ' · ' : ''}{node.ready ? '节点就绪' : '节点未就绪'}</small>
          {node.terminal
            ? <button className="text-button host-terminal-button" type="button" aria-label={'打开 ' + node.name + ' 的网页终端'}
              onClick={event => { trigger.current = event.currentTarget; setSelected(node.name); }}>
              <Terminal size={14} aria-hidden="true" />网页终端</button>
            : <span className="remote-muted host-terminal-reason">网页终端不可用：{node.reason || '节点上没有可用于转发的 Pod'}</span>}
        </div>
      </li>)}</ul>
      <p className="remote-note">网页终端通过 Clusternet 代理和节点上的主机网络 Pod 连到节点的 SSH 端口，用节点自己的 SSH 账号登录。</p>
    </>}
    {/* The key remounts the terminal on a node switch, which ends the previous session. */}
    {open && <Suspense fallback={<p className="remote-note" role="status">正在加载终端…</p>}>
      <SshTerminal key={open.name} clusterId={clusterId} node={open.name}
        onClose={() => { setSelected(undefined); trigger.current?.focus(); }} />
    </Suspense>}
  </section>;
}
