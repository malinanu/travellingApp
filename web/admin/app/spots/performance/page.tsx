'use client';

// Business performance: one spot's numbers in plain words, for a sales
// visit. Works for any spot, whether or not a business has signed up, so
// the team can show an owner how their place already does on Spotto.
// Counts are deduped on the server: repeat views or taps by one person
// within the counting window count once. Print or save as PDF from the
// browser; the admin chrome is hidden in print.
// /spots/performance?spot=<id>&days=30

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Printer } from 'lucide-react';
import Link from 'next/link';
import { usePathname, useRouter, useSearchParams } from 'next/navigation';
import { Suspense, useState } from 'react';

import { BRAND_NAME } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../../components/shell';
import { InlineErrorBanner } from '../../../components/route-status';
import { api } from '../../../lib/api';

const GREEN = '#059669';
const RED = '#e11d48';
const DAY_CHOICES = [7, 30, 90] as const;

interface Totals {
  impressions: number;
  profileViews: number;
  uniqueVisitors: number;
  directions: number;
  calls: number;
  websites: number;
  socials: number;
  offerViews: number;
  actions: number;
}

interface Performance {
  place: { id: string; name: string; category: string; town: string; address: string; hidden: boolean; merged: boolean };
  vendor: { id: string; name: string; status: string; tier?: string } | null;
  registered: boolean;
  period: { days: number; from: string; to: string };
  totals: Totals;
  previousTotals: Totals;
  daily: ({ day: string } & Omit<Totals, 'actions'>)[];
  peers: { available: boolean; category: string; radiusKm: number; peers: number; medianViews: number; medianActions: number; beatsViewsPct: number; beatsActionsPct: number };
  area: { radiusKm: number; minShown: number; hidden: boolean; people: number; personDays: number };
  dedupeMinutes: number;
  generatedAt: string;
}

export default function PerformancePage() {
  return (
    <Shell>
      <Suspense>
        <Report />
      </Suspense>
    </Shell>
  );
}

const fmt = (n: number) => n.toLocaleString();
const fmtDay = (d: string) => new Date(`${d}T00:00:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

function change(now: number, before: number): { text: string; color?: string } {
  if (before === 0) return now === 0 ? { text: 'no change' } : { text: 'new this period', color: GREEN };
  const pct = Math.round(((now - before) / before) * 100);
  if (pct === 0) return { text: 'no change' };
  return pct > 0 ? { text: `up ${pct}%`, color: GREEN } : { text: `down ${-pct}%`, color: RED };
}

function Report() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const id = params.get('spot') ?? '';
  const daysParam = Number(params.get('days'));
  const days = (DAY_CHOICES as readonly number[]).includes(daysParam) ? daysParam : 30;
  const setDays = (d: number) => router.replace(`${pathname}?spot=${encodeURIComponent(id)}&days=${d}`, { scroll: false });

  const { data, isLoading, isError } = useQuery<Performance>({
    queryKey: ['admin-place-performance', id, days],
    queryFn: () => api.get<Performance>(`/admin/places/${encodeURIComponent(id)}/performance?days=${days}`),
    enabled: !!id,
  });

  if (!id) return <div className="panel p-6"><InlineErrorBanner message="Open this report from a spot on the Spots page." /></div>;
  if (isError) return <div className="panel p-6"><InlineErrorBanner message="Couldn't load this report." /></div>;
  if (isLoading || !data) return <div className="panel p-10 text-center text-muted font-semibold">Loading…</div>;

  const t = data.totals;
  const p = data.previousTotals;
  const taps = t.calls + t.directions + t.websites + t.socials;
  const headline = data.registered
    ? `${data.place.name} was opened ${fmt(t.profileViews)} times by ${fmt(t.uniqueVisitors)} people on ${BRAND_NAME} in the last ${data.period.days} days.`
    : `${data.place.name} isn't on ${BRAND_NAME} as a business yet, and people still opened it ${fmt(t.profileViews)} times in the last ${data.period.days} days.`;

  return (
    <div className="max-w-4xl mx-auto space-y-4 print:max-w-none print:space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3 print:hidden">
        <Link href={`/spots?spot=${encodeURIComponent(id)}`} className="text-[12.5px] font-bold flex items-center gap-1 text-muted">
          <ArrowLeft size={13} /> Back to spot
        </Link>
        <div className="flex flex-wrap items-center gap-1.5">
          {DAY_CHOICES.map((d) => (
            <button key={d} className="btn py-1 px-2.5 text-[11.5px]" aria-pressed={days === d} onClick={() => setDays(d)}>
              {d} days
            </button>
          ))}
          <button className="btn btn-primary py-1 px-3 text-[12px] flex items-center gap-1.5" onClick={() => window.print()}>
            <Printer size={12} /> Print or save as PDF
          </button>
        </div>
      </div>

      <div className="panel p-6">
        <p className="text-[11px] font-bold uppercase tracking-wide text-muted">{BRAND_NAME} business performance</p>
        <h1 className="text-2xl font-bold mt-1">{data.place.name}</h1>
        <p className="text-[13px] text-muted font-semibold">
          {[data.place.category, data.place.town].filter(Boolean).join(' · ')}
          {' · '}{fmtDay(data.period.from)} to {fmtDay(data.period.to)}
        </p>
        <p className="text-[16px] font-semibold mt-4">{headline}</p>
        {taps > 0 && (
          <p className="text-[14px] mt-2">
            They tapped to call, get directions or open the website or socials {fmt(taps)} times.
          </p>
        )}
        {data.place.hidden && <p className="text-[12px] font-semibold mt-2" style={{ color: RED }}>This spot is hidden from the app right now.</p>}
      </div>

      <div className="grid grid-cols-2 md:grid-cols-4 gap-3 print:grid-cols-4">
        <Stat label="Profile views" now={t.profileViews} before={p.profileViews} />
        <Stat label="Different people" now={t.uniqueVisitors} before={p.uniqueVisitors} />
        <Stat label="Number taps" now={t.calls} before={p.calls} />
        <Stat label="Directions" now={t.directions} before={p.directions} />
        <Stat label="Website taps" now={t.websites} before={p.websites} />
        <Stat label="Social taps" now={t.socials} before={p.socials} />
        <Stat label="Seen on the map or in lists" now={t.impressions} before={p.impressions} />
        <Stat label="Offer views" now={t.offerViews} before={p.offerViews} />
      </div>
      <p className="text-[11.5px] text-muted font-semibold -mt-1">Changes compare with the {data.period.days} days before.</p>

      <Trend daily={data.daily} />

      <div className="grid md:grid-cols-2 gap-3 print:grid-cols-2">
        <div className="panel p-5">
          <h2 className="text-[14px] font-bold">{BRAND_NAME} users nearby</h2>
          {data.area.hidden ? (
            <p className="text-[13px] mt-2">
              Fewer than {data.area.minShown} {BRAND_NAME} users were within about {data.area.radiusKm} km in this period, so we don&rsquo;t show a number yet.
            </p>
          ) : (
            <>
              <p className="text-3xl font-bold mt-2">{fmt(data.area.people)}</p>
              <p className="text-[13px] mt-1">
                {BRAND_NAME} users opened the app within about {data.area.radiusKm} km of this spot in these {data.period.days} days
                ({fmt(data.area.personDays)} person-days). These are people you could reach with an offer on {BRAND_NAME}.
              </p>
            </>
          )}
          <p className="text-[11px] text-muted font-semibold mt-2">Only counts travellers who allow usage analytics. Numbers under {data.area.minShown} are hidden.</p>
        </div>
        <div className="panel p-5">
          <h2 className="text-[14px] font-bold">Compared with similar spots</h2>
          {data.peers.available ? (
            <p className="text-[13px] mt-2">
              Out of {data.peers.peers} other {data.peers.category || 'similar'} spots within {data.peers.radiusKm} km, this spot got more profile views than {data.peers.beatsViewsPct}% and more taps than {data.peers.beatsActionsPct}%.
              A typical spot nearby got {fmt(Math.round(data.peers.medianViews))} views and {fmt(Math.round(data.peers.medianActions))} taps.
            </p>
          ) : (
            <p className="text-[13px] mt-2">There aren&rsquo;t enough similar spots nearby to compare fairly yet.</p>
          )}
        </div>
      </div>

      <div className="panel p-5 print:hidden">
        <h2 className="text-[14px] font-bold">{data.registered ? `Business on ${BRAND_NAME}` : `Not on ${BRAND_NAME} as a business yet`}</h2>
        <p className="text-[13px] mt-1">
          {data.vendor
            ? <>Linked business: <span className="font-semibold">{data.vendor.name}</span>{data.vendor.status && ` · ${data.vendor.status}`}{data.vendor.tier && ` · ${data.vendor.tier} plan`}</>
            : 'No business has claimed this spot. Signing up lets the owner add offers and see these numbers themselves.'}
        </p>
      </div>

      <CountingRule minutes={data.dedupeMinutes} />
      <p className="text-[11px] text-muted font-semibold">Made {new Date(data.generatedAt).toLocaleString()}.</p>
    </div>
  );
}

function Stat({ label, now, before }: { label: string; now: number; before: number }) {
  const c = change(now, before);
  return (
    <div className="panel p-4 print:break-inside-avoid">
      <p className="text-[11.5px] text-muted font-bold">{label}</p>
      <p className="text-2xl font-bold mt-1">{fmt(now)}</p>
      <p className="text-[11.5px] font-semibold" style={{ color: c.color }}>{c.text}</p>
    </div>
  );
}

// Daily profile views as bars, with taps as a darker part of each bar.
function Trend({ daily: raw }: { daily: Performance['daily'] }) {
  const daily = raw.map((d) => ({ ...d, actions: d.calls + d.directions + d.websites + d.socials }));
  const max = Math.max(1, ...daily.map((d) => Math.max(d.profileViews, d.actions)));
  return (
    <div className="panel p-5 print:break-inside-avoid">
      <h2 className="text-[14px] font-bold">Profile views each day</h2>
      <div className="flex items-end gap-[2px] h-32 mt-3" role="img" aria-label="Profile views and taps each day">
        {daily.map((d) => (
          <div key={d.day} className="flex-1 flex flex-col justify-end h-full" title={`${fmtDay(d.day)}: ${d.profileViews} views, ${d.actions} taps`}>
            <div style={{ height: `${(d.profileViews / max) * 100}%`, background: 'var(--accent, #2563eb)', opacity: 0.35, minHeight: d.profileViews ? 2 : 0 }} />
            <div style={{ height: `${(d.actions / max) * 100}%`, background: 'var(--accent, #2563eb)', minHeight: d.actions ? 2 : 0 }} />
          </div>
        ))}
      </div>
      <div className="flex justify-between text-[11px] text-muted font-semibold mt-1">
        <span>{daily.length ? fmtDay(daily[0].day) : ''}</span>
        <span>Light: views · Dark: taps</span>
        <span>{daily.length ? fmtDay(daily[daily.length - 1].day) : ''}</span>
      </div>
    </div>
  );
}

function CountingRule({ minutes }: { minutes: number }) {
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'settings.manage_limits');
  const qc = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(String(minutes));
  const save = useMutation({
    mutationFn: (m: number) => api.put('/admin/settings/analytics', { dedupeMinutes: m }),
    onSuccess: () => { setEditing(false); qc.invalidateQueries({ queryKey: ['admin-place-performance'] }); },
  });
  const rule = minutes > 0
    ? `Repeat views and taps by the same person within ${minutes} minutes count once.`
    : 'Every view and tap counts, including repeats by the same person.';

  if (editing) {
    const n = Number(value);
    const valid = Number.isInteger(n) && n >= 0 && n <= 1440;
    return (
      <form className="panel p-4 flex flex-wrap items-center gap-2 text-[12.5px] print:hidden"
        onSubmit={(e) => { e.preventDefault(); if (valid) save.mutate(n); }}>
        <label htmlFor="dedupe-minutes" className="font-semibold">Count repeats by one person once within</label>
        <input id="dedupe-minutes" className="input w-20 py-1" inputMode="numeric" value={value} onChange={(e) => setValue(e.target.value)} />
        <span className="font-semibold">minutes (0 counts everything). Applies to new views and taps.</span>
        <button type="button" className="btn py-1 px-3" onClick={() => setEditing(false)}>Cancel</button>
        <button type="submit" className="btn btn-primary py-1 px-3" disabled={!valid || save.isPending}>Save</button>
        {save.isError && <span style={{ color: RED }} className="font-semibold">Couldn&rsquo;t save. Try again.</span>}
      </form>
    );
  }
  return (
    <p className="text-[11.5px] text-muted font-semibold">
      {rule}{' '}
      {canEdit && (
        <button className="underline font-bold print:hidden" onClick={() => { setValue(String(minutes)); setEditing(true); }}>Change</button>
      )}
    </p>
  );
}
