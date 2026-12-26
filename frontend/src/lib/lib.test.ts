import { afterEach, describe, expect, it, vi } from 'vitest';
import { alertActions, alertSlice } from '../app/slices';
import { fillDays, niceMax } from '../features/admin/UsageChart';
import { refreshSession } from './session';
import { SSEParser } from './sse';

describe('SSEParser', () => {
  const stream = 'event: token\ndata: {"text":"Hé [1]"}\n\nevent: done\r\ndata: {"a":1}\r\n\r\n: ping\n\n';
  it('gives the same events however the text is cut', () => {
    for (let size = 1; size <= stream.length; size++) {
      const parser = new SSEParser();
      const events = [];
      for (let i = 0; i < stream.length; i += size) events.push(...parser.push(stream.slice(i, i + size)));
      expect(events).toEqual([{ event: 'token', data: '{"text":"Hé [1]"}' }, { event: 'done', data: '{"a":1}' }]);
    }
  });
});

describe('refreshSession', () => {
  afterEach(() => vi.unstubAllGlobals());
  it('sends one request for simultaneous callers', async () => {
    const fetchMock = vi.fn(() => Promise.resolve(new Response('{}', { status: 401 })));
    vi.stubGlobal('fetch', fetchMock);
    expect(await Promise.all([refreshSession(), refreshSession()])).toEqual([null, null]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

it('merges alerts without duplicates, newest first', () => {
  const alert = (id: number) => ({ id, story_id: id, title: 't', score: 5 });
  let s = alertSlice.reducer(undefined, alertActions.received([alert(1), alert(2)]));
  s = alertSlice.reducer(s, alertActions.received([alert(2), alert(3)]));
  expect(s.items.map((a) => a.id)).toEqual([3, 2, 1]);
});

it('prepares chart data', () => {
  expect(fillDays(new Map([['2026-12-02', 3]]), '2026-12-01', '2026-12-03').map((d) => d.cost)).toEqual([0, 3, 0]);
  expect([0, 0.03, 7, 10].map(niceMax).map((n) => Number(n.toFixed(4)))).toEqual([1, 0.05, 10, 10]);
});
