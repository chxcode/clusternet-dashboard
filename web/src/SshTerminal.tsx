import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import { LogOut, Terminal as TerminalIcon, X } from 'lucide-react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { apiPath } from './basePath';
import { confirmLogin } from './session';
import './sshTerminal.css';

type Live = { user: string; hostKey: string; via: string; idleMinutes?: number; terminal: Terminal; fit: FitAddon };
type ServerMessage = {
  type?: string; node?: string; user?: string; hostKey?: string; via?: string; idleSeconds?: number;
  code?: string; reason?: string; message?: string; exitCode?: number;
};

const inputChunk = 16 * 1024;
const theme = {
  background: '#11191d', foreground: '#e6eeeb', cursor: '#8bd9bc', cursorAccent: '#11191d', selectionBackground: '#3b5560',
};

export function terminalSocketUrl(location: Pick<Location, 'protocol' | 'host'> = window.location, endpoint: 'ssh' | 'kubectl' = 'ssh') {
  return (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + apiPath('/remote-diagnostics/' + endpoint);
}

function closedNotice(message: ServerMessage) {
  if (message.reason === 'exit') {
    return '远端会话已结束' + (message.exitCode ? '（退出码 ' + message.exitCode + '）' : '') + '。';
  }
  return (message.message || '会话已结束。') + '请重新登录。';
}

// The login name of the last successful login in this page. Edge nodes of a
// fleet usually share one operations account. Nothing else is remembered.
let lastUser = '';

// One browser connection is one SSH session on one node. Leaving the node,
// logging out or closing the page closes the connection, which ends the shell.
export function SshTerminal({ clusterId, node, onClose }: { clusterId: string; node: string; onClose: () => void }) {
  const [defaultUser] = useState(lastUser);
  const [live, setLive] = useState<Live>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const socket = useRef<WebSocket | undefined>(undefined);
  const terminal = useRef<Terminal | undefined>(undefined);
  const generation = useRef(0);
  const screen = useRef<HTMLDivElement>(null);
  const passwordInput = useRef<HTMLInputElement>(null);

  // Invalidate every pending callback, close the connection and discard the
  // terminal with its scrollback, so no output of this node can reappear.
  function release() {
    generation.current++;
    const current = socket.current;
    socket.current = undefined;
    if (current && current.readyState <= WebSocket.OPEN) current.close(1000);
    terminal.current?.dispose();
    terminal.current = undefined;
  }

  function end(status: string, failure = '') {
    release();
    setLive(undefined);
    setBusy(false);
    setNotice(status);
    setError(failure);
  }

  useEffect(() => {
    const leaving = () => end('会话已结束。');
    window.addEventListener('pagehide', leaving);
    return () => { window.removeEventListener('pagehide', leaving); release(); };
  }, []);

  useLayoutEffect(() => {
    const element = screen.current;
    if (!live || !element) return;
    live.terminal.open(element);
    const fit = () => { try { live.fit.fit(); } catch { /* Not laid out yet. */ } };
    fit();
    live.terminal.focus();
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(fit);
    observer?.observe(element);
    window.addEventListener('resize', fit);
    return () => { observer?.disconnect(); window.removeEventListener('resize', fit); };
  }, [live]);

  function authenticate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (socket.current) return;
    const form = new FormData(event.currentTarget);
    const username = String(form.get('username') || '').trim();
    const password = String(form.get('password') || '');
    // The password is sent once in the login frame. Nothing else keeps it.
    if (passwordInput.current) passwordInput.current.value = '';
    if (!username || !password) return;

    const current = ++generation.current;
    let connection: WebSocket;
    try {
      connection = new WebSocket(terminalSocketUrl());
    } catch {
      setError('无法建立终端连接。');
      return;
    }
    connection.binaryType = 'arraybuffer';
    socket.current = connection;
    setBusy(true); setError(''); setNotice('');
    let opened = false;
    const active = () => current === generation.current;
    const send = (data: string | Uint8Array<ArrayBuffer>) => {
      if (active() && connection.readyState === WebSocket.OPEN) connection.send(data);
    };

    connection.onopen = () => send(JSON.stringify({ type: 'login', clusterId, node, username, password, cols: 80, rows: 24 }));
    connection.onmessage = (event: MessageEvent<string | ArrayBuffer>) => {
      if (!active()) return;
      if (typeof event.data !== 'string') {
        terminal.current?.write(new Uint8Array(event.data));
        return;
      }
      let message: ServerMessage;
      try { message = JSON.parse(event.data) as ServerMessage; } catch { return; }
      if (message.type === 'error') {
        end('', message.message || '登录失败，请重试。');
      } else if (message.type === 'closed') {
        end(closedNotice(message));
        if (message.reason === 'signedout') confirmLogin();
      } else if (message.type === 'ready' && !opened) {
        if (message.node !== node || message.user !== username) {
          end('', '返回的会话与所选节点不符，已断开。');
          return;
        }
        opened = true;
        const created = new Terminal({
          cursorBlink: true, fontSize: 13, scrollback: 3000, theme,
          fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
        });
        const fit = new FitAddon();
        created.loadAddon(fit);
        const encoder = new TextEncoder();
        const type = (bytes: Uint8Array<ArrayBuffer>) => {
          for (let offset = 0; offset < bytes.length; offset += inputChunk) send(bytes.subarray(offset, offset + inputChunk));
        };
        created.onData(data => type(encoder.encode(data)));
        created.onBinary(data => type(Uint8Array.from(data, char => char.charCodeAt(0))));
        created.onResize(size => send(JSON.stringify({ type: 'resize', cols: size.cols, rows: size.rows })));
        terminal.current = created;
        lastUser = username;
        setBusy(false);
        setLive({
          user: username, hostKey: message.hostKey || '', via: message.via || '', terminal: created, fit,
          idleMinutes: message.idleSeconds ? Math.round(message.idleSeconds / 60) : undefined,
        });
      }
    };
    // Reached only when the server sent no outcome before the connection ended.
    connection.onclose = () => {
      if (!active()) return;
      if (opened) end('与看台的连接已断开，会话已结束。请重新登录。');
      else {
        end('', '无法建立终端连接。请确认已登录看台或已通过认证网关访问，并且网关允许 WebSocket。');
        confirmLogin();
      }
    };
  }

  return <section className="inventory-panel ssh-terminal" aria-label="SSH 网页终端">
    <header className="inventory-heading ssh-terminal-heading">
      <div className="ssh-terminal-title"><TerminalIcon size={17} aria-hidden="true" /><h2>网页终端</h2></div>
      <button className="text-button" type="button" aria-label="关闭终端" onClick={onClose}><X size={16} aria-hidden="true" /></button>
    </header>
    <div className="ssh-terminal-content">
      <div className="ssh-terminal-scope"><span>节点 <strong>{node}</strong></span>
        {live && <><span>登录账号 <strong>{live.user}</strong></span>
          {live.via && <span>转发 Pod <code>{live.via}</code></span>}
          {live.hostKey && <span>主机密钥指纹 <code>{live.hostKey}</code></span>}</>}
      </div>
      {error && <p className="ssh-terminal-error" role="alert">{error}</p>}
      {notice && <p className="ssh-terminal-note" role="status" aria-label="终端状态">{notice}</p>}
      {live ? <>
        <div ref={screen} className="ssh-terminal-screen" data-testid="ssh-terminal-screen" />
        <div className="ssh-terminal-actions">
          <button type="button" className="text-button ssh-terminal-logout" onClick={() => end('已退出登录。')}>
            <LogOut size={14} aria-hidden="true" />退出登录</button>
          {live.idleMinutes && <span className="ssh-terminal-note">{live.idleMinutes} 分钟没有键盘输入，会话自动过期。</span>}
        </div>
      </> : <>
        <p className="ssh-terminal-note" id="ssh-terminal-hint">使用该节点的 SSH 账号登录。连接经父集群转发到节点的 SSH 端口，密码只用于本次登录，不会保存。</p>
        <form className="ssh-terminal-login" onSubmit={authenticate} autoComplete="off" aria-describedby="ssh-terminal-hint">
          <label>用户名<input name="username" autoComplete="off" autoCapitalize="none" spellCheck={false}
            defaultValue={defaultUser} autoFocus={!defaultUser} maxLength={64} pattern="[A-Za-z0-9_][A-Za-z0-9_.\-]*" required /></label>
          <label>密码<input ref={passwordInput} name="password" type="password" autoComplete="off" autoFocus={!!defaultUser} maxLength={256} required /></label>
          <button className="ssh-terminal-submit" type="submit" disabled={busy}>{busy ? '正在登录…' : '登录'}</button>
        </form>
      </>}
    </div>
  </section>;
}
