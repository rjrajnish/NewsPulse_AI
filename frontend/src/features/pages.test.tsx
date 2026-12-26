import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ReactNode } from 'react';
import { Provider } from 'react-redux';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { makeStore } from '../app/store';
import { AnswerText } from '../components/ui';
import AskPage from './ask/AskPage';
import { LoginForm } from './auth/LoginPage';
import { FactCheckPanel } from './drafts/DraftPage';

// jsdom's fetch needs absolute URLs.
const RealRequest = globalThis.Request;
class LocalRequest extends RealRequest {
  constructor(input: RequestInfo | URL, init?: RequestInit) {
    super(typeof input === 'string' ? new URL(input, 'http://localhost') : input, init);
  }
}
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });

function mockFetch(handler: (path: string) => Response) {
  vi.stubGlobal('Request', LocalRequest);
  vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL) =>
    Promise.resolve(handler(new URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname))));
}
function show(ui: ReactNode) {
  const store = makeStore();
  render(<Provider store={store}><MemoryRouter>{ui}</MemoryRouter></Provider>);
  return store;
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

it('logs in, and shows the server message on failure', async () => {
  let ok = false;
  mockFetch(() => ok ? json({ access_token: 't', expires_in: 900, user: { id: 1, email: 'a@b.c', role: 'editor' } })
    : json({ error: { message: 'The email or password is wrong.' } }, 401));
  const store = show(<LoginForm />);
  await userEvent.type(screen.getByLabelText('Email'), 'a@b.c');
  await userEvent.type(screen.getByLabelText('Password'), 'secret');
  await userEvent.click(screen.getByRole('button', { name: 'Log in' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('The email or password is wrong.');
  ok = true;
  await userEvent.click(screen.getByRole('button', { name: 'Log in' }));
  await vi.waitFor(() => expect(store.getState().auth.token).toBe('t'));
});

it('streams an answer and links its citations', async () => {
  const sse = 'event: token\ndata: {"text":"It closed "}\n\nevent: token\ndata: {"text":"today [1]."}\n\n'
    + 'event: citations\ndata: [{"id":1,"article_id":9,"title":"Bridge story","url":"https://n.example/1","publisher":"N","published_at":"2026-12-01T00:00:00Z"}]\n\n'
    + 'event: done\ndata: {"conversation_id":4,"message_id":8}\n\n';
  mockFetch((path) => path.endsWith('/ask') ? new Response(sse) : json({ data: [] }));
  show(<AskPage />);
  await userEvent.type(screen.getByLabelText('Your question'), 'What closed?{Enter}');
  expect(await screen.findByText(/It closed today/)).toBeInTheDocument();
  expect(screen.getByRole('link', { name: '[1]' })).toHaveAttribute('href', '#cite-1-1');
  expect(screen.getByRole('link', { name: 'Bridge story' })).toHaveAttribute('href', 'https://n.example/1');
});

it('reports a stream that ends early', async () => {
  mockFetch((path) => path.endsWith('/ask') ? new Response('event: token\ndata: {"text":"Half"}\n\n') : json({ data: [] }));
  show(<AskPage />);
  await userEvent.type(screen.getByLabelText('Your question'), 'x{Enter}');
  expect(await screen.findByRole('alert')).toHaveTextContent('connection was lost');
});

it('never renders HTML, images or script links from the model', () => {
  const { container } = render(<AnswerText prefix="c" text={'<img src=x onerror=alert(1)> ![x](https://evil.example/p.png) [go](javascript:alert(1))'} />);
  expect(container.querySelector('img, script')).toBeNull();
  expect(screen.getByText('go').getAttribute('href') ?? '').not.toContain('javascript');
});

it('labels every fact-check verdict in words', () => {
  const claim = (verdict: 'supported' | 'contradicted' | 'not_found') => ({ claim: verdict, verdict, explanation: '', sources: [] });
  show(<FactCheckPanel draftId={1} dirty={false}
    report={{ checked_at: '2026-12-01T00:00:00Z', claims: [claim('supported'), claim('contradicted'), claim('not_found')] }} />);
  for (const label of [/✓ Supported/, /✕ Contradicted/, /\? No source found/]) expect(screen.getByText((_, el) => el?.tagName === 'P' && label.test(el.textContent ?? ''))).toBeInTheDocument();
});
