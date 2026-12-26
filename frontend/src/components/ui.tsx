import type { ReactNode } from 'react';
import Markdown from 'react-markdown';
import { errorMessage } from '../lib/api';
import { formatDate } from '../lib/format';
import type { Citation } from '../types';

export function Loading({ label = 'Loading' }: { label?: string }) {
  return <p role="status" className="py-8 text-center text-muted">{label}…</p>;
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="rounded-md border border-dashed border-line px-4 py-8 text-center text-muted">{children}</p>;
}

export function ErrorNote({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  return (
    <div role="alert" className="flex items-center justify-between gap-4 rounded-md border border-bad px-4 py-3 text-bad">
      <span>{typeof error === 'string' ? error : errorMessage(error)}</span>
      {onRetry && <button type="button" className="btn" onClick={onRetry}>Try again</button>}
    </div>
  );
}

export function PageTitle({ children, aside }: { children: ReactNode; aside?: ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
      <h1 className="text-2xl font-semibold text-balance">{children}</h1>
      {aside}
    </div>
  );
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return <label className="block text-sm"><span className="mb-1 block text-muted">{label}</span>{children}</label>;
}

/** LLM output as Markdown. Raw HTML is never rendered, and images are dropped so they cannot call out. */
export function AnswerText({ text, prefix }: { text: string; prefix: string }) {
  const linked = text.replace(/\[(\d+)\]/g, (_, n: string) => `[\\[${n}\\]](#${prefix}-${n})`);
  return (
    <div className="space-y-3 leading-relaxed [&_ol]:list-decimal [&_ol]:pl-5 [&_ul]:list-disc [&_ul]:pl-5">
      <Markdown disallowedElements={['img']} components={{ a: ({ href, children }) => <a href={href} className="link">{children}</a> }}>
        {linked}
      </Markdown>
    </div>
  );
}

export function CitationCard({ citation: c, prefix }: { citation: Citation; prefix: string }) {
  return (
    <li id={`${prefix}-${c.id}`} className="rounded border border-line px-3 py-2 text-sm target:border-accent">
      <span className="mr-1 text-muted">[{c.id}]</span>
      <a href={c.url} target="_blank" rel="noreferrer" className="link">{c.title}</a>
      <span className="block text-muted">{c.publisher}, {formatDate(c.published_at)}</span>
    </li>
  );
}
