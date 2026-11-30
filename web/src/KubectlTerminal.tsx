import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ArrowLeft, RotateCw, SquareTerminal } from 'lucide-react';
import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { clusterListHref } from './remoteDiagnosticsApi';
import { confirmLogin } from './session';
import { terminalSocketUrl } from './SshTerminal';
import { YamlEditor } from './YamlEditor';
import './sshTerminal.css';

type Live = { cluster: string; mode: string; idleMinutes?: number; terminal: Terminal; fit: FitAddon };
type Edit = { id: number; title: string };
type ServerMessage = {
  type?: string; cluster?: string; mode?: string; idleSeconds?: number; code?: string; reason?: string; message?: string;
  id?: number; title?: string; content?: string;
};

const inputChunk = 16 * 1024;
const theme = {
  background: '#11191d', foreground: '#e6eeeb', cursor: '#8bd9bc', cursorAccent: '#11191d', selectionBackground: '#3b5560',
};

// A command window for one child cluster. The server runs kubectl and decides
// what is allowed. This page is its terminal, and the editor of `kubectl edit`.
// One connection is one session: leaving the page ends whatever still runs.
export function KubectlTerminal({ clusterId }: { clusterId: string }) {
  const [live, setLive] = useState<Live>();
  const [attempt, setAttempt] = useState(0);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [edit, setEdit] = useState<Edit>();
  const [draft, setDraft] = useState('');
  const socket = useRef<WebSocket | undefined>(undefined);
  const terminal = useRef<Terminal | undefined>(undefined);
  const generation = useRef(0);
  const screen = useRef<HTMLDivElement>(null);
  const connected = !!live;
  const waiting = !live && !notice && !error;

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
    setEdit(undefined);
    setDraft('');
    setNotice(status);
    setError(failure);
  }

  useEffect(() => {
    const current = ++generation.current;
    const active = () => current === generation.current;
    let connection: WebSocket;
    try {
      connection = new WebSocket(terminalSocketUrl(window.location, 'kubectl'));
    } catch {
      setError('无法建立连接。');
      return;
    }
    connection.binaryType = 'arraybuffer';
    socket.current = connection;
    setNotice(''); setError('');
    let opened = false;
    const send = (data: string | Uint8Array<ArrayBuffer>) => {
      if (active() && connection.readyState === WebSocket.OPEN) connection.send(data);
    };
    connection.onopen = () => send(JSON.stringify({ type: 'start', clusterId, cols: 80, rows: 24 }));
    connection.onmessage = (event: MessageEvent<string | ArrayBuffer>) => {
      if (!active()) return;
      if (typeof event.data !== 'string') {
        terminal.current?.write(new Uint8Array(event.data));
        return;
      }
      let message: ServerMessage;
      try { message = JSON.parse(event.data) as ServerMessage; } catch { return; }
      if (message.type === 'error') {
        end('', message.message || '无法打开命令窗口，请重试。');
      } else if (message.type === 'closed') {
        end(message.reason === 'exit' ? '已退出命令窗口。' : (message.message || '会话已结束。') + '请重新连接。');
        if (message.reason === 'signedout') confirmLogin();
      } else if (message.type === 'edit' && opened && typeof message.id === 'number') {
        setEdit({ id: message.id, title: message.title || 'kubectl edit' });
        setDraft(message.content || '');
      } else if (message.type === 'ready' && !opened) {
        opened = true;
        const created = new Terminal({
          cursorBlink: true, fontSize: 13, scrollback: 5000, theme,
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
        setLive({
          cluster: message.cluster || '', mode: message.mode || 'readonly', terminal: created, fit,
          idleMinutes: message.idleSeconds ? Math.round(message.idleSeconds / 60) : undefined,
        });
      }
    };
    connection.onclose = () => {
      if (!active()) return;
      if (opened) end('与看台的连接已断开，命令窗口已关闭。请重新连接。');
      else {
        end('', '无法打开命令窗口。请确认看台已启用该功能，并且网关允许 WebSocket。');
        confirmLogin();
      }
    };
    const leaving = () => end('会话已结束。');
    window.addEventListener('pagehide', leaving);
    return () => { window.removeEventListener('pagehide', leaving); release(); };
  }, [clusterId, attempt]);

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

  // kubectl waits for this answer. An unanswered edit ends with the session.
  function answer(save: boolean) {
    const current = socket.current;
    if (edit && current?.readyState === WebSocket.OPEN) {
      current.send(JSON.stringify(save ? { type: 'edited', id: edit.id, content: draft } : { type: 'edit-cancel', id: edit.id }));
    }
    setEdit(undefined);
    setDraft('');
    terminal.current?.focus();
  }

  const writable = live?.mode === 'readwrite';
  return <div className="remote-diagnostics kubectl-window">
    <a className="inventory-link remote-back" href={clusterListHref()}><ArrowLeft size={14} aria-hidden="true" />返回子集群列表</a>
    <section className="inventory-panel ssh-terminal" aria-label="kubectl 命令窗口">
      <header className="inventory-heading ssh-terminal-heading">
        <div className="ssh-terminal-title"><SquareTerminal size={17} aria-hidden="true" /><h2>kubectl 命令</h2></div>
        {connected && <span className={'kubectl-mode' + (writable ? ' kubectl-mode-write' : '')}>{writable ? '可写' : '只读'}</span>}
      </header>
      <div className="ssh-terminal-content">
        <div className="ssh-terminal-scope">
          <span>子集群 <strong>{live?.cluster || clusterId}</strong></span>
          {live && <span>{writable ? '修改类命令执行前会要求确认' : '修改子集群的命令会被拒绝'}</span>}
        </div>
        {error && <p className="ssh-terminal-error" role="alert">{error}</p>}
        {notice && <p className="ssh-terminal-note" role="status" aria-label="命令窗口状态">{notice}</p>}
        {waiting && <p className="ssh-terminal-note" role="status">正在通过父集群连接子集群…</p>}
        {(error || notice) && <button type="button" className="text-button ssh-terminal-logout" onClick={() => setAttempt(n => n + 1)}>
          <RotateCw size={14} aria-hidden="true" />重新连接</button>}
        {live && <>
          <div ref={screen} className="ssh-terminal-screen" data-testid="kubectl-terminal-screen" />
          {edit && <section className="kubectl-edit" aria-label="编辑资源">
            <p className="ssh-terminal-note"><code>{edit.title}</code> 正在等待：修改下面的内容后保存，kubectl 会校验并提交；取消则不做任何修改。</p>
            <YamlEditor label="资源 YAML" value={draft} onChange={setDraft} />
            <div className="ssh-terminal-actions">
              <button type="button" className="ssh-terminal-submit" onClick={() => answer(true)}>保存并提交</button>
              <button type="button" className="text-button" onClick={() => answer(false)}>取消</button>
            </div>
          </section>}
          <p className="ssh-terminal-note">每行一条 kubectl 命令，输入 help 查看说明。
            {live.idleMinutes ? ` ${live.idleMinutes} 分钟没有键盘输入，会话自动结束。` : ''}</p>
        </>}
      </div>
    </section>
  </div>;
}
