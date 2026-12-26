import { Suspense } from 'react';
import { Navigate, NavLink, Outlet, useLocation } from 'react-router-dom';
import { alertActions, signedOutNow } from '../app/slices';
import { useAppDispatch, useAppSelector } from '../app/store';
import { useLiveAlerts } from '../hooks/useLiveAlerts';
import { api } from '../lib/api';
import { Loading } from './ui';

const editorLinks = [['/', 'Dashboard'], ['/search', 'Search'], ['/ask', 'Ask']] as const;
const adminLinks = [['/admin/sources', 'Sources'], ['/admin/usage', 'Costs and users']] as const;

export function RequireAuth() {
  const status = useAppSelector((s) => s.auth.status);
  const location = useLocation();
  if (status === 'loading') return <Loading />;
  if (status === 'out') return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />;
  return <Layout />;
}

export function RequireAdmin() {
  const isAdmin = useAppSelector((s) => s.auth.user?.role === 'admin');
  return isAdmin ? <Outlet /> : <p className="py-8 text-center">Only admins can open this page.</p>;
}

function Layout() {
  useLiveAlerts();
  const dispatch = useAppDispatch();
  const user = useAppSelector((s) => s.auth.user);
  const connected = useAppSelector((s) => s.alerts.connected);
  const [logout] = api.useLogoutMutation();
  const links = user?.role === 'admin' ? [...editorLinks, ...adminLinks] : editorLinks;

  const leave = async () => {
    await logout();
    dispatch(signedOutNow());
    dispatch(alertActions.cleared());
    dispatch(api.util.resetApiState());
  };

  return (
    <>
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:p-2">Skip to content</a>
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <span className="font-semibold">NewsPulse AI</span>
          <nav aria-label="Main" className="flex flex-wrap gap-4 text-sm">
            {links.map(([to, label]) => (
              <NavLink key={to} to={to} end={to === '/'}
                className={({ isActive }) => (isActive ? 'font-medium text-accent underline underline-offset-8' : 'text-muted hover:text-ink')}>
                {label}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-4 text-sm text-muted">
            <span role="status">{connected ? 'Live' : 'Reconnecting…'}</span>
            <span className="hidden sm:inline">{user?.email}</span>
            <button type="button" className="btn" onClick={() => void leave()}>Log out</button>
          </div>
        </div>
      </header>
      <main id="main" className="mx-auto max-w-6xl px-4 py-6">
        <Suspense fallback={<Loading />}><Outlet /></Suspense>
      </main>
    </>
  );
}
