import type { FormEvent } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Empty, ErrorNote, Field, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatDate, languages } from '../../lib/format';

const keys = ['q', 'from', 'to', 'language'] as const;

export default function SearchPage() {
  const [url, setUrl] = useSearchParams(); // The URL holds the search, so it can be shared and survives a reload.
  const args = { q: url.get('q') ?? '', from: url.get('from') ?? '', to: url.get('to') ?? '', language: url.get('language') ?? '' };
  const { currentData: data, error, isFetching, refetch } = api.useSearchQuery(args, { skip: !args.q });
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    setUrl(Object.fromEntries(keys.map((k) => [k, String(form.get(k) ?? '').trim()] as const).filter(([, v]) => v)));
  };
  return (
    <>
      <PageTitle>Search</PageTitle>
      <form key={url.toString()} role="search" onSubmit={submit} className="card mb-6 grid items-end gap-3 sm:grid-cols-[1fr_auto_auto_auto_auto]">
        <Field label="Words or a question"><input name="q" type="search" required maxLength={1000} defaultValue={args.q} className="field" /></Field>
        <Field label="From"><input name="from" type="date" defaultValue={args.from} className="field" /></Field>
        <Field label="To"><input name="to" type="date" defaultValue={args.to} className="field" /></Field>
        <Field label="Language">
          <select name="language" defaultValue={args.language} className="field">
            <option value="">All</option>{languages.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
          </select>
        </Field>
        <button className="btn-primary">Search</button>
      </form>
      {!args.q ? <Empty>Search every article by meaning and by keyword.</Empty>
        : isFetching ? <Loading label="Searching" />
        : error ? <ErrorNote error={error} onRetry={() => void refetch()} />
        : !data?.data.length ? <Empty>Nothing matched. Try other words or a wider date range.</Empty>
        : (
          <>
            {data.degraded && <p role="status" className="mb-4 text-sm text-muted">Search by meaning is down, so these are keyword matches only.</p>}
            <ol className="space-y-5">
              {data.data.map((h) => (
                <li key={h.article_id}>
                  <a href={h.url} target="_blank" rel="noreferrer" className="link font-medium">{h.title}</a>
                  <p className="text-sm text-muted">{h.publisher}, {formatDate(h.published_at)}</p>
                  <p className="mt-1 text-sm" lang={h.language}>{h.excerpt}</p>
                </li>
              ))}
            </ol>
          </>
        )}
    </>
  );
}
