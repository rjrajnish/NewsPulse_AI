import { useMemo, useState, type FormEvent } from 'react';
import { Empty, ErrorNote, Field, Loading, PageTitle } from '../../components/ui';
import { api } from '../../lib/api';
import { formatNumber, formatUSD } from '../../lib/format';
import type { ManagedUser } from '../../types';
import { fillDays, UsageChart } from './UsageChart';

const isoDay = (daysAgo: number) => new Date(Date.now() - daysAgo * 86_400_000).toISOString().slice(0, 10);

export default function UsagePage() {
  const [from, setFrom] = useState(() => isoDay(29));
  const [to, setTo] = useState(() => isoDay(0));
  const { data, error, isLoading, refetch } = api.useUsageQuery({ from, to }, { refetchOnMountOrArgChange: true, skip: !from || !to });
  const rows = useMemo(() => data?.data ?? [], [data]);
  const days = useMemo(() => {
    const costs = new Map<string, number>();
    for (const r of rows) costs.set(r.day, (costs.get(r.day) ?? 0) + r.cost_usd);
    return fillDays(costs, from, to);
  }, [rows, from, to]);
  const total = rows.reduce((n, r) => n + r.cost_usd, 0);
  return (
    <div className="space-y-10">
      <section>
        <PageTitle aside={
          <div className="flex gap-3">
            <Field label="From"><input type="date" value={from} max={to} onChange={(e) => setFrom(e.target.value)} className="field" /></Field>
            <Field label="To"><input type="date" value={to} min={from} onChange={(e) => setTo(e.target.value)} className="field" /></Field>
          </div>}>
          AI costs
        </PageTitle>
        {isLoading ? <Loading label="Loading costs" />
          : error ? <ErrorNote error={error} onRetry={() => void refetch()} />
          : rows.length === 0 ? <Empty>No AI calls in this period.</Empty>
          : (
            <div className="space-y-6">
              <p className="text-3xl font-semibold">{formatUSD(total)} <span className="text-base font-normal text-muted">in this period</span></p>
              {total > 0 ? <div className="card"><UsageChart days={days} /></div>
                : <p className="text-sm text-muted">Every call cost $0. If you use a paid model, set its price in LLM_PRICES.</p>}
              <div className="max-h-96 overflow-auto">
                <table className="table tabular-nums">
                  <thead><tr><th>Day</th><th>Task</th><th>Model</th><th>Calls</th><th>Tokens in</th><th>Tokens out</th><th>Cost</th></tr></thead>
                  <tbody>
                    {[...rows].reverse().map((r) => (
                      <tr key={`${r.day}|${r.feature}|${r.provider}|${r.model}`}>
                        <td>{r.day}</td><td>{r.feature.replaceAll('_', ' ')}</td><td>{r.provider}: {r.model}</td>
                        <td>{formatNumber(r.calls)}</td><td>{formatNumber(r.input_tokens)}</td><td>{formatNumber(r.output_tokens)}</td><td>{formatUSD(r.cost_usd)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
      </section>
      <Users />
    </div>
  );
}

function Users() {
  const { data, error, isLoading, refetch } = api.useUsersQuery();
  const [add, adding] = api.useAddUserMutation();
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const form = e.currentTarget;
    const f = new FormData(form);
    const res = await add({ email: String(f.get('email')), password: String(f.get('password')), role: String(f.get('role')) });
    if (res.data) form.reset();
  };
  return (
    <section>
      <h2 className="mb-4 text-xl font-semibold">Users and daily budgets</h2>
      {isLoading ? <Loading label="Loading users" /> : error ? <ErrorNote error={error} onRetry={() => void refetch()} /> : (
        <div className="overflow-x-auto">
          <table className="table">
            <thead><tr><th>Email</th><th>Role</th><th>Tokens used today</th><th>Daily token limit</th></tr></thead>
            <tbody>{data?.data.map((u) => <UserRow key={`${u.id}|${u.role}|${u.daily_token_limit}`} user={u} />)}</tbody>
          </table>
        </div>
      )}
      <form onSubmit={(e) => void submit(e)} className="card mt-6 space-y-3">
        <h3 className="font-semibold">Add a user</h3>
        <div className="grid items-end gap-3 sm:grid-cols-[2fr_2fr_8rem_auto]">
          <Field label="Email"><input name="email" type="email" required autoComplete="off" className="field" /></Field>
          <Field label="Password (10 characters or more)"><input name="password" type="password" minLength={10} maxLength={200} required autoComplete="new-password" className="field" /></Field>
          <Field label="Role"><select name="role" className="field"><option value="editor">Editor</option><option value="admin">Admin</option></select></Field>
          <button className="btn-primary" disabled={adding.isLoading}>Add</button>
        </div>
        {adding.error && <ErrorNote error={adding.error} />}
      </form>
    </section>
  );
}

function UserRow({ user: u }: { user: ManagedUser }) {
  const [role, setRole] = useState<string>(u.role);
  const [limit, setLimit] = useState(String(u.daily_token_limit));
  const [edit, { isLoading, error }] = api.useEditUserMutation();
  const changed = role !== u.role || Number(limit) !== u.daily_token_limit;
  return (
    <tr>
      <td>{u.email}{error && <ErrorNote error={error} />}</td>
      <td>
        <select aria-label={`Role of ${u.email}`} value={role} onChange={(e) => setRole(e.target.value)} className="field">
          <option value="editor">Editor</option><option value="admin">Admin</option>
        </select>
      </td>
      <td className="tabular-nums">{formatNumber(u.tokens_today)}</td>
      <td>
        <div className="flex gap-2">
          <input aria-label={`Daily token limit of ${u.email}`} type="number" min={0} max={2147483647} value={limit} onChange={(e) => setLimit(e.target.value)} className="field" />
          <button type="button" className="btn" disabled={!changed || limit === '' || isLoading}
            onClick={() => void edit({ id: u.id, role, daily_token_limit: Number(limit) })}>Save</button>
        </div>
      </td>
    </tr>
  );
}
