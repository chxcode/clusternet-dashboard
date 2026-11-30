import { useEffect, useRef, useState, type FormEvent } from 'react';
import { LogOut, Terminal, X } from 'lucide-react';
import { apiPath } from './basePath';
import './demoSshTerminal.css';

const demoUser = 'operator';
const demoPassword = 'demo-only';

export function isLocalTerminalDemo(hostname = window.location.hostname) {
  return ['localhost', '127.0.0.1', '[::1]'].includes(hostname);
}

type Login = { session: string; node: string; user: string; via: string };
type Entry = { command: string; output: string };

class DemoError extends Error {
  constructor(readonly status: number, message: string) { super(message); }
}

async function post<T>(action: 'login' | 'command' | 'logout', data: Record<string, string>): Promise<T> {
  if (!isLocalTerminalDemo()) throw new Error('仅可在本机模拟环境中使用。');
  const response = await fetch(apiPath('/demo-terminal/' + action), {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, credentials: 'same-origin',
    mode: 'same-origin', redirect: 'error', cache: 'no-store', keepalive: action === 'logout', body: JSON.stringify(data),
  });
  if (!response.ok) {
    const messages: Record<number, string> = { 400: '输入无效，请检查命令或节点。', 401: '模拟账号或密码错误。',
      403: '无权使用此会话。', 404: '模拟节点或会话不存在。', 410: '会话已结束，请重新登录。', 429: '请求过于频繁，请稍后重试。' };
    throw new DemoError(response.status, messages[response.status] || '模拟终端请求失败，请稍后重试。');
  }
  return response.json() as Promise<T>;
}

function endSession(session?: string) {
  if (session) void post('logout', { session }).catch(() => { /* Unreachable sessions expire on the mock server. */ });
}

export function DemoSshTerminal({ clusterId, node, onClose }: { clusterId: string; node: string; onClose: () => void }) {
  const [login, setLogin] = useState<Login>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const [entries, setEntries] = useState<Entry[]>([]);
  const session = useRef<string | undefined>(undefined);
  const generation = useRef(0);
  const pending = useRef(false);
  const transcript = useRef<HTMLDivElement>(null);
  const commandInput = useRef<HTMLInputElement>(null);
  const loginForm = useRef<HTMLFormElement>(null);

  // Invalidate replies after a node switch. If a login finishes after leaving
  // the node, release that new session as soon as its ID becomes available.
  function invalidate() {
    generation.current++;
    endSession(session.current);
    session.current = undefined;
    pending.current = false;
  }

  function reset(notice: string) {
    invalidate();
    loginForm.current?.reset();
    setLogin(undefined);
    setBusy(false);
    setEntries([]);
    setError('');
    setMessage(notice);
  }

  useEffect(() => {
    const leaving = () => reset('会话已结束。');
    window.addEventListener('pagehide', leaving);
    return () => { window.removeEventListener('pagehide', leaving); invalidate(); };
  }, []);

  useEffect(() => {
    const el = transcript.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [entries]);

  async function authenticate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending.current) return;
    pending.current = true;
    const form = new FormData(event.currentTarget);
    // Only fixture credentials reach the simulator, including negative cases.
    // An accidentally entered personal credential stays in the browser.
    const username = form.get('username') === demoUser ? demoUser : 'invalid-demo-user';
    const password = form.get('password') === demoPassword ? demoPassword : 'invalid-demo-password';
    event.currentTarget.reset();
    const current = generation.current;
    setBusy(true); setError(''); setMessage('');
    try {
      const result = await post<Login>('login', { clusterId, node, username, password });
      if (current !== generation.current) { endSession(result.session); return; }
      if (!result.session || result.node !== node || result.user !== demoUser || !result.via) {
        endSession(result.session);
        throw new Error('返回的会话与选定节点不符，请重试。');
      }
      session.current = result.session;
      setLogin(result);
    } catch (cause) {
      if (current === generation.current) setError(cause instanceof Error ? cause.message : '登录失败。');
    } finally {
      if (current === generation.current) { pending.current = false; setBusy(false); }
    }
  }

  async function execute(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending.current || !session.current) return;
    const command = String(new FormData(event.currentTarget).get('command') || '').trim();
    if (!command) return;
    event.currentTarget.reset();
    if (command === 'exit') { reset('已退出登录。'); return; }
    pending.current = true;
    const current = generation.current;
    setBusy(true); setError('');
    try {
      const result = await post<{ output: string }>('command', { session: session.current, command });
      if (current === generation.current) {
        setEntries(previous => [...previous.slice(-49), { command, output: result.output }]);
      }
    } catch (cause) {
      if (current !== generation.current) return;
      if (cause instanceof DemoError && [401, 403, 404, 410].includes(cause.status)) {
        reset('会话已结束，请重新登录。');
      } else {
        setError(cause instanceof Error ? cause.message : '读取命令结果失败。');
      }
    } finally {
      if (current === generation.current) {
        pending.current = false; setBusy(false); commandInput.current?.focus();
      }
    }
  }

  return <section className="inventory-panel demo-ssh" aria-label="模拟 SSH 终端">
    <header className="inventory-heading demo-ssh-heading">
      <div className="demo-ssh-title"><Terminal size={17} aria-hidden="true" /><h2>网页终端（模拟）</h2></div>
      <button className="text-button" type="button" aria-label="关闭终端" onClick={onClose}><X size={16} aria-hidden="true" /></button>
    </header>
    <div className="demo-ssh-content">
      <div className="demo-ssh-scope"><span>模拟节点 <strong>{node}</strong></span>
        {login && <><span>模拟转发 Pod <strong>{login.via}</strong></span><span>登录用户 <strong>{login.user}</strong></span></>}
      </div>
      {error && <p className="demo-ssh-error" role="alert">{error}</p>}
      {message && <p role="status" aria-label="终端状态" className="demo-ssh-note">{message}</p>}
      {login ? <>
        <div className="demo-ssh-console">
          <div ref={transcript} role="log" aria-label="命令记录" tabIndex={0} className="demo-ssh-transcript">
            {!entries.length && <p>输入 help 查看模拟节点支持的命令。</p>}
            {entries.map((entry, i) => <div className="demo-ssh-entry" key={i}>
              <b>{login.user}@{node} $ {entry.command}</b><pre>{entry.output}</pre>
            </div>)}
          </div>
          <form className="demo-ssh-command" onSubmit={execute}>
            <span aria-hidden="true">$</span><input name="command" aria-label="终端命令" ref={commandInput} autoFocus autoComplete="off"
              spellCheck={false} maxLength={128} placeholder="输入命令" readOnly={busy} required />
            <button className="demo-ssh-submit" type="submit" disabled={busy}>{busy ? '执行中…' : '执行'}</button>
          </form>
        </div>
        <button type="button" className="text-button demo-ssh-logout" onClick={() => reset('已退出登录。')}><LogOut size={14} aria-hidden="true" />退出登录</button>
      </> : <>
        <p className="demo-ssh-note" id="ssh-demo-account">本地演示账号 <code>{demoUser}</code>，密码 <code>{demoPassword}</code>。请只输入演示凭据。</p>
        <form ref={loginForm} className="demo-ssh-login" onSubmit={authenticate} autoComplete="off" aria-describedby="ssh-demo-account">
          <label>用户名<input name="username" autoFocus autoComplete="off" spellCheck={false} defaultValue={demoUser} maxLength={64} required /></label>
          <label>密码<input name="password" type="password" autoComplete="new-password" maxLength={128} required /></label>
          <button className="demo-ssh-submit" type="submit" disabled={busy}>{busy ? '正在登录…' : '登录'}</button>
        </form>
      </>}
    </div>
  </section>;
}
