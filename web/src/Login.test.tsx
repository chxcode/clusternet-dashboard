import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import App from './App';

vi.mock('@xterm/xterm', () => ({
  // The terminal emulator is not under test here.
  Terminal: class { loadAddon() {} open() {} focus() {} write() {} onData() {} onBinary() {} onResize() {} dispose() {} },
}));
vi.mock('@xterm/addon-fit', () => ({ FitAddon: class { fit() { /* unused */ } } }));

const password = 'correct horse battery';
const json = (value: unknown) => new Response(JSON.stringify(value));
const loginRequired = () => new Response('请先登录', { status: 401, headers: { 'X-Dashboard-Login': 'required' } });

// A dashboard behind the login: its API answers a visitor only after a POST
// of the right credentials, until that visitor signs out or the login ends.
function dashboard() {
  const state = { signedIn: false, logins: [] as string[], logoutFails: false, calls: [] as string[] };
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    state.calls.push((init?.method || 'GET') + ' ' + path);
    if (path.endsWith('/login')) {
      state.logins.push(String(init?.body));
      const sent = JSON.parse(String(init?.body)) as { username: string; password: string };
      if (sent.username !== 'admin' || sent.password !== password) return new Response('账号或密码不正确', { status: 401 });
      state.signedIn = true;
      return new Response(null, { status: 204 });
    }
    if (path.endsWith('/logout')) {
      if (state.logoutFails) return new Response('', { status: 502 });
      state.signedIn = false;
      return new Response(null, { status: 204 });
    }
    if (!state.signedIn) return loginRequired();
    if (path.endsWith('/context')) return json({ name: 'hub-prod', configured: true, account: 'admin', childKubectl: 'readwrite' });
    if (path.endsWith('/clusters')) return json({ clusters: [{ name: 'edge-one', online: true }] });
    return json({});
  }));
  return state;
}

function fill(username: string, secret: string) {
  fireEvent.change(screen.getByLabelText('账号'), { target: { value: username } });
  fireEvent.change(screen.getByLabelText('密码'), { target: { value: secret } });
  fireEvent.click(screen.getByRole('button', { name: '登录' }));
}

beforeEach(() => window.history.replaceState({}, '', '/'));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  delete window.__CLUSTERNET_DASHBOARD_LOGIN__;
  window.history.replaceState({}, '', '/');
});

it('opens with the login form and loads the workspace only after signing in', async () => {
  window.__CLUSTERNET_DASHBOARD_LOGIN__ = 'required';
  const state = dashboard();
  render(<App />);
  expect(screen.getByRole('heading', { name: '登录' })).toBeInTheDocument();
  expect(screen.getByLabelText('密码')).toHaveAttribute('type', 'password');
  expect(screen.getByLabelText('密码')).toHaveAttribute('autocomplete', 'current-password');
  expect(screen.queryByRole('navigation')).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: '登录' })).toBeDisabled();
  // Nothing is asked of the API before somebody signs in.
  expect(state.calls).toEqual([]);

  fill('admin', 'not the password');
  expect(await screen.findByRole('alert')).toHaveTextContent('账号或密码不正确');
  expect(screen.getByLabelText('账号')).toHaveValue('admin');
  expect(screen.getByLabelText('密码')).toHaveValue('');
  expect(screen.queryByRole('navigation')).not.toBeInTheDocument();

  fill('admin', password);
  expect(await screen.findByText('hub-prod')).toBeInTheDocument();
  expect(await screen.findByRole('navigation', { name: '工作区导航' })).toBeInTheDocument();
  expect(screen.queryByRole('heading', { name: '登录' })).not.toBeInTheDocument();
  expect(state.logins).toEqual([
    JSON.stringify({ username: 'admin', password: 'not the password' }), JSON.stringify({ username: 'admin', password }),
  ]);
  expect(state.calls.filter(call => call.includes('/login'))).toEqual(['POST /api/login', 'POST /api/login']);
  // The password stays nowhere on the page.
  expect(document.body.innerHTML).not.toContain(password);
  expect(JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage })).not.toContain(password);
});

it('shows the workspace at once to a visitor whose login is still good, and lets them sign out', async () => {
  const state = dashboard();
  state.signedIn = true;
  render(<App />);
  expect(await screen.findByText('hub-prod')).toBeInTheDocument();
  expect(screen.queryByRole('heading', { name: '登录' })).not.toBeInTheDocument();
  const leave = await screen.findByRole('button', { name: '退出登录' });
  expect(leave).toHaveAttribute('title', '退出登录（admin）');

  // A sign-out that did not reach the server leaves the session, and says so.
  state.logoutFails = true;
  fireEvent.click(leave);
  await waitFor(() => expect(leave).toHaveTextContent('退出失败，重试'));
  expect(screen.getByText('hub-prod')).toBeInTheDocument();

  state.logoutFails = false;
  fireEvent.click(leave);
  expect(await screen.findByRole('heading', { name: '登录' })).toBeInTheDocument();
  expect(screen.queryByText('hub-prod')).not.toBeInTheDocument();
  expect(state.signedIn).toBe(false);
  expect(state.calls.filter(call => call.includes('/logout'))).toEqual(['POST /api/logout', 'POST /api/logout']);
});

it('returns to the login form as soon as any request finds the login ended', async () => {
  const state = dashboard();
  state.signedIn = true;
  window.history.replaceState({}, '', '/clusters');
  render(<App />);
  expect(await screen.findByText('edge-one')).toBeInTheDocument();

  state.signedIn = false; // expired, or signed out in another tab
  fireEvent.click(screen.getByRole('button', { name: '刷新' }));
  expect(await screen.findByRole('heading', { name: '登录' })).toBeInTheDocument();
  expect(screen.queryByText('edge-one')).not.toBeInTheDocument();

  // Signing in again starts the workspace afresh, on the page it was on.
  fill('admin', password);
  expect(await screen.findByText('edge-one')).toBeInTheDocument();
  expect(window.location.pathname).toBe('/clusters');
});

it('keeps a 401 of the parent cluster apart from an ended login', async () => {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    if (String(input).endsWith('/context')) return json({ name: 'hub-prod', configured: true });
    return new Response('', { status: 401 });
  }));
  window.history.replaceState({}, '', '/clusters');
  render(<App />);
  expect(await screen.findByText(/集群身份验证失败/)).toBeInTheDocument();
  expect(screen.getByText('hub-prod')).toBeInTheDocument();
  expect(screen.queryByRole('heading', { name: '登录' })).not.toBeInTheDocument();
  // Without an account there is nothing to sign out of.
  expect(screen.queryByRole('button', { name: '退出登录' })).not.toBeInTheDocument();
});

it('explains a throttled login and a dashboard that cannot be reached', async () => {
  window.__CLUSTERNET_DASHBOARD_LOGIN__ = 'required';
  let answer: () => Promise<Response> = async () => new Response('', { status: 429, headers: { 'Retry-After': '431' } });
  vi.stubGlobal('fetch', vi.fn(() => answer()));
  render(<App />);
  fill('admin', password);
  expect(await screen.findByRole('alert')).toHaveTextContent('尝试次数过多，请在 8 分钟后再试。');

  answer = async () => { throw new TypeError('network'); };
  fill('admin', password);
  await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('无法连接看台'));
  expect(screen.getByRole('heading', { name: '登录' })).toBeInTheDocument();
});

it('asks the API why a command window could not open, and finds the login ended', async () => {
  class RefusedSocket {
    static readonly CONNECTING = 0;
    static readonly OPEN = 1;
    static readonly CLOSED = 3;
    static created: RefusedSocket[] = [];
    readyState = RefusedSocket.CONNECTING;
    binaryType = '';
    onopen?: () => void;
    onmessage?: (event: { data: string }) => void;
    onclose?: () => void;
    constructor(readonly url: string) { RefusedSocket.created.push(this); }
    send() { /* never opened */ }
    close() { this.readyState = RefusedSocket.CLOSED; }
  }
  vi.stubGlobal('WebSocket', RefusedSocket);
  const state = dashboard();
  state.signedIn = true;
  window.history.replaceState({}, '', '/clusters?view=kubectl&clusterId=11111111-2222-4333-8444-555555555555');
  render(<App />);
  await waitFor(() => expect(RefusedSocket.created).toHaveLength(1));
  expect(screen.queryByRole('heading', { name: '登录' })).not.toBeInTheDocument();

  // The login ended while the page was open: the handshake is refused.
  state.signedIn = false;
  act(() => { RefusedSocket.created[0].readyState = RefusedSocket.CLOSED; RefusedSocket.created[0].onclose?.(); });
  expect(await screen.findByRole('heading', { name: '登录' })).toBeInTheDocument();

  // A window that was open is told when its login ends, and the page follows.
  fill('admin', password);
  await waitFor(() => expect(RefusedSocket.created).toHaveLength(2));
  const open = RefusedSocket.created[1];
  act(() => { open.readyState = RefusedSocket.OPEN; open.onopen?.(); });
  act(() => open.onmessage?.({ data: JSON.stringify({ type: 'ready', cluster: 'edge-one', mode: 'readwrite' }) }));
  expect(await screen.findByText('可写')).toBeInTheDocument();
  state.signedIn = false;
  act(() => open.onmessage?.({ data: JSON.stringify({ type: 'closed', reason: 'signedout', message: '看台登录已退出或过期，会话已结束。' }) }));
  expect(await screen.findByRole('heading', { name: '登录' })).toBeInTheDocument();
});
