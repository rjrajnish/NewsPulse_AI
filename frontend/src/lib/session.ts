import type { Session } from '../types';

let running: Promise<Session | null> | null = null;

async function requestRefresh(): Promise<Session | null> {
  const res = await fetch('/api/v1/auth/refresh', { method: 'POST' });
  if (res.ok) return (await res.json()) as Session;
  if (res.status === 401) return null;
  throw new Error(`refresh failed with ${res.status}`);
}

/**
 * Rotates the session once, however many callers ask at the same time.
 * The lock makes tabs take turns, because each refresh token works only once.
 * Resolves to null when the user has to log in, and rejects on network or server errors.
 */
export function refreshSession(): Promise<Session | null> {
  if (running) return running;
  const start = async () => (navigator.locks ? await navigator.locks.request('newspulse-refresh', requestRefresh) : await requestRefresh());
  running = start().finally(() => { running = null; });
  return running;
}
