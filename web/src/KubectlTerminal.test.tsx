import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import App from './App';
import { KubectlTerminal } from './KubectlTerminal';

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
  accept() { act(() => { this.readyState = FakeSocket.OPEN; this.onopen?.(); }); }
  control(message: Record<string, unknown>) { act(() => this.onmessage?.({ data: JSON.stringify(message) })); }
  output(text: string) { act(() => this.onmessage?.({ data: new TextEncoder().encode(text).buffer as ArrayBuffer })); }
  drop() { act(() => { this.readyState = FakeSocket.CLOSED; this.onclose?.(); }); }
  frames() { return this.sent.map(item => typeof item === 'string' ? JSON.parse(item) as Record<string, unknown> : new TextDecoder().decode(item)); }
}

const clusterId = '11111111-2222-4333-8444-555555555555';
const last = () => FakeSocket.created[FakeSocket.created.length - 1];

function json(body: unknown) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
}

beforeEach(() => {
  FakeSocket.created = [];
  emulator.FakeTerminal.created = [];
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  vi.stubGlobal('WebSocket', FakeSocket);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  delete window.__CLUSTERNET_DASHBOARD_BASE_PATH__;
  window.history.replaceState({}, '', '/');
});

// Opens the window and completes the handshake.
function open(mode = 'readwrite') {
  const view = render(<KubectlTerminal clusterId={clusterId} />);
  const socket = last();
  socket.accept();
  socket.control({ type: 'ready', cluster: 'edge-a', mode, idleSeconds: 900 });
  return { view, socket, terminal: emulator.FakeTerminal.created[emulator.FakeTerminal.created.length - 1] };
}

it('connects on its own, names the cluster and its access, and relays the terminal', () => {
  render(<KubectlTerminal clusterId={clusterId} />);
  const socket = last();
  expect(socket.url).toBe('ws://' + window.location.host + '/fleet/api/remote-diagnostics/kubectl');
  expect(screen.getByRole('status')).toHaveTextContent('正在通过父集群连接子集群');
  socket.accept();
  expect(socket.frames()).toEqual([{ type: 'start', clusterId, cols: 80, rows: 24 }]);
  socket.control({ type: 'ready', cluster: 'edge-a', mode: 'readwrite', idleSeconds: 900 });
  const panel = within(screen.getByRole('region', { name: 'kubectl 命令窗口' }));
  expect(panel.getByText('edge-a')).toBeInTheDocument();
  expect(panel.getByText('可写')).toBeInTheDocument();
  expect(panel.getByText('修改类命令执行前会要求确认')).toBeInTheDocument();
  const [terminal] = emulator.FakeTerminal.created;
  socket.output('edge-a rw $ ');
  terminal.type('kubectl get nodes\r');
  socket.output('kubectl get nodes\r\nNAME STATUS\r\n');
  expect(screen.getByTestId('kubectl-terminal-screen')).toHaveTextContent('edge-a rw $ kubectl get nodes NAME STATUS');
  terminal.resize(140, 40);
  expect(socket.frames().slice(1)).toEqual(['kubectl get nodes\r', { type: 'resize', cols: 140, rows: 40 }]);
});

it('says so when the window is read-only', () => {
  open('readonly');
  const panel = within(screen.getByRole('region', { name: 'kubectl 命令窗口' }));
  expect(panel.getByText('只读')).toBeInTheDocument();
  expect(panel.getByText('修改子集群的命令会被拒绝')).toBeInTheDocument();
  expect(panel.queryByText('可写')).not.toBeInTheDocument();
});

it('edits the document of a kubectl edit in the page and returns it only on save', () => {
  const { socket } = open();
  expect(screen.queryByRole('region', { name: '编辑资源' })).not.toBeInTheDocument();
  socket.control({ type: 'edit', id: 7, title: 'kubectl edit cm app -n infra', content: 'data:\n  mode: blue\n' });
  const editor = within(screen.getByRole('region', { name: '编辑资源' }));
  expect(editor.getByText('kubectl edit cm app -n infra')).toBeInTheDocument();
  const field = editor.getByRole('textbox', { name: '资源 YAML' }) as HTMLTextAreaElement;
  expect(field.value).toBe('data:\n  mode: blue\n');
  fireEvent.change(field, { target: { value: 'data:\n  mode: green\n' } });
  const before = socket.sent.length;
  fireEvent.click(editor.getByRole('button', { name: '保存并提交' }));
  expect(socket.frames().slice(before)).toEqual([{ type: 'edited', id: 7, content: 'data:\n  mode: green\n' }]);
  expect(screen.queryByRole('region', { name: '编辑资源' })).not.toBeInTheDocument();

  // Cancelling returns nothing of what was typed.
  socket.control({ type: 'edit', id: 8, title: 'kubectl edit cm app', content: 'data: {}\n' });
  fireEvent.change(screen.getByRole('textbox', { name: '资源 YAML' }), { target: { value: 'data:\n  discarded: "yes"\n' } });
  fireEvent.click(screen.getByRole('button', { name: '取消' }));
  expect(socket.frames().slice(before + 1)).toEqual([{ type: 'edit-cancel', id: 8 }]);
  expect(screen.queryByRole('region', { name: '编辑资源' })).not.toBeInTheDocument();
  expect(JSON.stringify(socket.frames())).not.toContain('discarded');
});

it('shows why a window could not open and reconnects on request', () => {
  render(<KubectlTerminal clusterId={clusterId} />);
  const refused = last();
  refused.accept();
  refused.control({ type: 'error', code: 'unavailable', message: '子集群当前上报为离线。' });
  expect(screen.getByRole('alert')).toHaveTextContent('子集群当前上报为离线');
  expect(emulator.FakeTerminal.created).toHaveLength(0);
  fireEvent.click(screen.getByRole('button', { name: '重新连接' }));
  expect(FakeSocket.created).toHaveLength(2);
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();

  // Whatever the abandoned connection still delivers belongs to nobody.
  const current = last();
  current.accept();
  current.control({ type: 'ready', cluster: 'edge-a', mode: 'readonly' });
  refused.control({ type: 'ready', cluster: 'another-cluster', mode: 'readwrite' });
  refused.control({ type: 'edit', id: 3, title: 'kubectl edit from a dead session', content: 'x' });
  refused.control({ type: 'closed', reason: 'exit' });
  refused.drop();
  expect(emulator.FakeTerminal.created).toHaveLength(1);
  expect(screen.getByTestId('kubectl-terminal-screen')).toBeInTheDocument();
  expect(screen.getByText('只读')).toBeInTheDocument();
  expect(screen.queryByText('another-cluster')).not.toBeInTheDocument();
  expect(screen.queryByRole('region', { name: '编辑资源' })).not.toBeInTheDocument();
  expect(screen.queryByRole('status', { name: '命令窗口状态' })).not.toBeInTheDocument();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();

  current.drop();
  fireEvent.click(screen.getByRole('button', { name: '重新连接' }));
  last().drop();
  expect(screen.getByRole('alert')).toHaveTextContent('无法打开命令窗口');
});

it('clears the terminal when the session ends and when the page is left', () => {
  let session = open();
  session.socket.output('secret output');
  session.socket.control({ type: 'edit', id: 1, title: 'kubectl edit secret db', content: 'data:\n  password: aHVudGVyMg==\n' });
  session.socket.control({ type: 'closed', reason: 'idle', message: '会话长时间没有操作，已过期。' });
  expect(screen.getByRole('status', { name: '命令窗口状态' })).toHaveTextContent('会话长时间没有操作，已过期。请重新连接。');
  expect(session.terminal.disposed).toBe(true);
  expect(document.body).not.toHaveTextContent('secret output');
  expect(document.body.innerHTML).not.toContain('aHVudGVyMg');
  const sent = session.socket.sent.length;
  session.terminal.type('kubectl get po\r');
  session.socket.output('late output');
  expect(session.socket.sent).toHaveLength(sent);
  expect(document.body).not.toHaveTextContent('late output');
  cleanup();

  session = open();
  session.socket.control({ type: 'closed', reason: 'exit' });
  expect(screen.getByRole('status', { name: '命令窗口状态' })).toHaveTextContent('已退出命令窗口');
  cleanup();

  session = open();
  session.socket.drop();
  expect(screen.getByRole('status', { name: '命令窗口状态' })).toHaveTextContent('连接已断开');
  cleanup();

  session = open();
  session.view.unmount();
  expect(session.socket.closedWith).toBe(1000);
  expect(session.terminal.disposed).toBe(true);
});

it('adds the kubectl command entry to the cluster list and opens the window from it', async () => {
  const cluster = { name: 'edge-a', namespace: 'clusternet-edge', clusterId, uid: 'uid-a', online: true, status: 'Online', labels: {} };
  window.history.replaceState({}, '', '/fleet/clusters');
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path === '/fleet/api/context') return json({ configured: true, name: 'parent', childKubectl: 'readwrite', remoteDiagnostics: true });
    if (path === '/fleet/api/clusters') return json({ clusters: [cluster] });
    throw new Error('Unexpected request: ' + path);
  }));
  const view = render(<App />);
  const entry = await screen.findByRole('link', { name: '在 edge-a 上运行 kubectl 命令' });
  expect(entry).toHaveTextContent('kubectl 命令');
  expect(entry).toHaveAttribute('href', '/fleet/clusters?view=kubectl&clusterId=' + clusterId);
  // The command window replaces the read-only query page.
  expect(screen.queryByRole('link', { name: 'edge-a 的 kubectl 命令窗口' })).not.toBeInTheDocument();
  expect(FakeSocket.created).toHaveLength(0);
  view.unmount();

  window.history.replaceState({}, '', '/fleet/clusters?view=kubectl&clusterId=' + clusterId);
  render(<App />);
  expect(await screen.findByRole('region', { name: 'kubectl 命令窗口' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: '子集群 kubectl 命令' })).toBeInTheDocument();
  expect(last().url).toContain('/fleet/api/remote-diagnostics/kubectl');
});

it('does not open a window in a workspace without the feature', async () => {
  window.history.replaceState({}, '', '/fleet/clusters?view=kubectl&clusterId=' + clusterId);
  vi.stubGlobal('fetch', vi.fn(async () => json({ configured: true, name: 'parent', childKubectl: '' })));
  render(<App />);
  expect(await screen.findByText('此工作区未启用 kubectl 命令窗口。')).toBeInTheDocument();
  expect(FakeSocket.created).toHaveLength(0);
});
