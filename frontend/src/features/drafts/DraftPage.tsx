import { useEffect, useRef, useState } from 'react';
import { Link, useBlocker, useNavigate, useParams } from 'react-router-dom';
import { CitationCard, ErrorNote, Field, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatDate } from '../../lib/format';
import type { Draft, DraftContent, FactCheck, Verdict } from '../../types';

export default function DraftPage() {
  const id = Number(useParams().id);
  const { currentData: draft, error, refetch } = api.useDraftQuery(id);
  if (error) return <ErrorNote error={error} onRetry={() => void refetch()} />;
  if (!draft) return <Loading label="Loading draft" />;
  return (
    <>
      <PageTitle aside={<Link to={`/stories/${draft.story_id}`} className="link text-sm">Back to the story</Link>}>
        Draft version {draft.version} ({draft.language})
      </PageTitle>
      <div className="grid gap-6 lg:grid-cols-[1fr_20rem]">
        <Editor key={draft.id} draft={draft} />
        <div className="space-y-6">
          <VersionList draft={draft} />
          <section>
            <h2 className="mb-2 font-semibold">Sources</h2>
            <ul className="space-y-2">{draft.body.sources.map((s) => <CitationCard key={s.id} citation={s} prefix="source" />)}</ul>
          </section>
        </div>
      </div>
    </>
  );
}

const contentOf = ({ headlines, brief, meta_title, meta_description, keywords }: DraftContent): DraftContent =>
  ({ headlines, brief, meta_title, meta_description, keywords });

const numbers = (s: string) => (s.match(/\d+/g) ?? []).map(Number);

function Editor({ draft }: { draft: Draft }) {
  const navigate = useNavigate();
  const [content, setContent] = useState(() => contentOf(draft.body));
  // Kept as text while typing. Parsing on every key would delete a trailing comma.
  const [cites, setCites] = useState(() => draft.body.brief.map((p) => p.citations.join(', ')));
  const [keywords, setKeywords] = useState(() => draft.body.keywords.join(', '));
  const [dirty, setDirty] = useState(false);
  const [save, saving] = api.useSaveDraftMutation();

  const saved = useRef(false); // A ref, because the redirect after saving runs before the next render.
  const blocker = useBlocker(({ currentLocation, nextLocation }) =>
    dirty && !saved.current && currentLocation.pathname !== nextLocation.pathname);
  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    if (window.confirm('Leave without saving your changes?')) blocker.proceed();
    else blocker.reset();
  }, [blocker]);
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [dirty]);

  const change = (patch: Partial<DraftContent>) => { setContent((c) => ({ ...c, ...patch })); setDirty(true); };
  const submit = async () => {
    const res = await save({ id: draft.id, content: {
      ...content,
      brief: content.brief.map((p, i) => ({ text: p.text, citations: numbers(cites[i] ?? '') })),
      keywords: keywords.split(',').map((k) => k.trim()).filter(Boolean),
    } });
    if (!res.data) return;
    saved.current = true;
    navigate(`/drafts/${res.data.id}`);
  };

  return (
    <div className="space-y-6">
      <form onSubmit={(e) => { e.preventDefault(); void submit(); }} className="card space-y-4" lang={draft.language}>
        {content.headlines.map((h, i) => (
          <Field key={i} label={i === 0 ? 'Headline' : `Alternative headline ${i}`}>
            <input required maxLength={200} value={h} className="field"
              onChange={(e) => change({ headlines: content.headlines.map((x, j) => (j === i ? e.target.value : x)) })} />
          </Field>
        ))}
        {content.brief.map((p, i) => (
          <div key={i} className="grid gap-2 sm:grid-cols-[1fr_7rem]">
            <Field label={`Paragraph ${i + 1}`}>
              <textarea required rows={3} value={p.text} className="field"
                onChange={(e) => change({ brief: content.brief.map((x, j) => (j === i ? { ...x, text: e.target.value } : x)) })} />
            </Field>
            <Field label="Source numbers">
              <input required value={cites[i] ?? ''} className="field"
                onChange={(e) => { setCites(cites.map((x, j) => (j === i ? e.target.value : x))); setDirty(true); }} />
            </Field>
          </div>
        ))}
        <Field label={`Search title (${content.meta_title.length} of 70)`}>
          <input required maxLength={70} value={content.meta_title} className="field" onChange={(e) => change({ meta_title: e.target.value })} />
        </Field>
        <Field label={`Search description (${content.meta_description.length} of 170)`}>
          <textarea required rows={2} maxLength={170} value={content.meta_description} className="field" onChange={(e) => change({ meta_description: e.target.value })} />
        </Field>
        <Field label="Keywords, separated by commas">
          <input required value={keywords} className="field" onChange={(e) => { setKeywords(e.target.value); setDirty(true); }} />
        </Field>
        {saving.error && <ErrorNote error={saving.error} />}
        <button className="btn-primary" disabled={!dirty || saving.isLoading}>{saving.isLoading ? 'Saving…' : 'Save as new version'}</button>
      </form>
      <FactCheckPanel draftId={draft.id} report={draft.fact_check} dirty={dirty} />
    </div>
  );
}

function VersionList({ draft }: { draft: Draft }) {
  const { data, error } = api.useDraftsQuery(draft.story_id);
  return (
    <section>
      <h2 className="mb-2 font-semibold">Versions</h2>
      {error && <ErrorNote error={error} />}
      <ul className="space-y-2 text-sm">
        {data?.data.filter((d) => d.language === draft.language).map((d) => (
          <li key={d.id}>
            {d.id === draft.id ? <strong>Version {d.version}</strong> : <Link to={`/drafts/${d.id}`} className="link">Version {d.version}</Link>}{' '}
            <span className="text-muted">{d.prompt_version === 'manual' ? 'edited' : 'generated'}, {formatDate(d.created_at)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

const verdicts: Record<Verdict, { label: string; icon: string; tone: string }> = {
  supported: { label: 'Supported', icon: '✓', tone: 'text-good' },
  contradicted: { label: 'Contradicted', icon: '✕', tone: 'text-bad' },
  not_found: { label: 'No source found', icon: '?', tone: 'text-bad' },
};

export function FactCheckPanel({ draftId, report, dirty }: { draftId: number; report: FactCheck | null; dirty: boolean }) {
  const [check, { isLoading, error }] = api.useFactCheckMutation();
  return (
    <section className="card space-y-4">
      <div className="flex items-center justify-between gap-3">
        <h2 className="font-semibold">Fact-check</h2>
        <button type="button" className="btn" disabled={isLoading || dirty} onClick={() => void check(draftId)}>
          {isLoading ? 'Checking claims…' : report ? 'Check again' : 'Check claims'}
        </button>
      </div>
      {dirty && <p className="text-sm text-muted">Save your changes to check them.</p>}
      {error && <ErrorNote error={error} />}
      {!report ? <p className="text-sm text-muted">This version has not been checked.</p> : (
        <>
          <p className="text-sm text-muted">Checked {formatDate(report.checked_at)}. Review every claim yourself before you publish.</p>
          <ul className="space-y-3">
            {report.claims.map((c, i) => {
              const v = verdicts[c.verdict];
              return (
                <li key={i} className="border-t border-line pt-3 text-sm">
                  <p className={`font-medium ${v.tone}`}><span aria-hidden="true">{v.icon}</span> {v.label}</p>
                  <p>{c.claim}</p>
                  <p className="text-muted">{c.explanation}</p>
                  {c.sources.map((s) => <a key={s.article_id} href={s.url} target="_blank" rel="noreferrer" className="link mr-3">{s.title}</a>)}
                </li>
              );
            })}
          </ul>
        </>
      )}
    </section>
  );
}
