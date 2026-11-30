import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import App from './App';
import { HostConnections } from './HostConnections';
import { terminalSocketUrl } from './SshTerminal';

// Stands in for the terminal emulator: records what the page writes to it and
// lets a test type on its keyboard.
const emulator = vi.hoisted(() => {
  class FakeTerminal {
    static created: FakeTerminal[] = [];
    written = '';
    disposed = false;
    element?: HTMLElement;
    private keyboard?: (data: string) => void;
    private resized?: (size: { cols: number; rows: number }) => void;
    constructor() { FakeTerminal.created.push(this); }
    loadAddon() { /* The fit addon is mocked below. */ }
    open(element: HTMLElement) { this.element = element; element.textContent = this.written; }
    focus() { /* No focus handling in the fake. */ }
    write(data: Uint8Array | string) {
      this.written += typeof data === 'string' ? data : new TextDecoder().decode(data);
      if (this.element) this.element.textContent = this.written;
    }
    onData(listener: (data: string) => void) { this.keyboard = listener; }
    onBinary() { /* Not exercised. */ }
    onResize(listener: (size: { cols: number; rows: number }) => void) { this.resized = listener; }
    dispose() { this.disposed = true; if (this.element) this.element.textContent = ''; }
    type(text: string) { this.keyboard?.(text); }
    resize(cols: number, rows: number) { this.resized?.({ cols, rows }); }
  }
  return { FakeTerminal };
});
vi.mock('@xterm/xterm', () => ({ Terminal: emulator.FakeTerminal }));
vi.mock('@xterm/addon-fit', () => ({ FitAddon: class { fit() { /* Layout is not simulated. */ } } }));

class FakeSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 3;
  static created: FakeSocket[] = [];
  readyState = FakeSocket.CONNECTING;
  binaryType = '';
  sent: (string | Uint8Array)[] = [];
  closedWith?: number;
  onopen?: () => void;
  onmessage?: (event: { data: string | ArrayBuffer }) => void;
  onclose?: () => void;
  constructor(readonly url: string) { FakeSocket.created.push(this); }
  send(data: string | Uint8Array) { this.sent.push(data); }
  close(code?: number) { this.readyState = FakeSocket.CLOSED; this.closedWith = code; }

  // What the dashboard backend does.
  accept() { act(() => { this.readyState = FakeSocket.OPEN; this.onopen?.(); }); }
  control(message: Record<string, unknown>) { act(() => this.onmessage?.({ data: JSON.stringify(message) })); }
  output(text: string) { act(() => this.onmessage?.({ data: new TextEncoder().encode(text).buffer as ArrayBuffer })); }
  drop() { act(() => { this.readyState = FakeSocket.CLOSED; this.onclose?.(); }); }
  frames() { return this.sent.map(item => typeof item === 'string' ? JSON.parse(item) as Record<string, unknown> : new TextDecoder().decode(item)); }
}

const needsPod = '该节点上没有可用于转发的 Pod。网页终端需要节点上有一个运行中、使用主机网络（hostNetwork: true）的 Pod';
const directory = { nodes: [
  { name: 'edge-a', address: '10.20.0.11', ready: true, terminal: true },
  { name: 'edge-b', address: '10.20.0.12', ready: true, terminal: true },
  { name: 'edge-c', address: '10.20.0.13', ready: false, terminal: false, reason: needsPod },
] };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function renderNodes() {
  return render(<HostConnections clusterId="cluster-a" directory={false} nodeTerminal />);
}

beforeEach(() => {
  FakeSocket.created = [];
  emulator.FakeTerminal.created = [];
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('fetch', vi.fn(async () => json(directory)));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  delete window.__CLUSTERNET_DASHBOARD_BASE_PATH__;
  window.history.replaceState({}, '', '/');
});

async function openNode(name: string) {
  fireEvent.click(await screen.findByRole('button', { name: '打开 ' + name + ' 的网页终端' }));
  return within(await screen.findByRole('region', { name: 'SSH 网页终端' }));
}

function submit(password: string, username = 'ubuntu') {
  fireEvent.change(screen.getByLabelText('用户名'), { target: { value: username } });
  fireEvent.change(screen.getByLabelText('密码'), { target: { value: password } });
  fireEvent.click(screen.getByRole('button', { name: '登录' }));
  return FakeSocket.created[FakeSocket.created.length - 1];
}

// Completes a login on the node whose form is showing.
function signIn(node: string, username = 'ubuntu') {
  const socket = submit('node-secret', username);
  socket.accept();
  socket.control({ type: 'ready', node, user: username, hostKey: 'SHA256:' + node, via: 'infra/nginx-' + node, idleSeconds: 900 });
  return { socket, terminal: emulator.FakeTerminal.created[emulator.FakeTerminal.created.length - 1] };
}

it('lists the nodes of the child, offers a terminal where one can be forwarded and says what the others need', async () => {
  renderNodes();
  expect(await screen.findByRole('button', { name: '打开 edge-a 的网页终端' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: '打开 edge-b 的网页终端' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: '打开 edge-c 的网页终端' })).not.toBeInTheDocument();
  expect(screen.getByText('网页终端不可用：' + needsPod)).toBeInTheDocument();
  expect(screen.getByText('10.20.0.11 · 节点就绪')).toBeInTheDocument();
  expect(screen.getByText('10.20.0.13 · 节点未就绪')).toBeInTheDocument();
  expect(within(screen.getByRole('region', { name: '集群节点' })).getByText('3 个节点')).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch).toHaveBeenCalledWith('/fleet/api/remote-diagnostics/nodes', expect.objectContaining({
    method: 'POST', body: JSON.stringify({ clusterId: 'cluster-a' }), cache: 'no-store',
  }));
  expect(screen.queryByRole('region', { name: '主机连接' })).not.toBeInTheDocument();
  expect(FakeSocket.created).toHaveLength(0);
});

it('shows why the nodes of a child cannot be read and retries', async () => {
  vi.mocked(fetch).mockResolvedValueOnce(json({ error: '子集群当前上报为离线' }, 503));
  renderNodes();
  expect(await screen.findByRole('alert')).toHaveTextContent('子集群当前上报为离线');
  expect(screen.queryByRole('button', { name: /网页终端/ })).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: '重试' }));
  expect(await screen.findByRole('button', { name: '打开 edge-a 的网页终端' })).toBeInTheDocument();
});

it('opens the node list from the cluster page when only node terminals are enabled', async () => {
  const clusterId = '11111111-2222-4333-8444-555555555555';
  window.history.replaceState({}, '', '/fleet/clusters?view=hosts&clusterId=' + clusterId);
  vi.mocked(fetch).mockImplementation(async input => {
    const path = String(input);
    if (path === '/fleet/api/context') return json({ configured: true, name: 'parent', nodeTerminal: true, hostConnections: false });
    if (path === '/fleet/api/remote-diagnostics/nodes') return json(directory);
    throw new Error('Unexpected request: ' + path);
  });
  render(<App />);
  expect(await screen.findByRole('button', { name: '打开 edge-a 的网页终端' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: '子集群主机连接' })).toBeInTheDocument();
});

it('logs in with one frame on a same-origin connection and relays the terminal in both directions', async () => {
  renderNodes();
  const panel = await openNode('edge-a');
  const socket = submit('node-secret');
  expect(socket.url).toBe('ws://' + window.location.host + '/fleet/api/remote-diagnostics/ssh');
  expect(socket.url).not.toContain('node-secret');
  expect(socket.binaryType).toBe('arraybuffer');
  expect(screen.getByLabelText('密码')).toHaveValue('');
  expect(screen.getByRole('button', { name: '正在登录…' })).toBeDisabled();
  expect(socket.sent).toHaveLength(0);
  socket.accept();
  expect(socket.frames()).toEqual([{ type: 'login', clusterId: 'cluster-a', node: 'edge-a', username: 'ubuntu', password: 'node-secret', cols: 80, rows: 24 }]);

  socket.control({ type: 'ready', node: 'edge-a', user: 'ubuntu', hostKey: 'SHA256:abc', via: 'infra/nginx-7xk', idleSeconds: 900 });
  expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();
  expect(panel.getByText('SHA256:abc')).toBeInTheDocument();
  expect(panel.getByText('infra/nginx-7xk')).toBeInTheDocument();
  expect(panel.getByText('15 分钟没有键盘输入，会话自动过期。')).toBeInTheDocument();
  const [terminal] = emulator.FakeTerminal.created;
  socket.output('ubuntu@edge-a:~$ ');
  terminal.type('hostname\r');
  socket.output('hostname\r\nedge-a\r\n');
  expect(screen.getByTestId('ssh-terminal-screen')).toHaveTextContent('ubuntu@edge-a:~$ hostname edge-a');
  terminal.resize(132, 43);
  expect(socket.frames().slice(1)).toEqual(['hostname\r', { type: 'resize', cols: 132, rows: 43 }]);
  expect(document.body.innerHTML).not.toContain('node-secret');
});

it('reports a rejected password without opening a terminal and retries on a new connection', async () => {
  renderNodes();
  await openNode('edge-a');
  const rejected = submit('wrong-guess');
  rejected.accept();
  rejected.control({ type: 'error', code: 'auth', message: '认证失败：用户名或密码不正确，或该账号需要其他登录方式。' });
  rejected.drop();
  expect(screen.getByRole('alert')).toHaveTextContent('认证失败');
  expect(emulator.FakeTerminal.created).toHaveLength(0);
  expect(screen.queryByTestId('ssh-terminal-screen')).not.toBeInTheDocument();
  expect(screen.getByLabelText('密码')).toHaveValue('');
  expect(screen.getByRole('button', { name: '登录' })).toBeEnabled();

  const { socket } = signIn('edge-a');
  expect(FakeSocket.created).toHaveLength(2);
  expect(socket).not.toBe(rejected);
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  expect(screen.getByTestId('ssh-terminal-screen')).toBeInTheDocument();
});

it('ends the session and clears the output of node A when node B is opened', async () => {
  renderNodes();
  await openNode('edge-a');
  const a = signIn('edge-a');
  a.socket.output('edge-a\r\n');
  expect(screen.getByTestId('ssh-terminal-screen')).toHaveTextContent('edge-a');

  const panel = await openNode('edge-b');
  expect(a.socket.closedWith).toBe(1000);
  expect(a.terminal.disposed).toBe(true);
  expect(screen.queryByTestId('ssh-terminal-screen')).not.toBeInTheDocument();
  expect(panel.getByText('edge-b')).toBeInTheDocument();
  expect(panel.queryByText('SHA256:edge-a')).not.toBeInTheDocument();
  // Only the login name of the last successful login is carried over.
  expect(screen.getByLabelText('用户名')).toHaveValue('ubuntu');
  expect(screen.getByLabelText('密码')).toHaveValue('');

  // Nothing that still arrives for A, and nothing typed for A, crosses over.
  const before = a.socket.sent.length;
  a.socket.output('late output of edge-a');
  a.socket.control({ type: 'ready', node: 'edge-a', user: 'ubuntu' });
  a.terminal.type('whoami\r');
  expect(a.socket.sent).toHaveLength(before);
  expect(emulator.FakeTerminal.created).toHaveLength(1);
  expect(document.body).not.toHaveTextContent('late output of edge-a');

  const b = signIn('edge-b', 'ops');
  expect(b.socket.frames()[0]).toMatchObject({ type: 'login', node: 'edge-b', username: 'ops' });
  b.socket.output('edge-b\r\n');
  expect(screen.getByTestId('ssh-terminal-screen')).toHaveTextContent(/^edge-b$/);
});

it('returns to the login form when the shell exits, the session expires, the connection drops or the operator logs out', async () => {
  renderNodes();
  await openNode('edge-a');
  const status = () => screen.getByRole('status', { name: '终端状态' });

  let session = signIn('edge-a');
  session.socket.control({ type: 'closed', reason: 'exit', exitCode: 0 });
  expect(status()).toHaveTextContent('远端会话已结束。');
  expect(session.terminal.disposed).toBe(true);
  expect(session.socket.closedWith).toBe(1000);
  const sent = session.socket.sent.length;
  session.terminal.type('hostname\r');
  expect(session.socket.sent).toHaveLength(sent);
  expect(screen.getByLabelText('密码')).toHaveValue('');

  session = signIn('edge-a');
  session.socket.output('secret output');
  session.socket.control({ type: 'closed', reason: 'idle', message: '会话长时间没有操作，已过期。' });
  expect(status()).toHaveTextContent('会话长时间没有操作，已过期。请重新登录。');
  expect(document.body).not.toHaveTextContent('secret output');

  session = signIn('edge-a');
  session.socket.drop();
  expect(status()).toHaveTextContent('与看台的连接已断开');
  expect(session.terminal.disposed).toBe(true);

  session = signIn('edge-a');
  fireEvent.click(screen.getByRole('button', { name: '退出登录' }));
  expect(status()).toHaveTextContent('已退出登录。');
  expect(session.socket.closedWith).toBe(1000);
  expect(session.terminal.disposed).toBe(true);
  expect(screen.queryByTestId('ssh-terminal-screen')).not.toBeInTheDocument();

  fireEvent.click(screen.getByRole('button', { name: '关闭终端' }));
  expect(screen.queryByRole('region', { name: 'SSH 网页终端' })).not.toBeInTheDocument();
});

it('never sends credentials for a node the operator already left and rejects a session for another node', async () => {
  renderNodes();
  await openNode('edge-a');
  const abandoned = submit('node-secret');
  await openNode('edge-b');
  expect(abandoned.closedWith).toBe(1000);
  abandoned.accept();
  expect(abandoned.sent).toHaveLength(0);

  const mismatched = submit('node-secret');
  mismatched.accept();
  mismatched.control({ type: 'ready', node: 'edge-a', user: 'ubuntu', hostKey: 'SHA256:other' });
  expect(screen.getByRole('alert')).toHaveTextContent('返回的会话与所选节点不符');
  expect(mismatched.closedWith).toBe(1000);
  expect(emulator.FakeTerminal.created).toHaveLength(0);

  const unreachable = submit('node-secret');
  unreachable.drop();
  expect(screen.getByRole('alert')).toHaveTextContent('无法建立终端连接');
});

it('uses a secure connection on an HTTPS page', () => {
  expect(terminalSocketUrl({ protocol: 'https:', host: 'fleet.example.org' })).toBe('wss://fleet.example.org/fleet/api/remote-diagnostics/ssh');
});
