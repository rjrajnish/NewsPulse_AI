import { useCallback, useEffect, useRef, useState } from 'react';
import { useStore } from 'react-redux';
import { signedIn, signedOutNow } from '../app/slices';
import { useAppDispatch, type RootState } from '../app/store';
import { refreshSession } from '../lib/session';
import { SSEParser } from '../lib/sse';
import type { Citation } from '../types';

export interface AskInput { question: string; conversationId: number | null; from: string; language: string }
export interface AskResult { text: string; citations: Citation[]; conversationId: number }

/** Streams an answer. EventSource cannot send a POST, so this reads the body with fetch. */
export function useAskStream(onDone: (r: AskResult) => void) {
  const store = useStore<RootState>();
  const dispatch = useAppDispatch();
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const controller = useRef<AbortController | null>(null);

  const cancel = useCallback(() => controller.current?.abort(), []);
  useEffect(() => cancel, [cancel]);

  const ask = useCallback(async (input: AskInput) => {
    controller.current?.abort();
    const ctl = new AbortController();
    controller.current = ctl;
    setText(''); setError(null); setBusy(true);
    const send = () => fetch('/api/v1/ask', {
      method: 'POST', signal: ctl.signal,
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${store.getState().auth.token ?? ''}` },
      body: JSON.stringify({
        conversation_id: input.conversationId, question: input.question,
        filters: { from: input.from, language: input.language, source_ids: [] },
      }),
    });
    try {
      let res = await send();
      if (res.status === 401) {
        const session = await refreshSession();
        if (!session) { dispatch(signedOutNow()); return; }
        dispatch(signedIn(session));
        res = await send();
      }
      if (!res.ok || !res.body) {
        const body = (await res.json().catch(() => null)) as { error?: { message?: string } } | null;
        throw new Error(body?.error?.message ?? 'The answer could not be created.');
      }
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      const parser = new SSEParser();
      let full = '';
      let citations: Citation[] = [];
      let finished = false;
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const ev of parser.push(value)) {
          if (ev.event === 'token') full += (JSON.parse(ev.data) as { text: string }).text;
          else if (ev.event === 'citations') citations = JSON.parse(ev.data) as Citation[];
          else if (ev.event === 'error') throw new Error((JSON.parse(ev.data) as { message: string }).message);
          else if (ev.event === 'done') {
            finished = true;
            onDone({ text: full, citations, conversationId: (JSON.parse(ev.data) as { conversation_id: number }).conversation_id });
          }
        }
        setText(full);
      }
      if (!finished) throw new Error('The connection was lost before the answer was complete.');
      setText('');
    } catch (e) {
      if (!ctl.signal.aborted) setError(e instanceof Error ? e.message : 'The answer could not be created.');
    } finally {
      if (controller.current === ctl) setBusy(false);
    }
  }, [dispatch, onDone, store]);

  return { text, busy, error, ask, cancel };
}
