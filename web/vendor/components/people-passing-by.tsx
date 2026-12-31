'use client';

// "People passing by" on the Reports page, from GET
// /vendor/insights/passers-by: how many different travellers came near the
// business in the last few days, how many stopped in, and an offer idea for
// the kind of traveller who passes most. Only travellers who turned on
// "Learn my taste" and Nearby alerts in the app are counted, and the server
// sends no number under its minimum, so nothing here points to one person.
// No buttons: the card only reads.

import { useQuery } from '@tanstack/react-query';
import { Footprints, Sparkles } from 'lucide-react';

import { ApiError } from '@spotto/shared';
import type { VendorPassersBy } from '@spotto/shared';
import { api } from '../lib/api';

function dayLabel(iso: string) {
  const d = new Date(iso + 'T00:00:00');
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

export default function PeoplePassingBy() {
  const { data: p, isLoading, error } = useQuery<VendorPassersBy>({
    queryKey: ['passers-by'],
    queryFn: () => api.get<VendorPassersBy>('/vendor/insights/passers-by'),
    retry: (n, err) => !(err instanceof ApiError && err.status === 402) && n < 2,
  });

  // Not in this plan, or turned off: the card isn't shown.
  if (error instanceof ApiError && error.status === 402) return null;
  if (p && !p.enabled) return null;

  if (isLoading || !p) {
    return (
      <div className="card p-5">
        <h2 className="font-extrabold text-[15px]">People passing by</h2>
        <p className="text-[12.5px] text-muted font-semibold mt-1">{isLoading ? 'Loading…' : 'Not available right now.'}</p>
      </div>
    );
  }

  return (
    <div className="card p-5">
      <h2 className="font-extrabold text-[15px]">People passing by</h2>
      <p className="text-[12.5px] text-muted font-semibold">
        {dayLabel(p.from)} to {dayLabel(p.to)} · travellers who share their visits
      </p>

      {p.passedBy == null ? (
        <p className="text-[13px] font-semibold text-muted mt-4">
          Fewer than {p.minPeople} travellers who share their visits came near you in these days. The numbers show once at least {p.minPeople} have.
        </p>
      ) : (
        <div className="grid grid-cols-2 gap-3 mt-4">
          <div className="rounded-xl bg-black/[0.03] dark:bg-white/[0.04] p-3.5">
            <div className="flex items-center gap-1.5 text-[12px] font-bold text-muted">
              <Footprints size={14} /> Passed by
            </div>
            <div className="text-2xl font-extrabold font-display mt-1">{p.passedBy}</div>
          </div>
          <div className="rounded-xl bg-black/[0.03] dark:bg-white/[0.04] p-3.5">
            <div className="text-[12px] font-bold text-muted">Stopped in</div>
            <div className="text-2xl font-extrabold font-display mt-1">{p.stoppedIn ?? `Under ${p.minPeople}`}</div>
          </div>
        </div>
      )}

      {p.topType && (
        <p className="text-[13px] font-semibold mt-4">
          Most were <span className="font-extrabold">{p.topType.label}</span> travellers ({p.topType.sharePct}%).
        </p>
      )}
      {p.offer && (
        <div className="rounded-xl bg-accent-tint p-3.5 flex gap-2.5 mt-3">
          <Sparkles size={16} className="text-accent shrink-0 mt-0.5" />
          <p className="text-[13px] font-semibold">
            Offer idea: <span className="font-extrabold">{p.offer.text}</span>
          </p>
        </div>
      )}
      {p.offerLocked && p.passedBy != null && (
        <p className="text-[12px] text-muted font-semibold mt-3">Offer ideas for the travellers who pass come with Advanced Analytics.</p>
      )}
    </div>
  );
}
