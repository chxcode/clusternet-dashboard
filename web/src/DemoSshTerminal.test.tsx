import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { isLocalTerminalDemo } from './DemoSshTerminal';
import { HostConnections } from './HostConnections';

const directory = { hosts: [{ name: 'lab-node-a', demoTerminal: true }, { name: 'lab-node-b', demoTerminal: true },
  { name: 'regular-node', sshHost: 'regular.example.invalid' }] };
const loginA = { session: 'session-a', user: 'operator', node: 'lab-node-a', via: 'relay-sim-a' };

function json(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json' } });
}

function openDirectory() {
  window.__CLUSTERNET_DASHBOARD_BASE_PATH__ = '/fleet';
  const fetch = vi.fn().mockResolvedValueOnce(json(directory));
  vi.stubGlobal('fetch', fetch);
  render(<HostConnections clusterId="lab-a" />);
  return fetch;
}

async function selectNode(letter: 'a' | 'b') {
  fireEvent.click(await screen.findByRole('button', { name: '打开 lab-node-' + letter + ' 的模拟网页终端' }));
}

function login(password = 'demo-only') {
  fireEvent.change(screen.getByLabelText('密码'), { target: { value: password } });
  fireEvent.click(screen.getByRole('button', { name: '登录' }));
}

async function execute(command: string) {
  fireEvent.change(await screen.findByRole('textbox', { name: '终端命令' }), { target: { value: command } });
  fireEvent.click(screen.getByRole('button', { name: '执行' }));
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  delete window.__CLUSTERNET_DASHBOARD_BASE_PATH__;
});

it('only advertises demo nodes on an exact loopback hostname', async () => {
  for (const local of ['localhost', '127.0.0.1', '[::1]']) expect(isLocalTerminalDemo(local)).toBe(true);
  for (const other of ['localhost.example.org', '127.0.0.1.example.org', '10.0.0.5', '']) expect(isLocalTerminalDemo(other)).toBe(false);
  const fetch = openDirectory();
  await selectNode('a');
  expect(screen.queryByRole('button', { name: '打开 regular-node 的模拟网页终端' })).not.toBeInTheDocument();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it('only forwards demo credentials, clears the password and supports retry', async () => {
  const fetch = openDirectory().mockResolvedValueOnce(json({}, 401)).mockResolvedValueOnce(json(loginA));
  await selectNode('a');
  fireEvent.change(screen.getByLabelText('用户名'), { target: { value: 'some-other-user' } });
  login('personal-password');
  expect(await screen.findByRole('alert')).toHaveTextContent('模拟账号或密码错误');
  expect(screen.getByLabelText('密码')).toHaveValue('');
  expect(fetch).toHaveBeenNthCalledWith(2, '/fleet/api/demo-terminal/login', expect.objectContaining({
    method: 'POST', cache: 'no-store', mode: 'same-origin', redirect: 'error',
    body: JSON.stringify({ clusterId: 'lab-a', node: 'lab-node-a', username: 'invalid-demo-user', password: 'invalid-demo-password' }),
  }));
  login();
  await screen.findByText('relay-sim-a');
  expect(screen.queryByLabelText('密码')).not.toBeInTheDocument();
  expect(fetch).toHaveBeenNthCalledWith(3, '/fleet/api/demo-terminal/login', expect.objectContaining({
    body: JSON.stringify({ clusterId: 'lab-a', node: 'lab-node-a', username: 'operator', password: 'demo-only' }),
  }));
});

it('keeps a transcript for the active node and logs out before opening another node', async () => {
  const fetch = openDirectory().mockResolvedValueOnce(json(loginA))
    .mockResolvedValueOnce(json({ output: 'lab-node-a' })).mockResolvedValueOnce(json({ output: '/home/operator' }))
    .mockResolvedValueOnce(json({})).mockResolvedValueOnce(json({ ...loginA, node: 'lab-node-b', via: 'relay-sim-b', session: 'session-b' }))
    .mockResolvedValueOnce(json({}));
  await selectNode('a');
  login();
  await execute('hostname');
  const transcript = within(screen.getByRole('log', { name: '命令记录' }));
  await transcript.findByText('lab-node-a');
  await execute('pwd');
  await transcript.findByText('/home/operator');
  expect(transcript.getByText('operator@lab-node-a $ hostname')).toBeInTheDocument();
  expect(fetch).toHaveBeenNthCalledWith(4, '/fleet/api/demo-terminal/command', expect.objectContaining({
    body: JSON.stringify({ session: 'session-a', command: 'pwd' }),
  }));
  await selectNode('b');
  expect(screen.queryByRole('log')).not.toBeInTheDocument();
  expect(screen.queryByText('/home/operator')).not.toBeInTheDocument();
  expect(fetch).toHaveBeenNthCalledWith(5, '/fleet/api/demo-terminal/logout', expect.objectContaining({ body: '{"session":"session-a"}' }));
  login();
  await screen.findByText('relay-sim-b');
  await execute('exit');
  expect(await screen.findByRole('status', { name: '终端状态' })).toHaveTextContent('已退出登录');
  expect(fetch).toHaveBeenNthCalledWith(7, '/fleet/api/demo-terminal/logout', expect.objectContaining({ body: '{"session":"session-b"}' }));
});

it('returns an expired command session to the login form', async () => {
  openDirectory().mockResolvedValueOnce(json(loginA)).mockResolvedValueOnce(json({}, 410)).mockResolvedValueOnce(json({}));
  await selectNode('a');
  login();
  await execute('whoami');
  expect(await screen.findByRole('status', { name: '终端状态' })).toHaveTextContent('会话已结束，请重新登录');
  expect(screen.getByLabelText('密码')).toHaveValue('');
  expect(screen.queryByRole('log')).not.toBeInTheDocument();
});

it('cleans up a late successful login without showing it on the newly selected node', async () => {
  let respond!: (response: Response) => void;
  const fetch = openDirectory().mockReturnValueOnce(new Promise<Response>(resolve => { respond = resolve; }))
    .mockResolvedValueOnce(json({}));
  await selectNode('a');
  login();
  await selectNode('b');
  await act(async () => { respond(json(loginA)); });
  await waitFor(() => expect(fetch).toHaveBeenCalledWith('/fleet/api/demo-terminal/logout', expect.objectContaining({ body: '{"session":"session-a"}' })));
  expect(screen.queryByRole('log')).not.toBeInTheDocument();
  expect(within(screen.getByRole('region', { name: '模拟 SSH 终端' })).getByText('lab-node-b')).toBeInTheDocument();
});
