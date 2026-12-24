'use client';

// "What people look for" on the Reports page: top searches near the
// business and the busiest time slots for its category, from
// GET /vendor/insights/search-trends (a nightly rollup of the last 30 days).
// The server only sends searches made at least 5 times and only compares
// with a category once 5 businesses share it, so nothing here points to one
// traveller or one competitor.

import { useQuery } from '@tanstack/react-query';
import { Clock, Search, Sparkles } from 'lucide-react';

import { BRAND_NAME } from '@spotto/shared';
import type { SearchTrends, SlotStat, TrendSlot } from '@spotto/shared';
import { api } from '../lib/api';

const total = (s?: SlotStat | null) => (s ? s.impressions + s.profileViews + s.directions : 0);

function searchesHeading(t: SearchTrends, cat: string) {
  switch (t.searches.scope) {
    case 'area_category':
      return `Searches near ${t.searches.areaName} that turned up ${cat} places`;
    case 'area':
      return `What people searched for near ${t.searches.areaName}`;
    case 'country_category':
      return `Searches across Sri Lanka that turned up ${cat} places`;
    case 'country':
      return 'What people searched for across Sri Lanka';
    default:
      return 'Top searches near you';
  }
}

function slotsHeading(t: SearchTrends, cat: string) {
  if (t.comparison === 'area') return `Busiest times for ${cat} places near ${t.areaName}`;
  if (t.comparison === 'country') return `Busiest times for ${cat} places across Sri Lanka`;
  return 'Your busiest times';
}

export default function WhatPeopleLookFor() {
  const { data: t, isLoading } = useQuery<SearchTrends>({
    queryKey: ['search-trends'],
    queryFn: () => api.get<SearchTrends>('/vendor/insights/search-trends'),
  });

  if (isLoading || !t) {
    return (
      <div className="card p-5">
        <h2 className="font-extrabold text-[15px]">What people look for</h2>
        <p className="text-[12.5px] text-muted font-semibold mt-1">{isLoading ? 'Loading…' : 'Not available right now.'}</p>
      </div>
    );
  }

  const cat = (t.categoryLabel || 'similar').toLowerCase();
  const compared = t.comparison !== 'none';
  const slotValue = (s: TrendSlot) => (compared ? total(s.category) : total(s.you));
  const maxBlock = Math.max(1, ...t.blocks.map(slotValue));
  const maxDay = Math.max(1, ...t.days.map(slotValue));
  const busiest = t.blocks.find((b) => b.id === t.busiestBlock);
  const terms = t.searches.terms;
  const maxTerm = Math.max(1, ...terms.map((x) => x.searches));

  return (
    <div className="card p-5">
      <div className="flex items-start justify-between mb-4">
        <div>
          <h2 className="font-extrabold text-[15px]">What people look for</h2>
          <p className="text-[12.5px] text-muted font-semibold">
            Last {t.windowDays} days · updated every night
          </p>
        </div>
      </div>

      {busiest && (
        <div className="rounded-xl bg-accent-tint p-3.5 flex gap-2.5 mb-4">
          <Sparkles size={16} className="text-accent shrink-0 mt-0.5" />
          <p className="text-[13px] font-semibold">
            {compared ? (
              <>
                <span className="font-extrabold">{busiest.label}</span> ({busiest.hours}) is the busiest time for {cat} places
                {t.comparison === 'area' ? ` near ${t.areaName}` : ' across Sri Lanka'}.
                {busiest.sharePct != null && (
                  <> You got <span className="font-extrabold">{busiest.sharePct}%</span> of the attention then.</>
                )}{' '}
                An offer that runs just before it can catch people while they decide where to go.
              </>
            ) : (
              <>
                People look at you most in the <span className="font-extrabold">{busiest.label.toLowerCase()}</span> ({busiest.hours}).
              </>
            )}
          </p>
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        <div>
          <h3 className="font-extrabold text-[13.5px] flex items-center gap-1.5 mb-2">
            <Search size={14} /> {searchesHeading(t, cat)}
          </h3>
          {terms.length === 0 ? (
            <p className="text-[12.5px] text-muted font-semibold">
              Not enough searches yet. We only show a search once at least {t.minSearches} people have made it, so no one&apos;s
              search can be traced back to them.
            </p>
          ) : (
            <ol className="space-y-1.5">
              {terms.map((x, i) => (
                <li key={x.term} className="flex items-center gap-2 text-[13px]">
                  <span className="w-5 text-muted font-bold text-right">{i + 1}</span>
                  <span className="flex-1 min-w-0">
                    <span className="font-bold">{x.term}</span>
                    <span className="block h-1.5 rounded-full bg-accent/20 mt-1">
                      <span className="block h-1.5 rounded-full bg-accent" style={{ width: `${(x.searches / maxTerm) * 100}%` }} />
                    </span>
                  </span>
                  <span className="text-muted font-bold text-[12px] w-16 text-right">{x.searches} searches</span>
                </li>
              ))}
            </ol>
          )}
          {terms.length > 0 && (
            <p className="text-[11.5px] text-muted font-semibold mt-2">
              If these match what you offer, use the same words in your profile, menu and offers so people find you.
            </p>
          )}
        </div>

        <div>
          <h3 className="font-extrabold text-[13.5px] flex items-center gap-1.5 mb-2">
            <Clock size={14} /> {slotsHeading(t, cat)}
          </h3>
          <div className="space-y-1.5">
            {t.blocks.map((b) => (
              <div key={b.id} className="flex items-center gap-2 text-[12.5px]">
                <span className="w-32 shrink-0">
                  <span className="font-bold">{b.label}</span>
                  <span className="block text-[11px] text-muted font-semibold">{b.hours}</span>
                </span>
                <span className="flex-1 h-2 rounded-full bg-accent/15">
                  <span className="block h-2 rounded-full bg-accent" style={{ width: `${(slotValue(b) / maxBlock) * 100}%` }} />
                </span>
                <span className="w-20 text-right text-muted font-bold">
                  {compared ? (b.sharePct == null ? '—' : `you ${b.sharePct}%`) : total(b.you)}
                </span>
              </div>
            ))}
          </div>
          <div className="grid grid-cols-7 gap-1.5 mt-4">
            {t.days.map((d) => (
              <div key={d.id} className="text-center">
                <div className="h-12 flex items-end justify-center">
                  <div className="w-4 rounded-t bg-accent" style={{ height: `${Math.max(4, (slotValue(d) / maxDay) * 100)}%`, opacity: slotValue(d) ? 1 : 0.25 }} />
                </div>
                <p className="text-[11px] font-bold mt-1">{d.label}</p>
                {compared && <p className="text-[10.5px] text-muted font-semibold">{d.sharePct == null ? '—' : `${d.sharePct}%`}</p>}
              </div>
            ))}
          </div>
          <p className="text-[11.5px] text-muted font-semibold mt-2">
            {compared
              ? `Map appearances, profile views and direction taps for ${t.businesses} ${cat} places${t.comparison === 'area' ? ` near ${t.areaName}` : ' in Sri Lanka'}, Sri Lanka time. "You" is your share of them.`
              : `Your map appearances, profile views and direction taps, Sri Lanka time. We'll compare you with other ${cat} places once at least ${t.minBusinesses} are on ${BRAND_NAME}.`}
          </p>
        </div>
      </div>
    </div>
  );
}
