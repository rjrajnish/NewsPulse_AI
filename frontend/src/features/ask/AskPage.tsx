import { useCallback, useState, type FormEvent, type KeyboardEvent } from 'react';
import { useAppDispatch } from '../../app/store';
import { AnswerText, CitationCard, Empty, ErrorNote, Field, Loading, PageTitle } from '../../components/ui';
import { useAskStream, type AskResult } from '../../hooks/useAskStream';
import { api } from '../../lib/api';
import { languages } from '../../lib/format';
import type { Citation } from '../../types';

interface Turn { role: 'user' | 'assistant'; content: string; citations: Citation[] }

export default function AskPage() {
  const dispatch = useAppDispatch();
  const conversations = api.useConversationsQuery();
  const [loadMessages, loading] = api.useLazyMessagesQuery();
  const [conversationId, setConversationId] = useState<number | null>(null);
  const [turns, setTurns] = useState<Turn[]>([]);
  const [question, setQuestion] = useState('');
  const [from, setFrom] = useState('');
  const [language, setLanguage] = useState('');

  const done = useCallback((r: AskResult) => {
    setTurns((t) => [...t, { role: 'assistant', content: r.text, citations: r.citations }]);
    setConversationId(r.conversationId);
    dispatch(api.util.invalidateTags(['Conversations']));
  }, [dispatch]);
  const stream = useAskStream(done);

  const open = async (id: number | null) => {
    stream.cancel();
    setConversationId(id);
    setTurns([]);
    if (id === null) return;
    const res = await loadMessages(id);
    if (res.data) setTurns(res.data.data);
  };
  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    const q = question.trim();
    if (!q || stream.busy) return;
    setTurns((t) => [...t, { role: 'user', content: q, citations: [] }]);
    setQuestion('');
    void stream.ask({ question: q, conversationId, from, language });
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); submit(); }
  };

  return (
    <div className="grid gap-6 lg:grid-cols-[14rem_1fr]">
      <aside aria-label="Conversations">
        <button type="button" className="btn mb-3 w-full" onClick={() => void open(null)}>New conversation</button>
        {conversations.error && <ErrorNote error={conversations.error} />}
        <ul className="max-h-48 space-y-1 overflow-y-auto text-sm lg:max-h-[70vh]">
          {conversations.data?.data.map((c) => (
            <li key={c.id}>
              <button type="button" onClick={() => void open(c.id)} aria-current={c.id === conversationId}
                className="w-full truncate rounded px-2 py-1 text-left text-muted hover:text-ink aria-[current=true]:text-accent">{c.title}</button>
            </li>
          ))}
        </ul>
      </aside>
      <section>
        <PageTitle>Ask the archive</PageTitle>
        <div className="space-y-5">
          {loading.isFetching && <Loading label="Loading conversation" />}
          {loading.error && <ErrorNote error={loading.error} />}
          {turns.length === 0 && !stream.busy && !loading.isFetching && <Empty>Ask about anything in the collected news. Every answer lists its sources.</Empty>}
          {turns.map((t, i) => t.role === 'user'
            ? <p key={i} className="ml-auto w-fit max-w-[85%] rounded-md bg-accent px-4 py-2 whitespace-pre-wrap text-on-accent">{t.content}</p>
            : (
              <article key={i} className="card space-y-3">
                <AnswerText text={t.content} prefix={`cite-${i}`} />
                {t.citations.length > 0 && (
                  <ul aria-label="Sources" className="grid gap-2 sm:grid-cols-2">
                    {t.citations.map((c) => <CitationCard key={c.id} citation={c} prefix={`cite-${i}`} />)}
                  </ul>
                )}
              </article>
            ))}
          {stream.busy && <article aria-busy="true" className="card">{stream.text ? <AnswerText text={stream.text} prefix="cite-live" /> : <Loading label="Reading sources" />}</article>}
          {stream.error && <ErrorNote error={stream.error} />}
        </div>
        <form onSubmit={submit} className="card mt-6 space-y-3">
          <Field label="Your question">
            <textarea rows={3} maxLength={2000} value={question} onChange={(e) => setQuestion(e.target.value)} onKeyDown={onKey} className="field" />
          </Field>
          <div className="flex flex-wrap items-end gap-3">
            <Field label="Published since"><input type="date" value={from} onChange={(e) => setFrom(e.target.value)} className="field" /></Field>
            <Field label="Source language">
              <select value={language} onChange={(e) => setLanguage(e.target.value)} className="field">
                <option value="">All</option>{languages.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
              </select>
            </Field>
            <div className="ml-auto">
              {stream.busy
                ? <button key="stop" type="button" className="btn" onClick={stream.cancel}>Stop</button>
                : <button key="ask" className="btn-primary" disabled={!question.trim()}>Ask</button>}
            </div>
          </div>
        </form>
      </section>
    </div>
  );
}
