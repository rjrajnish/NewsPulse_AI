import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { Empty, ErrorNote, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatDate, languages, plural } from '../../lib/format';
import type { StoryArticle } from '../../types';

export default function StoryPage() {
  const id = Number(useParams().id);
  const { data, error, isLoading, refetch } = api.useStoryQuery(id);
  if (isLoading) return <Loading label="Loading story" />;
  if (error || !data) return <ErrorNote error={error} onRetry={() => void refetch()} />;
  return (
    <>
      <PageTitle aside={<DraftButton storyId={id} />}>{data.title}</PageTitle>
      <p className="mb-6 text-muted">{plural(data.article_count, 'article')}, first seen {formatDate(data.first_seen_at)}</p>
      <div className="grid gap-6 lg:grid-cols-[1fr_18rem]">
        <ArticleTimeline articles={data.articles} />
        <div className="space-y-6"><SourceList articles={data.articles} /><DraftList storyId={id} /></div>
      </div>
    </>
  );
}

function DraftButton({ storyId }: { storyId: number }) {
  const navigate = useNavigate();
  const [language, setLanguage] = useState('en');
  const [create, { isLoading, error }] = api.useCreateDraftMutation();
  const start = async () => {
    const res = await create({ storyId, language });
    if (res.data) navigate(`/drafts/${res.data.id}`);
  };
  return (
    <div className="space-y-2">
      <div className="flex gap-2">
        <select aria-label="Draft language" className="field" value={language} onChange={(e) => setLanguage(e.target.value)}>
          {languages.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
        </select>
        <button type="button" className="btn-primary whitespace-nowrap" disabled={isLoading} onClick={() => void start()}>
          {isLoading ? 'Writing draft…' : 'Write a draft'}
        </button>
      </div>
      {error && <ErrorNote error={error} />}
    </div>
  );
}

function ArticleTimeline({ articles }: { articles: StoryArticle[] }) {
  if (articles.length === 0) return <Empty>No articles are ready yet.</Empty>;
  return (
    <ol className="space-y-5 border-l border-line pl-5">
      {articles.map((a) => (
        <li key={a.id}>
          <p className="text-sm text-muted"><time dateTime={a.published_at}>{formatDate(a.published_at)}</time>, {a.source_name}</p>
          <a href={a.url} target="_blank" rel="noreferrer" className="link font-medium">{a.title}</a>
          <p className="mt-1 text-sm whitespace-pre-line" lang={a.language}>{a.excerpt}{a.excerpt.length >= 300 && '…'}</p>
        </li>
      ))}
    </ol>
  );
}

function SourceList({ articles }: { articles: StoryArticle[] }) {
  const counts = new Map<string, number>();
  for (const a of articles) counts.set(a.source_name, (counts.get(a.source_name) ?? 0) + 1);
  return (
    <section>
      <h2 className="mb-2 font-semibold">Sources</h2>
      <ul className="text-sm">
        {[...counts].map(([name, n]) => <li key={name} className="flex justify-between border-b border-line py-2"><span>{name}</span><span className="text-muted">{n}</span></li>)}
      </ul>
    </section>
  );
}

function DraftList({ storyId }: { storyId: number }) {
  const { data, error } = api.useDraftsQuery(storyId);
  if (error) return <ErrorNote error={error} />;
  if (!data?.data.length) return null;
  return (
    <section>
      <h2 className="mb-2 font-semibold">Drafts</h2>
      <ul className="space-y-2 text-sm">
        {data.data.map((d) => (
          <li key={d.id}><Link to={`/drafts/${d.id}`} className="link">Version {d.version} ({d.language})</Link>{' '}
            <span className="text-muted">{formatDate(d.created_at)}</span></li>
        ))}
      </ul>
    </section>
  );
}
