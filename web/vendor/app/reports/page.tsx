'use client';
import { ApiError, BRAND_NAME, downloadAuthed } from '@spotto/shared';

// Reports — weekly traffic, a 6-week trend against the category median,
// busiest hours and "What people look for" (top searches near you and busy
// time slots for your category). The numbers come from /vendor/reports and
// /vendor/insights/search-trends, which aggregate real traveller activity;
// category comparisons only appear once at least 5 approved businesses share
// the category (see Store.WeeklyProfileViews and vendor_insights.go).

import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Award, Clock, Download, Eye, MapPin, Navigation, Sparkles, Ticket, LucideIcon } from 'lucide-react';

import { PopularTimes, TrafficChart, TrendChart } from '@spotto/charts';
import type { DashboardBlob } from '@spotto/shared';
import { LoadError } from '../../components/load-error';
import Shell, { PlanLockedCard, RoleLockedCard, useBusiness, useMe } from '../../components/shell';
import BusinessPerformance from '../../components/business-performance';
import WhatPeopleLookFor from '../../components/what-people-look-for';
import PeoplePassingBy from '../../components/people-passing-by';
import { api } from '../../lib/api';

const ACCENT = '#0b6f86';

function hourLabel(h: number) {
  const ap = h >= 12 ? 'pm' : 'am';
  const h12 = h % 12 === 0 ? 12 : h % 12;
  return `${h12}${ap}`;
}

/** "2026-11" for last month (local time). */
function lastMonth() {
  const d = new Date();
  d.setDate(1);
  d.setMonth(d.getMonth() - 1);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
}

function dateRangeLabel() {
  const end = new Date();
  const start = new Date(end.getTime() - 6 * 86_400_000);
  const fmt = (d: Date) => d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  return `${fmt(start)} – ${fmt(end)}`;
}

export default function ReportsPage() {
  const { data: me } = useMe();
  const isStaff = me?.vendorRole === 'staff';
  const { data: business } = useBusiness();
  const [dealReportError, setDealReportError] = useState('');
  const { data: r, isError, refetch, isFetching } = useQuery<DashboardBlob>({
    queryKey: ['reports'],
    queryFn: () => api.get<DashboardBlob>('/vendor/reports'),
    enabled: !isStaff,
  });

  if (isStaff) {
    return (
      <Shell>
        <div className="mb-5">
          <h1 className="text-2xl font-extrabold font-display">Weekly report</h1>
        </div>
        <RoleLockedCard what="Reports" />
      </Shell>
    );
  }

  if (r?.analytics === 'none') {
    return (
      <Shell>
        <div className="mb-5">
          <h1 className="text-2xl font-extrabold font-display">Weekly report</h1>
        </div>
        <PlanLockedCard
          title="Reports come with a paid plan"
          body="See how many people find you on the map, open your profile and redeem your offers. Which numbers you see depends on your tier."
        />
      </Shell>
    );
  }
  const full = r?.analytics !== 'basic';
  // Until the report has loaded, KPIs read "—" rather than a real-looking 0.
  const count = (n?: number) => (r ? (n ?? 0).toLocaleString() : '—');

  const totals = r?.totals;
  const previous = r?.previousTotals;
  const wow = (cur?: number, prev?: number) => {
    if (cur == null || !prev) return undefined;
    const pct = Math.round(((cur - prev) / prev) * 100);
    return `${pct > 0 ? '+' : ''}${pct}% vs last week`;
  };

  const trend = r?.trend ?? [];
  const last = trend[trend.length - 1];
  const benchmark = !!r?.benchmarkAvailable && last?.cat != null;
  const vsCategoryPct = benchmark && last.cat! > 0 ? Math.round(((last.you - last.cat!) / last.cat!) * 100) : null;

  const popular = r?.popular ?? [];
  const peak = popular.reduce<{ h: number; v: number } | undefined>((best, p) => (p.v > (best?.v ?? 0) ? p : best), undefined);
  const peakLabel = peak ? hourLabel(peak.h) : '—';

  const town = business?.town ?? 'your area';
  const category = business?.category ?? 'business';

  const downloadCSV = () => {
    const headers = 'Day,Profile views,Redemptions\n';
    const rows = (r?.week ?? []).map((w) => `${w.day},${w.views},${w.redemptions}`).join('\n');
    const summary = totals
      ? '\n\nLast 7 days,This week,Previous week\n' +
        (Object.keys(totals) as (keyof typeof totals)[])
          .map((k) => `${k},${totals[k]},${previous?.[k] ?? 0}`)
          .join('\n')
      : '';
    const blob = new Blob([headers + rows + summary], { type: 'text/csv' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `spotto-weekly-report-${new Date().toISOString().slice(0, 10)}.csv`;
    a.click();
  };

  return (
    <Shell>
      <div className="flex flex-wrap items-start justify-between gap-3 mb-5">
        <div>
          <h1 className="text-2xl font-extrabold font-display">Weekly report</h1>
          <p className="text-muted font-semibold mt-0.5">
            {dateRangeLabel()} · {town} {category.toLowerCase()} category
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <button
            className="rounded-xl border border-line bg-white px-3.5 py-2.5 font-extrabold text-[13.5px] flex items-center gap-1.5 hover:border-accent transition-colors"
            onClick={downloadCSV}
          >
            <Download size={15} /> Export CSV
          </button>
          <button
            className="rounded-xl border border-line bg-white px-3.5 py-2.5 font-extrabold text-[13.5px] flex items-center gap-1.5 hover:border-accent transition-colors"
            onClick={() => window.print()}
          >
            <Download size={15} /> Export PDF
          </button>
          <button
            className="rounded-xl border border-line bg-white px-3.5 py-2.5 font-extrabold text-[13.5px] flex items-center gap-1.5 hover:border-accent transition-colors"
            title="Last month's monthly deals report: scanned visits, claims, busiest times"
            onClick={async () => {
              setDealReportError('');
              const m = lastMonth();
              try {
                await downloadAuthed(api, `/vendor/deal-report?month=${m}&format=csv`, `deals-report-${m}.csv`);
              } catch (e) {
                setDealReportError(e instanceof ApiError && e.status === 402
                  ? 'The monthly deals report comes with a paid plan or your free period for deals.'
                  : 'Couldn’t download the deals report. Try again.');
              }
            }}
          >
            <Download size={15} /> Deals report
          </button>
        </div>
      </div>
      {dealReportError && <p className="text-[12.5px] text-muted font-semibold -mt-3 mb-4">{dealReportError}</p>}

      {isError && !r && (
        <div className="mb-4">
          <LoadError what="your report" onRetry={() => refetch()} retrying={isFetching} />
        </div>
      )}

      <div className="grid grid-cols-2 lg:grid-cols-3 gap-4 mb-4">
        <StatCard icon={MapPin} label="Map appearances" value={count(totals?.impressions)}
          delta={wow(totals?.impressions, previous?.impressions)} />
        <StatCard icon={Eye} label="Profile views" value={count(totals?.profileViews)}
          delta={wow(totals?.profileViews, previous?.profileViews)} />
        <StatCard icon={Navigation} label="Direction taps" value={count(totals?.directions)}
          delta={wow(totals?.directions, previous?.directions)} />
        <StatCard icon={Ticket} label="Redemptions" value={count(totals?.redemptions)}
          delta={wow(totals?.redemptions, previous?.redemptions)} />
        {full && <StatCard icon={Clock} label="Peak hour" value={peakLabel} delta={!r ? undefined : peak ? 'busiest hour, last 30 days' : 'not enough visits yet'} />}
        {full && <StatCard icon={Award} label="vs category" value={vsCategoryPct == null ? '—' : `${vsCategoryPct > 0 ? '+' : ''}${vsCategoryPct}%`}
          delta={!r ? undefined : vsCategoryPct == null ? 'needs 5+ businesses in your category' : `profile views vs the median ${category.toLowerCase()}`} />}
      </div>

      <div className="space-y-4">
        {!full && (
          <div className="card p-5">
            <h2 className="font-extrabold text-[15px]">Daily traffic</h2>
            <p className="text-[12.5px] text-muted font-semibold mb-3">Profile views with redemptions · last 7 days</p>
            {r?.week && <TrafficChart data={r.week} accent={ACCENT} />}
            <p className="text-[12.5px] text-muted font-semibold mt-3">
              Busiest hours, category comparisons, search trends and business performance come with a higher tier.{' '}
              <a href="/subscription" className="text-accent font-extrabold">See your plan</a>
            </p>
          </div>
        )}
        {full && <>
        <BusinessPerformance />
        <div className="card p-5">
          <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
            <div>
              <h2 className="font-extrabold text-[15px]">Profile views vs your category</h2>
              <p className="text-[12.5px] text-muted font-semibold">Weekly profile views · last 6 weeks</p>
            </div>
            <div className="flex items-center gap-3 text-[12px] font-bold text-muted shrink-0">
              <span className="flex items-center gap-1.5"><span className="w-3 h-0.5 rounded-full bg-accent" /> You</span>
              {benchmark && (
                <span className="flex items-center gap-1.5"><span className="w-3 border-t-2" style={{ borderColor: '#9bb0ad', borderStyle: 'dashed' }} /> Category median</span>
              )}
            </div>
          </div>
          {r?.trend && <TrendChart data={r.trend} accent={ACCENT} />}
          {!benchmark && r && (
            <p className="text-[12.5px] text-muted font-semibold mt-2">
              Not enough businesses in your category on {BRAND_NAME} yet to compare fairly. The comparison appears once there are 5.
            </p>
          )}
          {vsCategoryPct != null && vsCategoryPct !== 0 && (
            <div className="rounded-xl bg-accent-tint p-3.5 flex gap-2.5 mt-3">
              <Sparkles size={16} className="text-accent shrink-0 mt-0.5" />
              <p className="text-[13px] font-semibold">
                This week you got <span className="font-extrabold">{Math.abs(vsCategoryPct)}% {vsCategoryPct >= 0 ? 'more' : 'fewer'} profile views</span> than
                the median {category.toLowerCase()} on {BRAND_NAME}.
                {peak ? <> Your busiest hour is around <span className="font-extrabold">{peakLabel}</span>, so an offer just before it can catch people deciding where to go.</> : null}
              </p>
            </div>
          )}
        </div>
        <WhatPeopleLookFor />
        <PeoplePassingBy />
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          <div className="card p-5">
            <h2 className="font-extrabold text-[15px]">Daily traffic</h2>
            <p className="text-[12.5px] text-muted font-semibold mb-3">Profile views with redemptions · last 7 days</p>
            {r?.week && <TrafficChart data={r.week} accent={ACCENT} />}
          </div>
          <div className="card p-5">
            <h2 className="font-extrabold text-[15px]">Popular times</h2>
            <p className="text-[12.5px] text-muted font-semibold mb-3">Profile views, redemptions and check-ins by hour · last 30 days · peak {peakLabel}</p>
            {r?.popular && <PopularTimes data={r.popular} accent={ACCENT} />}
          </div>
        </div>
        </>}
      </div>
    </Shell>
  );
}

function StatCard({ icon: Icon, label, value, delta }: { icon: LucideIcon; label: string; value: string; delta?: string }) {
  return (
    <div className="card p-4">
      <p className="text-[12px] text-muted font-extrabold flex items-center gap-1.5 mb-1.5">
        <Icon size={13} /> {label}
      </p>
      <p className="text-[22px] font-extrabold leading-tight">{value}</p>
      {delta && <p className="text-[11.5px] text-muted font-bold mt-0.5">{delta}</p>}
    </div>
  );
}
