'use client';

import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query';
import { Users, Store, Ticket, Star, Loader2, ArrowRight, AlertTriangle } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Money, type AdminGrowthPoint, type AdminPhoneCodeSettings, type FinanceSummary, type FxRatesResponse, BRAND_NAME } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../components/shell';
import MessagingChannelsPanel from '../components/messaging-panel';
import MatchingSettingsPanel from '../components/matching-panel';
import OpsAttentionPanel from '../components/ops-attention';
import { InlineErrorBanner } from '../components/route-status';
import { api } from '../lib/api';
import Link from 'next/link';
import { FieldError, fieldErrorId, useRequiredFields } from '@spotto/shared';

interface PlatformAnalytics {
  totalUsers: number;
  totalVendors: number;
  totalClaims: number;
  totalReviews: number;
}

/** Bookings and money over the last 30 days, for admins with finance.view. */
function MoneyStrip() {
  const { data: me } = useMe();
  const allowed = hasAdminPerm(me, 'finance.view');
  const { data, isError, refetch } = useQuery<FinanceSummary>({
    queryKey: ['dashboard-finance'],
    queryFn: () => api.get<FinanceSummary>('/admin/finance/summary'),
    enabled: allowed,
    refetchInterval: 60000,
  });
  if (!allowed) return null;
  const tiles = [
    { label: 'Bookings (30 days)', value: data?.bookings ?? '—', href: '/bookings' },
    { label: 'Paid by travellers', value: <Money minor={data?.grossMinor} />, href: '/finance' },
    { label: `${BRAND_NAME} earned`, value: <Money minor={data ? (data.commissionMinor ?? 0) + (data.guestFeesMinor ?? 0) : undefined} />, href: '/finance' },
    { label: 'Refunds needing a person', value: data?.openRefunds ?? '—', href: '/finance' },
    ...(data?.chargebacks ? [{ label: 'Chargebacks', value: data.chargebacks, href: '/finance?tab=issues' }] : []),
    { label: 'Payouts waiting', value: data ? <span>{data.pendingPayouts} · <Money minor={data.pendingPayoutMinor} /></span> : '—', href: '/payouts' },
  ];
  return (
    <>
    <FxRateWarning />
    {isError && !data && <InlineErrorBanner message="Couldn't load the last 30 days of bookings and money." onRetry={() => refetch()} />}
    <div className="grid grid-cols-2 lg:grid-cols-5 gap-3 mb-6">
      {tiles.map((t) => (
        <Link key={t.label} href={t.href} className="panel p-4 hover:border-[color:var(--accent)] transition-colors">
          <p className="text-[11.5px] font-bold uppercase tracking-wide text-[var(--muted)]">{t.label}</p>
          <p className="mt-1 text-[20px] font-bold text-[color:var(--ink)] tabular-nums">{t.value}</p>
        </Link>
      ))}
    </div>
    </>
  );
}

function GrowthChartsSection() {
  const [granularity, setGranularity] = useState<'daily' | 'weekly'>('daily');
  const [metric, setMetric] = useState<'newUsers' | 'activeUsers' | 'approvedVendors' | 'claims' | 'redemptions' | 'bookings' | 'revenueMinor'>('newUsers');
  const { data, isPending, isError, refetch } = useQuery<{ granularity: string; points: AdminGrowthPoint[] }>({
    queryKey: ['admin-growth', granularity],
    queryFn: () => api.get<{ granularity: string; points: AdminGrowthPoint[] }>(`/admin/growth?granularity=${granularity}`),
  });
  const points = data?.points ?? [];
  const metrics: { key: typeof metric; label: string }[] = [
    { key: 'newUsers', label: 'New users' },
    { key: 'activeUsers', label: 'Active users' },
    { key: 'approvedVendors', label: 'Approved vendors' },
    { key: 'claims', label: 'Claims' },
    { key: 'redemptions', label: 'Redemptions' },
    { key: 'bookings', label: 'Bookings' },
    { key: 'revenueMinor', label: 'Revenue (LKR)' },
  ];
  const values = points.map((p) => (metric === 'revenueMinor' ? Math.round(p.revenueMinor / 100) : p[metric]));
  const maxVal = Math.max(1, ...values);

  return (
    <div className="mt-8 rounded-2xl panel p-6">
      <div className="flex flex-wrap items-center justify-between gap-3 mb-4">
        <div>
          <h2 className="text-lg font-semibold text-[color:var(--ink)]">Growth trends</h2>
          <p className="text-xs text-[var(--muted)]">Daily and weekly platform growth across users, vendors, and bookings.</p>
        </div>
        <div className="flex gap-1.5">
          {(['daily', 'weekly'] as const).map((g) => (
            <button
              key={g}
              onClick={() => setGranularity(g)}
              className={`px-3 py-1 rounded-lg text-xs font-bold capitalize border ${
                granularity === g ? 'bg-[var(--accent)] text-white border-[var(--accent)]' : 'border-[var(--line)] text-[var(--muted)]'
              }`}
            >
              {g}
            </button>
          ))}
        </div>
      </div>
      <div className="flex flex-wrap gap-1.5 mb-5">
        {metrics.map((m) => (
          <button
            key={m.key}
            onClick={() => setMetric(m.key)}
            className={`px-2.5 py-1 rounded-full text-xs font-semibold border ${
              metric === m.key ? 'bg-black/15 border-[var(--accent)] text-[color:var(--ink)]' : 'border-[var(--line)] text-[var(--muted)]'
            }`}
          >
            {m.label}
          </button>
        ))}
      </div>
      {isError && !data ? (
        <InlineErrorBanner className="my-2" message="Couldn't load growth trends." onRetry={() => refetch()} />
      ) : isPending ? (
        <p className="text-xs text-[var(--muted)] py-6">Loading growth series…</p>
      ) : points.length === 0 ? (
        <p className="text-xs text-[var(--muted)] py-6">
          {metric === 'newUsers' ? 'No sign-ups in this period' : `No ${metrics.find((m) => m.key === metric)?.label.toLowerCase() ?? 'activity'} in this period`}
        </p>
      ) : (
        <div className="flex items-end gap-1.5 h-36 pt-2">
          {points.map((pt, idx) => {
            const v = values[idx];
            const hPct = Math.max(4, Math.round((v / maxVal) * 100));
            return (
              <div key={`${pt.bucket}-${idx}`} className="flex-1 min-w-0 flex flex-col items-center gap-1 group" title={`${pt.bucket}: ${v.toLocaleString()}`}>
                <div className="w-full flex items-end justify-center h-28">
                  <div
                    className="w-full max-w-[18px] rounded-t bg-[var(--accent)] opacity-80 group-hover:opacity-100 transition-opacity"
                    style={{ height: `${hPct}%` }}
                  />
                </div>
                {idx % Math.max(1, Math.floor(points.length / 6)) === 0 && (
                  <span className="text-[10px] text-[var(--muted)] truncate max-w-full">{pt.bucket}</span>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

/** Warns when a gateway that charges another currency has no usable rate
 *  (it then stops taking payments) or its rate expires within 2 days. */
function FxRateWarning() {
  const { data } = useQuery<FxRatesResponse>({
    queryKey: ['fx-rates'],
    queryFn: () => api.get<FxRatesResponse>('/admin/finance/fx-rates'),
    refetchInterval: 300000,
  });
  if (!data) return null;
  const now = Date.now();
  const maxAgeMs = data.maxAgeHours * 3600_000;
  const problems: string[] = [];
  for (const g of data.gateways) {
    if (g.chargeCurrency === 'LKR') continue;
    const rate = data.rates.find((r) => r.currency === g.chargeCurrency);
    if (!rate) problems.push(`${g.displayName} has no ${g.chargeCurrency} rate, so it isn't taking payments.`);
    else if (rate.stale) problems.push(`${g.displayName}'s ${g.chargeCurrency} rate is too old, so it isn't taking payments.`);
    else if (rate.staleSoon ?? now - new Date(rate.setAt).getTime() > maxAgeMs - 48 * 3600_000) {
      problems.push(`${g.displayName}'s ${g.chargeCurrency} rate expires within 2 days.`);
    }
  }
  if (problems.length === 0) return null;
  return (
    <Link href="/finance?tab=fx" className="mb-4 flex items-start gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-[13px] text-amber-900">
      <AlertTriangle className="h-4 w-4 mt-0.5 shrink-0" />
      <span>{problems.join(' ')} Set a new exchange rate in Finance.</span>
    </Link>
  );
}

export default function DashboardPage() {
  const { data, isLoading, isError } = useQuery<PlatformAnalytics>({
    queryKey: ['adminAnalytics'],
    queryFn: () => api.get<PlatformAnalytics>('/admin/analytics'),
    refetchInterval: 30000,
  });

  if (isLoading) {
    return (
      <Shell>
        <div className="flex h-full items-center justify-center">
          <Loader2 className="h-8 w-8 animate-spin text-[var(--muted)]" />
        </div>
      </Shell>
    );
  }

  if (isError || !data) {
    return (
      <Shell>
        <div className="p-8 text-[var(--accent)] font-medium">Failed to load analytics</div>
      </Shell>
    );
  }

  const kpis = [
    { label: 'Total Travellers', value: data.totalUsers, icon: Users, color: 'text-blue-400', bg: 'bg-blue-400/10' },
    { label: 'Registered Vendors', value: data.totalVendors, icon: Store, color: 'text-emerald-400', bg: 'bg-emerald-400/10' },
    { label: 'Offers Claimed', value: data.totalClaims, icon: Ticket, color: 'text-purple-400', bg: 'bg-purple-400/10' },
    { label: 'Reviews Written', value: data.totalReviews, icon: Star, color: 'text-amber-400', bg: 'bg-amber-400/10' },
  ];

  return (
    <Shell>
      <div className="p-6 md:p-8 max-w-7xl mx-auto w-full">
        <header className="mb-10">
          <h1 className="text-3xl font-bold tracking-tight text-[color:var(--ink)] mb-2">{BRAND_NAME} HQ</h1>
          <p className="text-[var(--muted)] text-sm md:text-base max-w-2xl">
            Real-time platform metrics and top-level activity overview.
          </p>
        </header>

        <OpsAttentionPanel />
        <MoneyStrip />
        <GrowthChartsSection />
        <div className="mt-6 grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4 md:gap-6">
          {kpis.map((kpi, i) => {
            const Icon = kpi.icon;
            return (
              <div key={i} className="relative group overflow-hidden rounded-2xl panel p-6 hover:border-[color:var(--accent)] transition-colors">
                <div className="flex items-center justify-between mb-4">
                  <div className={`p-3 rounded-xl ${kpi.bg}`}>
                    <Icon className={`h-6 w-6 ${kpi.color}`} />
                  </div>
                </div>
                <div className="flex flex-col gap-1">
                  <span className="text-4xl font-bold text-[color:var(--ink)] tracking-tight">
                    {kpi.value.toLocaleString()}
                  </span>
                  <span className="text-sm font-medium text-[var(--muted)]">
                    {kpi.label}
                  </span>
                </div>
                
                {/* Subtle gradient glow effect */}
                <div className={`absolute -inset-x-4 -bottom-4 h-12 bg-gradient-to-t ${kpi.bg.replace('/10', '/0')} to-transparent opacity-0 group-hover:opacity-100 transition-opacity blur-xl`} />
              </div>
            );
          })}
        </div>

        <div className="mt-12 grid grid-cols-1 md:grid-cols-2 gap-6">
            {/* Quick Actions / Shortcuts */}
            <div className="rounded-2xl panel p-6 flex flex-col">
              <h2 className="text-lg font-semibold text-[color:var(--ink)] mb-4">Quick Actions</h2>
              <div className="flex flex-col gap-2 flex-grow">
                <Link href="/queue" className="flex items-center justify-between p-4 rounded-xl bg-black/[0.04] hover:bg-black/[0.08] transition-colors group">
                  <span className="text-sm font-medium text-[color:var(--ink)]">Review Pending Vendors</span>
                  <ArrowRight className="h-4 w-4 text-[var(--muted)] group-hover:text-[color:var(--ink)] transition-colors" />
                </Link>
                <Link href="/access-grants" className="flex items-center justify-between p-4 rounded-xl bg-black/[0.04] hover:bg-black/[0.08] transition-colors group">
                  <span className="text-sm font-medium text-[color:var(--ink)]">Manage Profile Grants</span>
                  <ArrowRight className="h-4 w-4 text-[var(--muted)] group-hover:text-[color:var(--ink)] transition-colors" />
                </Link>
                <Link href="/local-guide" className="flex items-center justify-between p-4 rounded-xl bg-black/[0.04] hover:bg-black/[0.08] transition-colors group">
                  <span className="text-sm font-medium text-[color:var(--ink)]">Train Local Guide AI</span>
                  <ArrowRight className="h-4 w-4 text-[var(--muted)] group-hover:text-[color:var(--ink)] transition-colors" />
                </Link>
              </div>
            </div>

            {/* Platform Security */}
            <SecuritySettingsPanel />

            <PhoneCodeLimitsPanel />

            <MessagingChannelsPanel />

            <MatchingSettingsPanel />
        </div>

      </div>
    </Shell>
  );
}

function SecuritySettingsPanel() {
  const { data, isError, refetch } = useQuery<{ rateLimitRPM: number }>({
    queryKey: ['adminSettings'],
    queryFn: () => api.get<{ rateLimitRPM: number }>('/admin/settings'),
  });
  // The slider moves a local value while dragged and saves once on release
  // (pointer up, key up, blur): each save is a PUT and an audit-log entry.
  const [draft, setDraft] = useState<number | null>(null);

  const updateSettings = useMutation({
    mutationFn: (rpm: number) => api.put('/admin/settings', { rateLimitRPM: rpm }),
    // Drop the local value once the saved one is back, unless it moved again meanwhile.
    onSuccess: async (_res, saved) => { await refetch(); setDraft((d) => (d === saved ? null : d)); },
    onError: (_err, saved) => setDraft((d) => (d === saved ? null : d)),
  });

  if (!data) return (
    <div className="rounded-2xl panel p-6 flex items-center justify-center">
      {isError
        ? <InlineErrorBanner className="w-full" message="Couldn't load the rate limit setting." onRetry={() => refetch()} />
        : <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />}
    </div>
  );

  const rpm = draft ?? data.rateLimitRPM;
  const commit = () => {
    if (draft !== null && draft !== data.rateLimitRPM && !updateSettings.isPending) updateSettings.mutate(draft);
  };

  return (
    <div className="rounded-2xl panel p-6 flex flex-col">
      <div className="flex items-center justify-between mb-2">
        <h2 className="text-lg font-semibold text-[color:var(--ink)]">Platform Security</h2>
        {updateSettings.isPending && <Loader2 className="h-4 w-4 animate-spin text-[var(--muted)]" />}
      </div>
      <p className="text-sm text-[var(--muted)] mb-6">
        Adjust the global API rate limit (requests per minute per IP address) in real-time to defend against traffic spikes or abuse.
      </p>

      <div className="flex-grow flex flex-col justify-center">
        <div className="flex justify-between items-end mb-3">
          <label className="text-sm font-medium text-[var(--accent)]">Global API Rate Limit</label>
          <span className="text-xl font-bold text-[color:var(--ink)] tracking-tight">{rpm} <span className="text-sm font-normal text-[var(--muted)]">RPM</span></span>
        </div>
        <div className="flex items-center gap-4">
          <input 
            type="range" 
            min="10" 
            max="1000" 
            step="10"
            value={rpm}
            onChange={(e) => setDraft(parseInt(e.target.value, 10))}
            onPointerUp={commit}
            onKeyUp={commit}
            onBlur={commit}
            className="w-full accent-emerald-500 bg-black/10 h-2 rounded-lg appearance-none cursor-pointer"
          />
        </div>
        <div className="flex justify-between text-xs text-[var(--muted)] mt-2 font-medium uppercase tracking-wider">
          <span>Strict (10)</span>
          <span>Permissive (1000)</span>
        </div>
        {updateSettings.isError && (
          <p className="mt-3 text-sm font-medium text-rose-400">Couldn&apos;t save the rate limit: {(updateSettings.error as Error).message}</p>
        )}
      </div>
    </div>
  );
}

// Daily limits on phone-verification codes: each one is a paid SMS or
// WhatsApp message, so a flood of fake sign-ups can't run up the bill.
// Sri Lankan numbers (text.lk) and foreign ones (Twilio — dearer, and where
// SMS fraud aims) have separate limits. Super-admins change them; other
// admins see the usage.
function PhoneCodeLimitsPanel() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const { data, isError, refetch } = useQuery<AdminPhoneCodeSettings>({
    queryKey: ['admin-phone-codes'],
    queryFn: () => api.get<AdminPhoneCodeSettings>('/admin/settings/phone-codes'),
    refetchInterval: 60000,
  });
  const [lk, setLk] = useState('');
  const limits = useRequiredFields();
  const [other, setOther] = useState('');
  useEffect(() => {
    if (data) {
      setLk(String(data.limitSriLanka));
      setOther(String(data.limitOther));
    }
  }, [data?.limitSriLanka, data?.limitOther]); // eslint-disable-line react-hooks/exhaustive-deps

  const save = useMutation({
    mutationFn: () =>
      api.put<AdminPhoneCodeSettings>('/admin/settings/phone-codes', { limitSriLanka: Number(lk), limitOther: Number(other) }),
    onSuccess: (saved) => {
      qc.setQueryData(['admin-phone-codes'], saved);
      qc.invalidateQueries({ queryKey: ['admin-notifications'] });
    },
  });

  if (!data) return (
    <div className="md:col-span-2 rounded-2xl panel p-6 flex items-center justify-center">
      {isError
        ? <InlineErrorBanner className="w-full" message="Couldn't load the phone verification limits." onRetry={() => refetch()} />
        : <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />}
    </div>
  );

  const valid = (v: string) => /^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 100000;
  const limitRule = (v: string) => (v.trim() === '' ? 'Enter a daily limit' : valid(v) ? null : 'Use a whole number from 1 to 100,000');
  const changed = lk !== String(data.limitSriLanka) || other !== String(data.limitOther);
  const canEdit = !!me?.isSuperAdmin;

  return (
    <div className="md:col-span-2 rounded-2xl panel p-6">
      <h2 className="text-lg font-semibold text-[color:var(--ink)] mb-2">Phone verification codes</h2>
      <p className="text-sm text-[var(--muted)] mb-6">
        Each code is a paid SMS or WhatsApp message. When a daily limit is reached, new codes pause until the
        24-hour window clears; people can still use the app. You&apos;ll get a bell alert at 80%.
      </p>
      <form className="grid grid-cols-1 md:grid-cols-2 gap-6"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (!canEdit || !changed || save.isPending) return;
          if (limits.check({ limitLk: limitRule(lk), limitOther: limitRule(other) })) save.mutate();
        }}>
        <UsageRow label="Sri Lankan numbers" via="SMS by text.lk, or WhatsApp" sent={data.sentSriLanka} limit={data.limitSriLanka}
          value={lk} onChange={(v) => { setLk(v); if (limitRule(v) === null) limits.clear('limitLk'); }} canEdit={canEdit}
          field="limitLk" error={limits.errors.limitLk} fieldProps={limits.fieldProps('limitLk')} />
        <UsageRow label="Foreign numbers" via="SMS by Twilio, or WhatsApp" sent={data.sentOther} limit={data.limitOther}
          value={other} onChange={(v) => { setOther(v); if (limitRule(v) === null) limits.clear('limitOther'); }} canEdit={canEdit}
          field="limitOther" error={limits.errors.limitOther} fieldProps={limits.fieldProps('limitOther')} />
        <div className="md:col-span-2 flex items-center justify-end gap-3">
          {save.isError && <span className="text-sm font-medium text-rose-400 mr-auto">{(save.error as Error).message}</span>}
          {save.isSuccess && !changed && <span className="text-sm font-medium text-emerald-400 mr-auto">Saved.</span>}
          {canEdit ? (
            <button type="submit" disabled={!changed || save.isPending}
              className="rounded-xl px-5 py-2.5 text-sm font-semibold text-white bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:cursor-not-allowed">
              {save.isPending ? 'Saving…' : 'Save limits'}
            </button>
          ) : (
            <span className="text-xs text-[var(--muted)] font-medium">Only super-admins can change these limits.</span>
          )}
        </div>
      </form>
    </div>
  );
}

function UsageRow({ label, via, sent, limit, value, onChange, canEdit, field, error, fieldProps }: {
  label: string;
  via: string;
  sent: number;
  limit: number;
  value: string;
  onChange: (v: string) => void;
  canEdit: boolean;
  field: string;
  error?: string;
  fieldProps: ReturnType<ReturnType<typeof useRequiredFields>['fieldProps']>;
}) {
  const pct = limit > 0 ? sent / limit : 0;
  const color = pct >= 1 ? '#e11d48' : pct >= 0.8 ? '#d97706' : '#10b981';
  return (
    <div>
      <div className="flex items-end justify-between mb-2">
        <span className="text-sm font-medium text-[var(--accent)]">
          {label} <span className="text-[var(--muted)] font-normal">· {via}</span>
        </span>
        <span className="text-sm text-[color:var(--ink)] font-semibold">
          {sent.toLocaleString()} <span className="text-[var(--muted)] font-normal">of {limit.toLocaleString()} in 24h</span>
        </span>
      </div>
      <div className="h-2 rounded-full bg-black/10 overflow-hidden">
        <div className="h-full rounded-full" style={{ width: `${Math.min(100, pct * 100)}%`, background: color }} />
      </div>
      {canEdit && (
        <label className="flex items-center gap-2 mt-3 text-xs text-[var(--muted)] font-medium">
          Daily limit
          <input type="number" min={1} max={100000} value={value} onChange={(e) => onChange(e.target.value)} {...fieldProps}
            className="w-28 rounded-lg bg-transparent border px-2.5 py-1.5 text-sm text-[color:var(--ink)] outline-none"
            style={{ borderColor: error ? '#e11d48' : 'rgba(255,255,255,0.1)' }} />
        </label>
      )}
      {canEdit && <FieldError id={fieldErrorId(field)} message={error} />}
    </div>
  );
}
