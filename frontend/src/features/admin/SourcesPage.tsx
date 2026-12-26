import { useState, type FormEvent } from 'react';
import { Empty, ErrorNote, Field, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatDate, languages } from '../../lib/format';
import type { Source } from '../../types';

const FLAG_AFTER = 5; // Same as ingest.FlagAfter in the backend.

export default function SourcesPage() {
  const { data, error, isLoading, refetch } = api.useSourcesQuery(undefined, { pollingInterval: 30_000 });
  const [editing, setEditing] = useState<Source | null>(null);
  return (
    <>
      <PageTitle>Sources</PageTitle>
      <SourceForm key={editing?.id ?? 'new'} source={editing} onClose={() => setEditing(null)} />
      {isLoading ? <Loading label="Loading sources" />
        : error ? <ErrorNote error={error} onRetry={() => void refetch()} />
        : !data?.data.length ? <Empty>No sources yet. Add the first feed above.</Empty>
        : <SourceTable sources={data.data} onEdit={setEditing} />}
    </>
  );
}

function SourceForm({ source, onClose }: { source: Source | null; onClose: () => void }) {
  const [add, adding] = api.useAddSourceMutation();
  const [edit, editing] = api.useEditSourceMutation();
  const error = adding.error ?? editing.error;
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = e.currentTarget;
    const f = new FormData(form);
    const input = {
      name: String(f.get('name')), feed_url: String(f.get('feed_url')), language: String(f.get('language')), poll_seconds: Number(f.get('poll_seconds')),
    };
    const res = source ? await edit({ id: source.id, ...input }) : await add(input);
    if (!res.data) return;
    if (source) onClose();
    else form.reset();
  };
  return (
    <form onSubmit={(e) => void submit(e)} className="card mb-6 space-y-3">
      <h2 className="font-semibold">{source ? `Edit ${source.name}` : 'Add a feed'}</h2>
      <div className="grid items-end gap-3 sm:grid-cols-[1fr_2fr_8rem_8rem_auto]">
        <Field label="Name"><input name="name" required maxLength={200} defaultValue={source?.name} className="field" /></Field>
        <Field label="Feed URL"><input name="feed_url" type="url" required defaultValue={source?.feed_url} className="field" /></Field>
        <Field label="Language">
          <select name="language" defaultValue={source?.language ?? 'en'} className="field">
            {languages.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
            {source && !languages.some(([c]) => c === source.language) && <option value={source.language}>{source.language}</option>}
          </select>
        </Field>
        <Field label="Poll (seconds)"><input name="poll_seconds" type="number" min={30} max={86400} required defaultValue={source?.poll_seconds ?? 120} className="field" /></Field>
        <div className="flex gap-2">
          <button className="btn-primary" disabled={adding.isLoading || editing.isLoading}>{source ? 'Save' : 'Add'}</button>
          {source && <button type="button" className="btn" onClick={onClose}>Cancel</button>}
        </div>
      </div>
      {error && <ErrorNote error={error} />}
    </form>
  );
}

function SourceTable({ sources, onEdit }: { sources: Source[]; onEdit: (s: Source) => void }) {
  const [edit, { error }] = api.useEditSourceMutation();
  return (
    <div className="overflow-x-auto">
      {error && <ErrorNote error={error} />}
      <table className="table">
        <thead><tr><th>Name</th><th>Feed</th><th>Status</th><th>Next fetch</th><th><span className="sr-only">Actions</span></th></tr></thead>
        <tbody>
          {sources.map((s) => (
            <tr key={s.id}>
              <td>{s.name} <span className="text-muted">({s.language})</span></td>
              <td className="max-w-xs truncate text-muted" title={s.feed_url}>{s.feed_url}</td>
              <td className={s.failure_count >= FLAG_AFTER ? 'text-bad' : ''}>
                {!s.is_active ? 'Off' : s.failure_count === 0 ? 'Working' : s.failure_count >= FLAG_AFTER
                  ? `⚠ Needs attention: ${s.failure_count} failures in a row` : `Retrying after ${s.failure_count} failed`}
              </td>
              <td className="text-muted">{s.is_active ? formatDate(s.next_fetch_at) : 'Not scheduled'}</td>
              <td className="whitespace-nowrap">
                <button type="button" className="btn mr-2" onClick={() => onEdit(s)}>Edit</button>
                <button type="button" className="btn" onClick={() => void edit({ id: s.id, is_active: !s.is_active })}>{s.is_active ? 'Turn off' : 'Turn on'}</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
