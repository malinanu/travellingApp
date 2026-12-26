'use client';

// Emails > Health (email plan E15): sent, delivered, bounce and spam
// complaint rates by email type and by day or week, and the alerts the
// email_health task raises when the bounce or complaint rate passes its
// limit. EmailHealthBanner shows above the Emails page's tabs while an
// alert is open. Needs email.view.

import { useQuery } from '@tanstack/react-query';
import { Activity, ShieldAlert } from 'lucide-react';
import { useState } from 'react';

import { DataTable, EmptyState, formatLocalDateTime } from '@spotto/shared';
import { api } from '../../lib/api';

type Stats = {
  total: number; sent: number; delivered: number; bounced: number; complained: number; failed: number; suppressed: number;
  deliveryRate: number; bounceRate: number; complaintRate: number;
};
type TypeStats = Stats & { key: string; category: string; about: string };
type PeriodStats = Stats & { start: string };
type Alert = {
  id: string; metric: 'bounce' | 'complaint'; threshold: number; rate: number; peakRate: number;
  sent: number; affected: number; windowSecs: number; openedAt: string; notifiedAt?: string; resolvedAt?: string;
};
type Health = {
  from: string; until: string; period: 'day' | 'week';
  totals: Stats; byType: TypeStats[]; byPeriod: PeriodStats[]; window: Stats;
  limits: { bounceLimit: number; complaintLimit: number; windowHours: number; minSent: number; remindHours: number };
  open: Alert[]; recent: Alert[]; provider: string;
};

const RANGES = [7, 30, 90] as const;

function pct(f: number) {
  const v = Math.round(f * 10000) / 100;
  return `${v.toLocaleString(undefined, { maximumFractionDigits: 2 })}%`;
}

function windowText(hours: number) {
  return hours >= 48 && hours % 24 === 0 ? `${hours / 24} days` : hours === 1 ? 'hour' : `${hours} hours`;
}

const METRIC = { bounce: 'Bounce rate', complaint: 'Spam complaint rate' } as const;

function useEmailHealth(days: number, enabled = true) {
  return useQuery<Health>({
    queryKey: ['admin-email-health', days],
    queryFn: () => api.get<Health>(`/admin/emails/health?days=${days}`),
    enabled,
    refetchInterval: 5 * 60_000,
  });
}

/** Red banner for each open alert. Renders nothing when all is well, while
 * loading, or when the call fails. */
export function EmailHealthBanner({ enabled }: { enabled: boolean }) {
  const { data } = useEmailHealth(30, enabled);
  const open = data?.open ?? [];
  if (!enabled || open.length === 0) return null;
  return (
    <div className="mb-3 space-y-2" role="alert">
      {open.map((a) => (
        <div key={a.id} className="flex items-start gap-3 rounded-xl border border-red-500/40 bg-red-500/10 px-4 py-3">
          <ShieldAlert className="mt-0.5 h-5 w-5 shrink-0 text-red-700" />
          <p className="text-[13px] font-medium text-[color:var(--ink)]">
            <span className="font-bold text-red-700">{METRIC[a.metric]} is {pct(a.rate)}</span>, over the {pct(a.threshold)} limit:{' '}
            {a.affected.toLocaleString()} of {a.sent.toLocaleString()} emails in the last {windowText(a.windowSecs / 3600)}{' '}
            {a.metric === 'bounce' ? 'bounced' : 'were marked as spam'}. Mailbox providers may start blocking the domain.
            {' '}Since {formatLocalDateTime(a.openedAt)}; the ops inbox has been emailed.
          </p>
        </div>
      ))}
    </div>
  );
}

function Tile({ label, value, sub, warn }: { label: string; value: string; sub?: string; warn?: boolean }) {
  return (
    <div className="panel px-4 py-3">
      <p className="text-[11px] font-bold uppercase text-muted">{label}</p>
      <p className={`text-[20px] font-extrabold tabular-nums ${warn ? 'text-rose-600' : 'text-ink'}`}>{value}</p>
      {sub && <p className="text-[12px] text-muted font-medium">{sub}</p>}
    </div>
  );
}

function rateCols<T extends Stats>(limits: Health['limits']) {
  return [
    { key: 'sent', header: 'Sent', align: 'right' as const, sortValue: (r: T) => r.sent, render: (r: T) => r.sent.toLocaleString() },
    { key: 'delivered', header: 'Delivered', align: 'right' as const, sortValue: (r: T) => r.deliveryRate,
      render: (r: T) => (r.sent ? `${r.delivered.toLocaleString()} (${pct(r.deliveryRate)})` : '—') },
    { key: 'bounce', header: 'Bounced', align: 'right' as const, sortValue: (r: T) => r.bounceRate,
      render: (r: T) => (r.sent ? <span className={r.bounceRate > limits.bounceLimit ? 'font-bold text-rose-600' : ''}>{r.bounced.toLocaleString()} ({pct(r.bounceRate)})</span> : '—') },
    { key: 'complaint', header: 'Spam', align: 'right' as const, sortValue: (r: T) => r.complaintRate,
      render: (r: T) => (r.sent ? <span className={r.complaintRate > limits.complaintLimit ? 'font-bold text-rose-600' : ''}>{r.complained.toLocaleString()} ({pct(r.complaintRate)})</span> : '—') },
    { key: 'failed', header: 'Failed', align: 'right' as const, sortValue: (r: T) => r.failed, render: (r: T) => r.failed.toLocaleString() },
    { key: 'blocked', header: 'Blocked', align: 'right' as const, sortValue: (r: T) => r.suppressed, render: (r: T) => r.suppressed.toLocaleString() },
  ];
}

export default function EmailHealth() {
  const [days, setDays] = useState<(typeof RANGES)[number]>(30);
  const { data, isLoading, isError } = useEmailHealth(days);

  if (isError) return <p className="text-rose-600 text-[13px] font-semibold">Couldn’t load email health. Try again, or check you have the email.view permission.</p>;
  if (isLoading || !data) return <div className="h-40 rounded-lg bg-black/5 animate-pulse" />;

  const { limits, window: w, totals } = data;
  const lowVolume = w.sent < limits.minSent;
  const bounceBad = !lowVolume && w.bounceRate > limits.bounceLimit;
  const complaintBad = !lowVolume && w.complaintRate > limits.complaintLimit;

  return (
    <>
      <section className="panel p-4 mb-4">
        <div className="flex items-center gap-2 mb-2">
          <Activity size={16} className="text-muted" />
          <h3 className="text-[14px] font-bold text-ink">What the alerts watch: the last {windowText(limits.windowHours)}</h3>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <Tile label="Sent" value={w.sent.toLocaleString()} sub={lowVolume ? `Alerts start once ${limits.minSent.toLocaleString()} are sent in the window.` : undefined} />
          <Tile label="Bounce rate" value={pct(w.bounceRate)} sub={`Limit ${pct(limits.bounceLimit)} · ${w.bounced.toLocaleString()} bounced`} warn={bounceBad} />
          <Tile label="Spam complaint rate" value={pct(w.complaintRate)} sub={`Limit ${pct(limits.complaintLimit)} · ${w.complained.toLocaleString()} complaints`} warn={complaintBad} />
        </div>
        <p className="mt-2 text-[12px] text-muted font-medium">
          Rates are shares of emails the provider accepted{data.provider ? ` (${data.provider})` : ''}. Past a limit, the ops inbox and super-admins are emailed,
          again every {windowText(limits.remindHours)} while it lasts. Delivered, bounce and spam counts need the provider’s delivery webhooks.
        </p>
      </section>

      <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
        <h3 className="text-[14px] font-bold text-ink">{data.from} to {data.until}, Sri Lankan dates</h3>
        <select className="input !w-auto" value={days} onChange={(e) => setDays(Number(e.target.value) as (typeof RANGES)[number])} aria-label="Date range">
          {RANGES.map((d) => <option key={d} value={d}>Last {d} days</option>)}
        </select>
      </div>
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 mb-4">
        <Tile label="Sent" value={totals.sent.toLocaleString()} sub={`${totals.total.toLocaleString()} logged`} />
        <Tile label="Delivered" value={pct(totals.deliveryRate)} sub={`${totals.delivered.toLocaleString()} emails`} />
        <Tile label="Bounced" value={pct(totals.bounceRate)} sub={`${totals.bounced.toLocaleString()} emails`} warn={totals.sent >= limits.minSent && totals.bounceRate > limits.bounceLimit} />
        <Tile label="Marked as spam" value={pct(totals.complaintRate)} sub={`${totals.complained.toLocaleString()} emails`} warn={totals.sent >= limits.minSent && totals.complaintRate > limits.complaintLimit} />
      </div>

      <h4 className="mb-2 text-[12px] font-bold uppercase text-muted">By email type</h4>
      <div className="panel overflow-hidden mb-4">
        <DataTable
          rows={data.byType}
          rowKey={(r) => r.key}
          empty={<EmptyState title="No emails in this range" />}
          columns={[
            { key: 'type', header: 'Email', sortValue: (r: TypeStats) => r.about, render: (r: TypeStats) => (
              <span><span className="block font-semibold">{r.about}</span><span className="block text-[12px] text-muted">{r.category}</span></span>
            ) },
            ...rateCols<TypeStats>(limits),
          ]}
        />
      </div>

      <h4 className="mb-2 text-[12px] font-bold uppercase text-muted">By {data.period}</h4>
      <div className="panel overflow-hidden mb-4">
        <DataTable
          rows={[...data.byPeriod].reverse()}
          rowKey={(r) => r.start}
          empty={<EmptyState title="No emails in this range" />}
          columns={[
            { key: 'start', header: data.period === 'week' ? 'Week of' : 'Day', sortValue: (r: PeriodStats) => r.start,
              render: (r: PeriodStats) => <span className="whitespace-nowrap font-semibold">{r.start}</span> },
            ...rateCols<PeriodStats>(limits),
          ]}
        />
      </div>

      <h4 className="mb-2 text-[12px] font-bold uppercase text-muted">Recent alerts</h4>
      <div className="panel overflow-hidden">
        <DataTable
          rows={data.recent}
          rowKey={(a) => a.id}
          empty={<EmptyState title="No alerts yet" body="An alert opens when the bounce or spam complaint rate passes its limit." />}
          columns={[
            { key: 'metric', header: 'Alert', render: (a: Alert) => <span className="font-semibold">{METRIC[a.metric]}</span> },
            { key: 'peak', header: 'Peak', align: 'right', render: (a: Alert) => `${pct(a.peakRate)} (limit ${pct(a.threshold)})` },
            { key: 'opened', header: 'Opened', render: (a: Alert) => <span className="whitespace-nowrap">{formatLocalDateTime(a.openedAt)}</span> },
            { key: 'resolved', header: 'Back under the limit', render: (a: Alert) => (
              a.resolvedAt ? <span className="whitespace-nowrap">{formatLocalDateTime(a.resolvedAt)}</span> : <span className="font-bold text-rose-600">Still open</span>
            ) },
          ]}
        />
      </div>
    </>
  );
}
