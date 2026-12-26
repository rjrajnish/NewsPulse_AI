import { useWindowVirtualizer } from '@tanstack/react-virtual';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useAppSelector } from '../../app/store';
import { Empty, ErrorNote, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatDate, languages, plural } from '../../lib/format';
import type { Story } from '../../types';

export default function DashboardPage() {
  const [sort, setSort] = useState('trending');
  const [language, setLanguage] = useState('');
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_18rem]">
      <section>
        <PageTitle aside={
          <div className="flex gap-2 text-sm">
            <select aria-label="Sort" className="field w-auto!" value={sort} onChange={(e) => setSort(e.target.value)}>
              <option value="trending">Trending</option><option value="latest">Latest</option>
            </select>
            <select aria-label="Language" className="field w-auto!" value={language} onChange={(e) => setLanguage(e.target.value)}>
              <option value="">All languages</option>
              {languages.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
            </select>
          </div>}>
          Stories
        </PageTitle>
        <StoryList sort={sort} language={language} />
      </section>
      <TrendPanel />
    </div>
  );
}

function StoryList({ sort, language }: { sort: string; language: string }) {
  const { data, error, isLoading, isFetching, hasNextPage, fetchNextPage, refetch } =
    api.useStoriesInfiniteQuery({ sort, language }, { pollingInterval: 30_000, skipPollingIfUnfocused: true });
  // Scores change between page loads, so a story can move and appear on two pages.
  const stories = useMemo(() => [...new Map(data?.pages.flatMap((p) => p.data).map((s) => [s.id, s])).values()], [data]);
  const list = useRef<HTMLUListElement>(null);
  const [offset, setOffset] = useState(0);
  useLayoutEffect(() => setOffset(list.current?.offsetTop ?? 0), [stories.length]);
  const rows = useWindowVirtualizer({
    count: stories.length, estimateSize: () => 92, overscan: 8, scrollMargin: offset, getItemKey: (i) => stories[i]?.id ?? i,
  });
  const items = rows.getVirtualItems();
  const lastVisible = items.at(-1)?.index ?? -1;
  useEffect(() => {
    if (hasNextPage && !isFetching && !error && lastVisible >= stories.length - 5) void fetchNextPage();
  }, [error, fetchNextPage, hasNextPage, isFetching, lastVisible, stories.length]);

  if (isLoading) return <Loading label="Loading stories" />;
  if (error && stories.length === 0) return <ErrorNote error={error} onRetry={() => void refetch()} />;
  if (stories.length === 0) return <Empty>No stories yet. They appear here once the worker has processed a feed.</Empty>;
  return (
    <>
      <ul ref={list} className="relative" style={{ height: rows.getTotalSize() }}>
        {items.map((v) => {
          const story = stories[v.index];
          return story && (
            <li key={v.key} ref={rows.measureElement} data-index={v.index} className="absolute top-0 left-0 w-full pb-3"
              style={{ transform: `translateY(${v.start - offset}px)` }}>
              <StoryRow story={story} />
            </li>
          );
        })}
      </ul>
      {error && <ErrorNote error={error} onRetry={() => void fetchNextPage()} />}
    </>
  );
}

function StoryRow({ story: s }: { story: Story }) {
  return (
    <Link to={`/stories/${s.id}`} className="card flex items-start justify-between gap-4 hover:border-accent">
      <span>
        <span className="block font-medium">{s.title}</span>
        <span className="text-sm text-muted">
          {plural(s.article_count, 'article')} from {plural(s.source_count, 'source')}, updated {formatDate(s.last_seen_at)}
        </span>
      </span>
      {s.trend_score > 0 && <span className="shrink-0 text-sm text-muted tabular-nums">Trend {s.trend_score.toFixed(1)}</span>}
    </Link>
  );
}

function TrendPanel() {
  const alerts = useAppSelector((s) => s.alerts.items);
  return (
    <aside aria-label="Trend alerts">
      <h2 className="mb-4 text-lg font-semibold">Trend alerts</h2>
      {alerts.length === 0 ? <Empty>No alerts in the last day.</Empty> : (
        <ul aria-live="polite" className="space-y-3">
          {alerts.map((a) => (
            <li key={a.id} className="border-b border-line pb-3 text-sm">
              <Link to={`/stories/${a.story_id}`} className="link">{a.title}</Link>
              <span className="block text-muted">Score {a.score.toFixed(1)}{a.created_at && `, ${formatDate(a.created_at)}`}</span>
            </li>
          ))}
        </ul>
      )}
    </aside>
  );
}
