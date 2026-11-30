import { apiPath } from './basePath';

declare global {
  interface Window {
    __CLUSTERNET_DASHBOARD_LOGIN__?: string;
  }
}

const listeners = new Set<() => void>();

// The server marks the 401 of a missing or expired login with this header. A
// 401 that the parent cluster returned does not carry it.
const loginRequired = (response: Response) =>
  response.status === 401 && response.headers?.get?.('X-Dashboard-Login') === 'required';

// Every request to the dashboard API goes through here, so that a login that
// ended brings up the login form wherever the page happens to be.
export async function apiFetch(input: string, init?: RequestInit): Promise<Response> {
  const response = await (init ? fetch(input, init) : fetch(input));
  if (loginRequired(response)) listeners.forEach(notify => notify());
  return response;
}

export function onLoginRequired(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

// What the server said about this visitor when it served the page.
export const loginRequiredAtLoad = () => window.__CLUSTERNET_DASHBOARD_LOGIN__ === 'required';

// A WebSocket that fails to open does not say why. Asking the API tells an
// ended login apart from everything else.
export function confirmLogin() {
  void apiFetch(apiPath('/context')).catch(() => undefined);
}

// signIn returns '' on success, or what to tell the person at the form.
export async function signIn(username: string, password: string): Promise<string> {
  let response: Response;
  try {
    response = await fetch(apiPath('/login'), {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password }),
    });
  } catch {
    return '无法连接看台，请检查网络后重试。';
  }
  if (response.ok) return '';
  if (response.status === 401) return '账号或密码不正确。';
  if (response.status === 429) {
    const minutes = Math.ceil(Number(response.headers?.get?.('Retry-After')) / 60);
    return '尝试次数过多，请' + (minutes > 0 ? '在 ' + minutes + ' 分钟后' : '稍后') + '再试。';
  }
  if (response.status === 404) return '此看台没有启用登录。';
  return '登录失败（HTTP ' + response.status + '），请稍后重试。';
}

// signOut reports whether the server ended the session.
export async function signOut(): Promise<boolean> {
  try {
    const response = await fetch(apiPath('/logout'), { method: 'POST', credentials: 'same-origin' });
    return response.ok;
  } catch {
    return false;
  }
}
