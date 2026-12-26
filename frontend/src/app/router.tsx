import { lazy } from 'react';
import { createBrowserRouter, Link, useRouteError } from 'react-router-dom';
import { RequireAdmin, RequireAuth } from '../components/Layout';
import { LoginPage } from '../features/auth/LoginPage';

const Dashboard = lazy(() => import('../features/stories/DashboardPage'));
const StoryPage = lazy(() => import('../features/stories/StoryPage'));
const SearchPage = lazy(() => import('../features/search/SearchPage'));
const AskPage = lazy(() => import('../features/ask/AskPage'));
const DraftPage = lazy(() => import('../features/drafts/DraftPage'));
const SourcesPage = lazy(() => import('../features/admin/SourcesPage'));
const UsagePage = lazy(() => import('../features/admin/UsagePage'));

function Problem() {
  const err = useRouteError();
  const missing = typeof err === 'object' && err !== null && 'status' in err && err.status === 404;
  return (
    <main className="mx-auto max-w-md px-4 py-16 text-center">
      <h1 className="mb-4 text-xl font-semibold">{missing ? 'This page does not exist.' : 'This page stopped working.'}</h1>
      <Link to="/" reloadDocument className="link">Go to the dashboard</Link>
    </main>
  );
}

export const router = createBrowserRouter([
  { path: '/login', element: <LoginPage />, errorElement: <Problem /> },
  {
    element: <RequireAuth />, errorElement: <Problem />, children: [
      { path: '/', element: <Dashboard /> },
      { path: '/stories/:id', element: <StoryPage /> },
      { path: '/search', element: <SearchPage /> },
      { path: '/ask', element: <AskPage /> },
      { path: '/drafts/:id', element: <DraftPage /> },
      { element: <RequireAdmin />, children: [
        { path: '/admin/sources', element: <SourcesPage /> },
        { path: '/admin/usage', element: <UsagePage /> },
      ] },
    ],
  },
]);
