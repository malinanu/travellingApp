'use client';

// Business performance (Advanced Analytics): unique visitors, number and
// website taps, directions, how this place compares with similar places
// nearby and how many people were around it, from /vendor/performance.
// Repeat taps from one person within a few minutes count once.

import { useQuery } from '@tanstack/react-query';
import { BRAND_NAME } from '@spotto/shared';
import { api } from '../lib/api';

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
  period: { days: number; from: string; to: string };
  totals: Totals;
  previousTotals: Totals;
  peers: { available: boolean; category: string; radiusKm: number; peers: number; medianViews: number; medianActions: number; beatsViewsPct: number; beatsActionsPct: number };
  area: { radiusKm: number; minShown: number; hidden: boolean; people: number; personDays: number };
  dedupeMinutes: number;
}

const fmt = (n: number) => n.toLocaleString();

function change(now: number, before: number) {
  if (before === 0) return now === 0 ? 'no change' : 'new this month';
  const pct = Math.round(((now - before) / before) * 100);
  return pct === 0 ? 'no change' : `${pct > 0 ? 'up' : 'down'} ${Math.abs(pct)}% vs the month before`;
}

export default function BusinessPerformance() {
  const { data } = useQuery<Performance>({
    queryKey: ['vendor-performance'],
    queryFn: () => api.get<Performance>('/vendor/performance?days=30'),
  });
  if (!data) return null;
  const t = data.totals;
  const p = data.previousTotals;
  const cells: [string, number, number][] = [
    ['Unique visitors', t.uniqueVisitors, p.uniqueVisitors],
    ['Number taps', t.calls, p.calls],
    ['Website taps', t.websites, p.websites],
    ['Direction taps', t.directions, p.directions],
  ];
  return (
    <div className="card p-5">
      <h2 className="font-extrabold text-[15px]">Business performance</h2>
      <p className="text-[12.5px] text-muted font-semibold mb-3">
        Last {data.period.days} days · repeat taps from one person within {data.dedupeMinutes} minutes count once
      </p>
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3 mb-3">
        {cells.map(([label, now, before]) => (
          <div key={label} className="rounded-xl border border-line p-3">
            <p className="text-[12px] text-muted font-extrabold">{label}</p>
            <p className="text-[20px] font-extrabold leading-tight">{fmt(now)}</p>
            <p className="text-[11.5px] text-muted font-bold">{change(now, before)}</p>
          </div>
        ))}
      </div>
      <p className="text-[13px] font-semibold">
        {data.peers.available
          ? `Out of ${data.peers.peers} other ${data.peers.category || 'similar'} places within ${data.peers.radiusKm} km, you got more profile views than ${data.peers.beatsViewsPct}% and more taps than ${data.peers.beatsActionsPct}%.`
          : 'There aren’t enough similar places nearby to compare yet.'}
      </p>
      <p className="text-[13px] font-semibold mt-1.5">
        {data.area.hidden
          ? `Fewer than ${data.area.minShown} ${BRAND_NAME} users were within about ${data.area.radiusKm} km, so we don’t show a number yet.`
          : `${fmt(data.area.people)} ${BRAND_NAME} users opened the app within about ${data.area.radiusKm} km of you. You can reach them with an offer.`}
      </p>
    </div>
  );
}
