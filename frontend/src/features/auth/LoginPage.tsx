import type { FormEvent } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import { signedIn } from '../../app/slices';
import { useAppDispatch, useAppSelector } from '../../app/store';
import { ErrorNote, Field } from '../../components/ui';
import { api } from '../../lib/api';

export function LoginPage() {
  const status = useAppSelector((s) => s.auth.status);
  const from = (useLocation().state as { from?: string } | null)?.from ?? '/';
  if (status === 'in') return <Navigate to={from} replace />;
  return (
    <main className="mx-auto max-w-sm px-4 py-20">
      <h1 className="mb-6 text-2xl font-semibold">Log in to NewsPulse AI</h1>
      <LoginForm />
    </main>
  );
}

export function LoginForm() {
  const dispatch = useAppDispatch();
  const [login, { isLoading, error }] = api.useLoginMutation();
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const res = await login({ email: String(form.get('email')), password: String(form.get('password')) });
    if (res.data) dispatch(signedIn(res.data));
  };
  return (
    <form onSubmit={(e) => void submit(e)} className="card space-y-4">
      <Field label="Email"><input name="email" type="email" required autoComplete="username" className="field" /></Field>
      <Field label="Password"><input name="password" type="password" required autoComplete="current-password" className="field" /></Field>
      {error && <ErrorNote error={error} />}
      <button className="btn-primary w-full" disabled={isLoading}>{isLoading ? 'Logging in…' : 'Log in'}</button>
    </form>
  );
}
