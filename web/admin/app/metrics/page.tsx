'use client';

// Investor metrics (GET /admin/metrics/*, permission metrics.view): active
// users, weekly retention cohorts, the activation funnel and marketplace
// totals, all from real data. Every number carries the definition the
// server sends with it, so what goes in the deck is what's explained here.
// The worker rolls the user numbers up hourly (task investor_metrics);
// marketplace totals are counted live.

import { useQuery } from '@tanstack/react-query';
import { downloadAuthed, formatCurrency, errorMessage } from '@spotto/shared';
import type { MetricTile, MetricsCohorts, MetricsDay, MetricsFunnel, MetricsMarketplace, MetricsOverview } from '@spotto/shared';
import { Download, Loader2 } from 'lucide-react';
import { useState, type ReactNode } from 'react';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Filters = { from: string; to: string; platform: string; segment: string; area: string };

const EMPTY: Filters = { from: '', to: '', platform: 'all', segment: 'all', area: 'all' };

function toParams(f: Filters): string {
  const p = new URLSearchParams();
  if (f.from) p.set('from', f.from);
  if (f.to) p.set('to', f.to);
  if (f.platform !== 'all') p.set('platform', f.platform);
  if (f.segment !== 'all') p.set('segment', f.segment);
  if (f.area !== 'all') p.set('area', f.area);
  return p.toString();
}

/** "area_kandy" -> "Kandy", "area_colombo_3" -> "Colombo 3". */
function areaLabel(a: string): string {
  const words = a.replace(/^area_/, '').split(/[_-]+/).filter(Boolean);
  return words.map((w) => w.charAt(0).toUpperCase() + w.slice(1)).join(' ') || a;
}

function formatValue(format: MetricTile['format'], v: number): string {
  switch (format) {
    case 'lkr':
      return formatCurrency(Math.round(v / 100));
    case 'percent':
      return `${v.toFixed(1)}%`;
    case 'decimal':
      return v.toLocaleString(undefined, { maximumFractionDigits: 1 });
    default:
      return Math.round(v).toLocaleString();
  }
}

function changeLabel(t: MetricTile): { text: string; tone: 'up' | 'down' | 'flat' } | null {
  if (t.previous === null || t.previous === undefined) return null;
  const diff = t.value - t.previous;
  if (t.format === 'percent') {
    const pts = Math.round(diff * 10) / 10;
    return { text: `${pts > 0 ? '+' : ''}${pts.toFixed(1)} pts`, tone: pts > 0 ? 'up' : pts < 0 ? 'down' : 'flat' };
  }
  if (t.previous === 0) return t.value === 0 ? { text: 'no change', tone: 'flat' } : { text: 'new', tone: 'up' };
  const pct = Math.round((diff / t.previous) * 1000) / 10;
  return { text: `${pct > 0 ? '+' : ''}${pct.toFixed(1)}%`, tone: pct > 0 ? 'up' : pct < 0 ? 'down' : 'flat' };
}

export default function MetricsPage() {
  const { data: me } = useMe();
  const allowed = hasAdminPerm(me, 'metrics.view');
  const [filters, setFilters] = useState<Filters>(EMPTY);
  const [exporting, setExporting] = useState('');
  const [exportError, setExportError] = useState('');
  const params = toParams(filters);
  const qs = params ? `?${params}` : '';

  const overview = useQuery<MetricsOverview>({
    queryKey: ['admin-metrics-overview', params],
    queryFn: () => api.get<MetricsOverview>(`/admin/metrics/overview${qs}`),
    enabled: allowed,
  });
  const cohorts = useQuery<MetricsCohorts>({
    queryKey: ['admin-metrics-cohorts', params],
    queryFn: () => api.get<MetricsCohorts>(`/admin/metrics/cohorts${qs}`),
    enabled: allowed,
  });
  const funnel = useQuery<MetricsFunnel>({
    queryKey: ['admin-metrics-funnel', params],
    queryFn: () => api.get<MetricsFunnel>(`/admin/metrics/funnel${qs}`),
    enabled: allowed,
  });
  const market = useQuery<MetricsMarketplace>({
    queryKey: ['admin-metrics-marketplace', params],
    queryFn: () => api.get<MetricsMarketplace>(`/admin/metrics/marketplace${qs}`),
    enabled: allowed,
  });

  const period = overview.data?.period;
  const shown: Filters = { ...filters, from: filters.from || period?.from || '', to: filters.to || period?.to || '' };
  const set = (k: keyof Filters, v: string) => setFilters({ ...shown, [k]: v });

  const download = async (report: 'summary' | 'daily' | 'cohorts') => {
    setExporting(report);
    setExportError('');
    try {
      const p = toParams(shown);
      await downloadAuthed(api, `/admin/metrics/export?report=${report}${p ? `&${p}` : ''}`,
        `spotto-metrics-${report}-${shown.from}-to-${shown.to}.csv`);
    } catch (e) {
      setExportError(errorMessage(e, "Couldn't download the CSV. Try again."));
    } finally {
      setExporting('');
    }
  };

  if (me && !allowed) {
    return (
      <Shell>
        <p className="text-[13px] text-muted font-semibold">You need the &quot;View investor metrics&quot; permission to open this page.</p>
      </Shell>
    );
  }

  return (
    <Shell>
      <div className="space-y-4 max-w-6xl">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h1 className="text-xl font-bold">Investor metrics</h1>
            <p className="text-[13px] text-muted font-semibold">
              Traction, retention and marketplace numbers from real activity. {overview.data?.note}
            </p>
          </div>
          <button className="btn btn-primary" onClick={() => download('summary')} disabled={!!exporting || !period}>
            {exporting === 'summary' ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />} Export for deck
          </button>
        </div>
        {exportError && <InlineErrorBanner message={exportError} />}

        <section className="panel p-4 flex flex-wrap items-end gap-3">
          <Field label="From">
            <input type="date" className="input !w-auto" value={shown.from} max={shown.to || undefined}
              onChange={(e) => set('from', e.target.value)} />
          </Field>
          <Field label="To">
            <input type="date" className="input !w-auto" value={shown.to} min={shown.from || undefined}
              onChange={(e) => set('to', e.target.value)} />
          </Field>
          <Field label="Platform">
            <select className="input !w-auto" value={filters.platform} onChange={(e) => set('platform', e.target.value)}>
              <option value="all">All</option>
              <option value="ios">iPhone</option>
              <option value="android">Android</option>
              <option value="unknown">Not known</option>
            </select>
          </Field>
          <Field label="Travellers">
            <select className="input !w-auto" value={filters.segment} onChange={(e) => set('segment', e.target.value)}>
              <option value="all">All</option>
              <option value="local">Locals</option>
              <option value="visitor">Visitors</option>
              <option value="unknown">Didn&apos;t say</option>
            </select>
          </Field>
          <Field label="Home area">
            <select className="input !w-auto" value={filters.area} onChange={(e) => set('area', e.target.value)}>
              <option value="all">All areas</option>
              {(overview.data?.areas ?? []).map((a) => (
                <option key={a.area} value={a.area}>{areaLabel(a.area)} ({a.users.toLocaleString()})</option>
              ))}
              <option value="unknown">Not set</option>
            </select>
          </Field>
          {period && (
            <p className="text-[12px] text-muted font-semibold ml-auto">
              Compared with {period.previousFrom} to {period.previousTo}.
              {overview.data?.rollup.updatedAt && <> Users updated {new Date(overview.data.rollup.updatedAt).toLocaleString()}.</>}
            </p>
          )}
        </section>

        {overview.data && !overview.data.rollup.ready && (
          <p className="panel p-4 text-[13px] font-semibold text-[var(--muted)]">
            User numbers appear after the worker&apos;s first investor_metrics run (it runs when the worker starts, then hourly).
          </p>
        )}

        <Section title="Users" action={<CsvButton busy={exporting === 'daily'} onClick={() => download('daily')} />}>
          {overview.isLoading && <Loading />}
          {overview.error && <InlineErrorBanner message={errText(overview.error, 'user numbers')} />}
          {overview.data && (
            <>
              <Tiles tiles={overview.data.tiles} />
              <ActiveChart days={overview.data.daily} />
              <p className="mt-2 text-[12px] text-muted font-semibold">{overview.data.activity}</p>
            </>
          )}
        </Section>

        <Section title="Weekly retention" action={<CsvButton busy={exporting === 'cohorts'} onClick={() => download('cohorts')} />}>
          {cohorts.isLoading && <Loading />}
          {cohorts.error && <InlineErrorBanner message={errText(cohorts.error, 'cohorts')} />}
          {cohorts.data && <CohortTable data={cohorts.data} />}
        </Section>

        <Section title="Activation funnel">
          {funnel.isLoading && <Loading />}
          {funnel.error && <InlineErrorBanner message={errText(funnel.error, 'the funnel')} />}
          {funnel.data && <Funnel data={funnel.data} />}
        </Section>

        <Section title="Marketplace">
          {market.isLoading && <Loading />}
          {market.error && <InlineErrorBanner message={errText(market.error, 'marketplace numbers')} />}
          {market.data && (
            <>
              <Tiles tiles={market.data.tiles} />
              <p className="mt-3 text-[12px] text-muted font-semibold">{market.data.note}</p>
            </>
          )}
        </Section>
      </div>
    </Shell>
  );
}

function errText(e: unknown, what: string): string {
  const msg = errorMessage(e, '');
  return msg ? `Couldn't load ${what}: ${msg}` : `Couldn't load ${what}. Try refreshing.`;
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1">
      <span className="text-[11.5px] font-bold uppercase tracking-wide text-[var(--muted)]">{label}</span>
      {children}
    </label>
  );
}

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="panel p-5">
      <div className="flex items-center justify-between gap-3 mb-3">
        <h2 className="text-[15px] font-bold">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}

function CsvButton({ busy, onClick }: { busy: boolean; onClick: () => void }) {
  return (
    <button className="btn btn-secondary !py-1 !px-2.5 text-[12px]" onClick={onClick} disabled={busy}>
      {busy ? <Loader2 size={12} className="animate-spin" /> : <Download size={12} />} CSV
    </button>
  );
}

function Loading() {
  return <p className="text-[13px] text-muted font-semibold">Loading…</p>;
}

function Tiles({ tiles }: { tiles: MetricTile[] }) {
  return (
    <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-3">
      {tiles.map((t) => {
        const ch = changeLabel(t);
        return (
          <div key={t.id} className="rounded-xl bg-black/[0.04] p-3">
            <p className="text-[11.5px] font-bold uppercase tracking-wide text-[var(--muted)]">{t.label}</p>
            <div className="mt-1 flex items-baseline gap-2">
              <p className="text-[20px] font-bold text-[color:var(--ink)] tabular-nums">{formatValue(t.format, t.value)}</p>
              {ch && (
                <span className={`text-[12px] font-bold tabular-nums ${ch.tone === 'up' ? 'text-emerald-600' : ch.tone === 'down' ? 'text-[var(--danger)]' : 'text-[var(--muted)]'}`}
                  title={`Previous period: ${formatValue(t.format, t.previous ?? 0)}`}>
                  {ch.text}
                </span>
              )}
            </div>
            <p className="mt-1 text-[11.5px] leading-snug text-[var(--muted)]">{t.definition}</p>
          </div>
        );
      })}
    </div>
  );
}

const SERIES: { key: 'dau' | 'wau' | 'mau'; label: string; color: string }[] = [
  { key: 'mau', label: 'Monthly active', color: 'var(--sun)' },
  { key: 'wau', label: 'Weekly active', color: 'var(--coral)' },
  { key: 'dau', label: 'Daily active', color: 'var(--accent)' },
];

/** DAU / WAU / MAU per day as three lines. */
function ActiveChart({ days }: { days: MetricsDay[] }) {
  if (days.length === 0) return null;
  const W = 720;
  const H = 180;
  const pad = { l: 36, r: 8, t: 8, b: 22 };
  const max = Math.max(1, ...days.map((d) => d.mau));
  const x = (i: number) => pad.l + (days.length === 1 ? 0 : (i / (days.length - 1)) * (W - pad.l - pad.r));
  const y = (v: number) => pad.t + (1 - v / max) * (H - pad.t - pad.b);
  const step = Math.max(1, Math.ceil(days.length / 6));
  return (
    <div className="mt-4">
      <div className="flex flex-wrap gap-4 mb-1">
        {SERIES.map((s) => (
          <span key={s.key} className="flex items-center gap-1.5 text-[12px] font-semibold text-[var(--muted)]">
            <span className="inline-block w-3 h-[3px] rounded" style={{ background: s.color }} /> {s.label}
          </span>
        ))}
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full h-auto" role="img" aria-label="Active users per day">
        {[0, 0.5, 1].map((f) => (
          <g key={f}>
            <line x1={pad.l} x2={W - pad.r} y1={y(max * f)} y2={y(max * f)} stroke="var(--line)" />
            <text x={pad.l - 6} y={y(max * f) + 4} textAnchor="end" fontSize="10" fill="var(--muted)">{Math.round(max * f).toLocaleString()}</text>
          </g>
        ))}
        {SERIES.map((s) => (
          <polyline key={s.key} fill="none" stroke={s.color} strokeWidth={2} strokeLinejoin="round"
            points={days.map((d, i) => `${x(i)},${y(d[s.key])}`).join(' ')} />
        ))}
        {days.map((d, i) => (
          <g key={d.day}>
            <rect x={x(i) - (W - pad.l - pad.r) / days.length / 2} y={pad.t} width={(W - pad.l - pad.r) / days.length} height={H - pad.t - pad.b} fill="transparent">
              <title>{`${d.day}: ${d.dau} daily, ${d.wau} weekly, ${d.mau} monthly active, ${d.newUsers} new`}</title>
            </rect>
            {i % step === 0 && <text x={x(i)} y={H - 6} textAnchor="middle" fontSize="10" fill="var(--muted)">{d.day.slice(5)}</text>}
          </g>
        ))}
      </svg>
    </div>
  );
}

function CohortTable({ data }: { data: MetricsCohorts }) {
  const weeks = Array.from({ length: data.weeks + 1 }, (_, k) => k);
  const pct = (n: number, size: number) => (size > 0 ? (n / size) * 100 : 0);
  const cell = (k: number, v: number | undefined) =>
    v === undefined ? (
      <td key={k} className="py-1.5 px-1 text-center text-[var(--muted)]">·</td>
    ) : (
      <td key={k} className="py-1.5 px-1 text-center tabular-nums font-semibold" style={{ background: `rgba(11, 111, 134, ${0.08 + (v / 100) * 0.6})`, color: v > 55 ? '#fff' : undefined }}>
        {v.toFixed(0)}%
      </td>
    );
  return (
    <>
      {data.cohorts.length === 0 ? (
        <p className="text-[13px] text-muted font-semibold">No sign-up week in this range has finished yet.</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-[12.5px] border-separate border-spacing-[2px]">
            <thead>
              <tr className="text-[11px] uppercase tracking-wide text-[var(--muted)]">
                <th className="text-left font-bold pb-1">Sign-up week</th>
                <th className="text-right font-bold pb-1 pr-2">Travellers</th>
                {weeks.map((k) => <th key={k} className="font-bold pb-1">W{k}</th>)}
              </tr>
            </thead>
            <tbody>
              {data.cohorts.map((c) => (
                <tr key={c.week}>
                  <td className="py-1.5 font-semibold whitespace-nowrap">{c.week}</td>
                  <td className="py-1.5 pr-2 text-right tabular-nums">{c.size.toLocaleString()}</td>
                  {weeks.map((k) => cell(k, k < c.retained.length ? pct(c.retained[k], c.size) : undefined))}
                </tr>
              ))}
              <tr className="font-bold">
                <td className="py-1.5">Average</td>
                <td />
                {weeks.map((k) => cell(k, data.average[k]))}
              </tr>
            </tbody>
          </table>
        </div>
      )}
      <p className="mt-3 text-[12px] text-muted font-semibold">{data.definition}</p>
    </>
  );
}

function Funnel({ data }: { data: MetricsFunnel }) {
  const top = Math.max(1, data.steps[0]?.count ?? 0);
  return (
    <>
      <div className="space-y-2.5">
        {data.steps.map((s) => {
          const share = (s.count / top) * 100;
          return (
            <div key={s.id}>
              <div className="flex items-baseline justify-between gap-3 text-[13px]">
                <span className="font-semibold">{s.label}</span>
                <span className="tabular-nums font-bold">
                  {s.count.toLocaleString()}
                  {s.id !== 'signed_up' && data.steps[0]?.count > 0 && <span className="text-[var(--muted)] font-semibold"> · {share.toFixed(1)}%</span>}
                </span>
              </div>
              <div className="mt-1 h-2.5 rounded-full bg-black/[0.06] overflow-hidden">
                <div className="h-full rounded-full bg-[var(--accent)]" style={{ width: `${Math.min(100, share)}%` }} />
              </div>
              <p className="mt-0.5 text-[11.5px] text-[var(--muted)]">{s.definition}</p>
            </div>
          );
        })}
      </div>
      <p className="mt-3 text-[12px] text-muted font-semibold">{data.definition}</p>
    </>
  );
}
