import { useEffect, useState, type FormEvent } from 'react';
import { LogIn, Waypoints } from 'lucide-react';
import { signIn } from './session';
import { ThemeControls } from './ThemeControls';
import './login.css';

// The login form of a dashboard that requires signing in. The password goes
// to the server once and is kept nowhere on the page.
export function Login({ onDone }: { onDone: () => void }) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => { document.title = '登录 · Clusternet Dashboard'; }, []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !username || !password) return;
    setBusy(true);
    setError('');
    const problem = await signIn(username, password);
    setPassword('');
    setBusy(false);
    if (problem) setError(problem);
    else onDone();
  }

  return <main className="login-page">
    <div className="login-appearance"><ThemeControls /></div>
    <form className="login-card" onSubmit={submit} aria-labelledby="login-title">
      <div className="login-brand"><span className="brand-mark"><Waypoints size={21} strokeWidth={2.1} aria-hidden="true" /></span>
        <strong>Clusternet Dashboard</strong></div>
      <h1 id="login-title">登录</h1>
      <label>账号
        <input name="username" autoComplete="username" autoCapitalize="none" autoCorrect="off" spellCheck={false} autoFocus
          maxLength={64} value={username} onChange={event => setUsername(event.target.value)} />
      </label>
      <label>密码
        <input name="password" type="password" autoComplete="current-password" maxLength={256}
          value={password} onChange={event => setPassword(event.target.value)} />
      </label>
      {error && <p className="login-error" role="alert">{error}</p>}
      <button type="submit" disabled={busy || !username || !password}>
        <LogIn size={15} aria-hidden="true" />{busy ? '正在登录…' : '登录'}</button>
    </form>
  </main>;
}
