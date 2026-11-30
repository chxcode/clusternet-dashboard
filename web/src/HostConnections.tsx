import { useCallback, useRef, useState } from 'react';
import { ArrowLeft, ExternalLink, Server, Terminal } from 'lucide-react';
import { CopyButton } from './CopyButton';
import { DemoSshTerminal, isLocalTerminalDemo } from './DemoSshTerminal';
import { clusterListHref, readHostConnections, type HostConnection } from './remoteDiagnosticsApi';
import { useResource } from './useResource';
import { ClusterNodes } from './ClusterNodes';
import './hostConnections.css';

function sshDestination(node: HostConnection) {
  const host = node.sshHost;
  const port = node.sshPort ?? 22;
  // Only build a command from separate, literal arguments. This also protects
  // older clients if a gateway returns malformed connection data.
  if (!host || !/^[a-z0-9:][a-z0-9.:-]*$/i.test(host) ||
      (node.sshUser && !/^[a-z0-9_][a-z0-9_.-]*$/i.test(node.sshUser)) ||
      !Number.isInteger(port) || port < 1 || port > 65535) return;
  const login = node.sshUser ? node.sshUser + '@' : '';
  const authority = host.includes(':') ? '[' + host + ']' : host;
  return { command: 'ssh ' + (port === 22 ? '' : '-p ' + port + ' ') + login + host,
    href: 'ssh://' + login + authority + (port === 22 ? '' : ':' + port) };
}

function webDestination(value?: string) {
  if (!value || !/^https:\/\//i.test(value) || /[\\\s]/.test(value)) return;
  try {
    const url = new URL(value);
    if (url.hostname && !url.username && !url.password && !url.search && !url.hash) return url;
  } catch { /* Ignore malformed destinations. */ }
}

function HostRow({ node, onTerminal }: { node: HostConnection; onTerminal?: (button: HTMLButtonElement) => void }) {
  const ssh = sshDestination(node);
  const portal = webDestination(node.webUrl);
  return <li className="host-row">
    <div className="host-name"><Server size={17} aria-hidden="true" /><strong>{node.name}</strong></div>
    <div className="host-destinations">
      {ssh && <div className="host-destination">
        <div className="host-command"><code>{ssh.command}</code><CopyButton label={'复制 ' + node.name + ' 的 SSH 命令'} value={ssh.command} /></div>
        <a className="inventory-link" aria-label={'用 SSH 客户端连接 ' + node.name} href={ssh.href} referrerPolicy="no-referrer">
          <Terminal size={14} aria-hidden="true" />打开 SSH 客户端</a>
      </div>}
      {portal && <div className="host-destination"><small>{portal.host}</small>
        <a className="inventory-link" href={portal.href} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer"
          aria-label={'在运维门户打开 ' + node.name}>打开运维门户<ExternalLink size={13} aria-hidden="true" /></a>
      </div>}
      {onTerminal && <button className="text-button host-terminal-button" type="button" aria-label={'打开 ' + node.name + ' 的模拟网页终端'}
        onClick={event => onTerminal(event.currentTarget)}><Terminal size={14} aria-hidden="true" />网页终端（模拟）</button>}
      {!ssh && !portal && !onTerminal && <span className="remote-muted">没有有效的连接地址。</span>}
    </div>
  </li>;
}

function HostDirectory({ clusterId, hosts }: { clusterId: string; hosts: HostConnection[] }) {
  const [selected, setSelected] = useState<string>();
  const trigger = useRef<HTMLButtonElement>(null);
  const local = isLocalTerminalDemo();
  const terminal = local && hosts.find(node => node.demoTerminal === true && node.name === selected);
  return <>
    <ul className="host-list">{hosts.map(node => <HostRow key={node.name} node={node}
      onTerminal={local && node.demoTerminal === true ? button => { trigger.current = button; setSelected(node.name); } : undefined} />)}</ul>
    {hosts.some(node => sshDestination(node) || webDestination(node.webUrl)) &&
      <p className="remote-note">SSH 使用本机客户端和已有登录凭据。通过运维门户连接时，请使用门户账号登录。</p>}
    {terminal && <DemoSshTerminal key={terminal.name} clusterId={clusterId} node={terminal.name}
      onClose={() => { setSelected(undefined); trigger.current?.focus(); }} />}
  </>;
}

// The directory an administrator registered: SSH client and bastion links.
function RegisteredHosts({ clusterId, revision }: { clusterId: string; revision: number }) {
  const [retry, setRetry] = useState(0);
  const load = useCallback((signal: AbortSignal) => readHostConnections(clusterId, signal), [clusterId]);
  const result = useResource(load, true, revision + retry);
  return <section className="inventory-panel" aria-label="主机连接">
    <header className="inventory-heading"><div><h2>授权节点</h2><code className="host-cluster-id">{clusterId}</code></div>
      {result.data && !result.loading && !result.error && <span>{result.data.hosts.length} 个节点</span>}
    </header>
    {result.loading ? <p className="remote-note" role="status">正在读取可连接的节点…</p> :
      result.error ? <p className="remote-note remote-error" role="alert">{result.error}{' '}
        <button className="text-button" type="button" onClick={() => setRetry(n => n + 1)}>重试</button></p> :
      !result.data?.hosts.length ? <p className="remote-note">当前账号没有可连接的节点。</p> :
        <HostDirectory key={clusterId} clusterId={clusterId} hosts={result.data.hosts} />}
  </section>;
}

// nodeTerminal lists the child's own nodes and opens web terminals on them
// through the parent cluster. directory shows the registered links.
export function HostConnections({ clusterId, revision = 0, directory = true, nodeTerminal = false }: {
  clusterId: string; revision?: number; directory?: boolean; nodeTerminal?: boolean;
}) {
  return <div className="remote-diagnostics host-connections">
    <a className="inventory-link remote-back" href={clusterListHref()}><ArrowLeft size={14} aria-hidden="true" />返回子集群列表</a>
    {nodeTerminal && <ClusterNodes key={clusterId} clusterId={clusterId} revision={revision} />}
    {directory && <RegisteredHosts clusterId={clusterId} revision={revision} />}
  </div>;
}
