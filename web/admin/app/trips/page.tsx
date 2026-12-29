'use client';

// Trips & visitors: how the day planner scores places for visitors on a
// trip (platform_settings "matching_visitor", GET/PUT
// /admin/settings/matching-visitor) and how trips are being used
// (GET /admin/trips/analytics). Locals' matching stays on the Dashboard's
// Matching panel. Either half says "not available" if this server has no
// day planner or trip tables.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ApiError, errorMessage } from '@spotto/shared';
import type { AdminTripAnalytics, AdminVisitorMatchSettings, VisitorMatchConfig, VisitorMatchWeights } from '@spotto/shared';
import { useEffect, useState, type ReactNode } from 'react';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

export default function TripsPage() {
  return (
    <Shell>
      <div className="space-y-4 max-w-4xl">
        <div>
          <h1 className="text-xl font-bold">Trips &amp; visitors</h1>
          <p className="text-[13px] text-muted font-semibold">
            Visitors planning a trip get a day plan per stop: places to see and eat, slot by slot. These settings change how those picks are scored, with no app release.
          </p>
        </div>
        <TripAnalyticsPanel />
        <VisitorMatchingForm />
      </div>
    </Shell>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="panel p-5">
      <h2 className="text-[15px] font-bold mb-3">{title}</h2>
      {children}
    </section>
  );
}

function NotYet({ what }: { what: string }) {
  return <p className="text-[13px] text-muted font-semibold">{what} isn&apos;t available on this server.</p>;
}

const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

// ---------------------------------------------------------------- analytics

function Stat({ label, value }: { label: string; value: number }) {
  return (
    <div className="rounded-xl bg-black/[0.04] p-3">
      <p className="text-[11.5px] font-bold uppercase tracking-wide text-[var(--muted)]">{label}</p>
      <p className="mt-1 text-[20px] font-bold text-[color:var(--ink)] tabular-nums">{value.toLocaleString()}</p>
    </div>
  );
}

function TripAnalyticsPanel() {
  const { data, error, isLoading, refetch } = useQuery<AdminTripAnalytics>({
    queryKey: ['admin-trip-analytics'],
    queryFn: () => api.get<AdminTripAnalytics>('/admin/trips/analytics'),
    retry: (n, e) => !is404(e) && n < 2,
  });
  // Destination names for the top-destinations table, from the app's public
  // destination list; an id with no match (or if this fails) shows as is.
  const destinations = useQuery<{ destinations: { id: string; name: string }[] }>({
    queryKey: ['destination-names'],
    queryFn: () => api.get<{ destinations: { id: string; name: string }[] }>('/api/v1/destinations'),
    enabled: !!data?.available && data.topDestinations.length > 0,
    staleTime: 3600_000,
  });
  const destinationName = (id: string) => destinations.data?.destinations.find((d) => d.id === id)?.name || id;

  return (
    <Section title="Trip activity">
      {isLoading && <p className="text-[13px] text-muted font-semibold">Loading…</p>}
      {error && (is404(error) ? <NotYet what="Trip activity" /> : <InlineErrorBanner message="Couldn't load trip activity." onRetry={() => refetch()} />)}
      {data && !data.available && <NotYet what="Trip activity" />}
      {data?.available && (
        <>
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 mb-4">
            <Stat label="Trips created (7 days)" value={data.tripsCreated7d} />
            <Stat label="Trips created (30 days)" value={data.tripsCreated30d} />
            <Stat label="Trips on the road today" value={data.activeTripsToday} />
          </div>
          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div>
              <h3 className="text-[13px] font-bold mb-2">Top destinations (by trip stops)</h3>
              {data.topDestinations.length === 0 ? (
                <p className="text-[12px] text-muted font-semibold">No trip stops yet.</p>
              ) : (
                <table className="w-full text-[13px]">
                  <tbody>
                    {data.topDestinations.map((d) => (
                      <tr key={d.destinationId} className="border-t border-black/[0.06]">
                        <td className="py-1.5 font-semibold">{destinationName(d.destinationId)}</td>
                        <td className="py-1.5 text-right tabular-nums">{d.stops}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
            <div>
              <h3 className="text-[13px] font-bold mb-2">Picks vs skips by slot (30 days)</h3>
              {data.slotFeedback.length === 0 ? (
                <p className="text-[12px] text-muted font-semibold">No picks or skips yet.</p>
              ) : (
                <table className="w-full text-[13px]">
                  <thead>
                    <tr className="text-[11.5px] uppercase tracking-wide text-[var(--muted)]">
                      <th className="text-left font-bold pb-1">Slot</th>
                      <th className="text-right font-bold pb-1">Picks</th>
                      <th className="text-right font-bold pb-1">Skips</th>
                      <th className="text-right font-bold pb-1">Picked</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.slotFeedback.map((s) => {
                      const total = s.picks + s.skips;
                      return (
                        <tr key={s.slot} className="border-t border-black/[0.06]">
                          <td className="py-1.5 font-semibold">{s.slot}</td>
                          <td className="py-1.5 text-right tabular-nums">{s.picks}</td>
                          <td className="py-1.5 text-right tabular-nums">{s.skips}</td>
                          <td className="py-1.5 text-right tabular-nums">{total ? `${Math.round((s.picks / total) * 100)}%` : '—'}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              )}
            </div>
          </div>
        </>
      )}
    </Section>
  );
}

// ----------------------------------------------------------------- settings

type EditableWeight = 'highlight' | 'bestTime' | 'noRepeat' | 'distanceFromBase';
const weightRows: { key: EditableWeight; label: string; hint: string }[] = [
  { key: 'highlight', label: 'Highlight', hint: 'Boost for places staff marked as a must-see.' },
  { key: 'bestTime', label: 'Best time', hint: 'Boost when the slot is the place\u2019s best time of day.' },
  { key: 'noRepeat', label: 'No repeat', hint: 'Push down places already seen earlier in the trip.' },
  { key: 'distanceFromBase', label: 'Near the base', hint: 'Favour places close to where they stay that night.' },
];

/** Form state: numbers and lists kept as typed text. */
interface Draft {
  /** The config as loaded; fields the form doesn't show are sent back from here. */
  base: VisitorMatchConfig;
  enabled: boolean;
  weights: Record<EditableWeight, string>;
  slots: { id: string; time: string; occasions: string }[];
}

function draftFrom(c: VisitorMatchConfig): Draft {
  return {
    base: c,
    enabled: c.enabled,
    weights: {
      highlight: String(c.weights?.highlight ?? 0),
      bestTime: String(c.weights?.bestTime ?? 0),
      noRepeat: String(c.weights?.noRepeat ?? 0),
      distanceFromBase: String(c.weights?.distanceFromBase ?? 0),
    },
    slots: (c.slots ?? []).map((s) => ({ id: s.id, time: s.time, occasions: (s.occasions ?? []).join(', ') })),
  };
}

/** Turns the form into a config, or the first problem to fix. */
function configFrom(d: Draft): { config?: VisitorMatchConfig; error?: string } {
  const weights = { ...d.base.weights } as VisitorMatchWeights;
  for (const { key, label } of weightRows) {
    const raw = d.weights[key].trim();
    const n = raw === '' ? NaN : Number(raw);
    if (Number.isNaN(n) || n < 0 || n > 100) return { error: `${label} must be a number from 0 to 100.` };
    weights[key] = n;
  }
  const slots: VisitorMatchConfig['slots'] = [];
  for (const [i, s] of d.slots.entries()) {
    if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(s.time)) return { error: `${s.id}: time must look like 09:00.` };
    const occasions = s.occasions.split(',').map((o) => o.trim()).filter(Boolean);
    if (occasions.length === 0) return { error: `${s.id}: give at least one occasion.` };
    const bad = occasions.find((o) => !/^[a-z0-9_]+$/.test(o));
    if (bad) return { error: `${s.id}: "${bad}" isn't an occasion id (like occ_heritage).` };
    slots.push({ ...d.base.slots[i], id: s.id, time: s.time, occasions });
  }
  return { config: { ...d.base, enabled: d.enabled, weights, slots } };
}

/** The endpoint may answer {config, defaults} or a bare config. */
function unwrap(res: AdminVisitorMatchSettings | VisitorMatchConfig): VisitorMatchConfig {
  return 'config' in res ? res.config : res;
}

function VisitorMatchingForm() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'settings.edit');
  const { data, error, isLoading } = useQuery<VisitorMatchConfig>({
    queryKey: ['admin-matching-visitor'],
    queryFn: async () => unwrap(await api.get<AdminVisitorMatchSettings | VisitorMatchConfig>('/admin/settings/matching-visitor')),
    retry: (n, e) => !is404(e) && n < 2,
  });
  const [draft, setDraft] = useState<Draft | null>(null);
  useEffect(() => {
    if (data) setDraft(draftFrom(data));
  }, [data]);

  const save = useMutation({
    mutationFn: async (config: VisitorMatchConfig) =>
      unwrap(await api.put<AdminVisitorMatchSettings | VisitorMatchConfig>('/admin/settings/matching-visitor', config)),
    onSuccess: (saved) => qc.setQueryData(['admin-matching-visitor'], saved),
  });

  if (isLoading) return <Section title="Visitor matching"><p className="text-[13px] text-muted font-semibold">Loading…</p></Section>;
  if (error) {
    return (
      <Section title="Visitor matching">
        {is404(error) ? <NotYet what="Visitor matching" /> : <InlineErrorBanner message="Couldn't load visitor matching. Try refreshing." />}
      </Section>
    );
  }
  if (!data || !draft) return null;

  const parsed = configFrom(draft);
  const changed = JSON.stringify(draft) !== JSON.stringify(draftFrom(data));
  const set = (patch: Partial<Draft>) => setDraft({ ...draft, ...patch });
  const setSlot = (i: number, patch: Partial<Draft['slots'][number]>) =>
    set({ slots: draft.slots.map((s, j) => (j === i ? { ...s, ...patch } : s)) });

  return (
    <Section title="Visitor matching">
      <form noValidate onSubmit={(e) => {
        e.preventDefault();
        if (canEdit && changed && parsed.config && !save.isPending) save.mutate(parsed.config);
      }}>
        <label className="flex items-center gap-3 mb-4">
          <input type="checkbox" className="h-4 w-4" checked={draft.enabled} disabled={!canEdit}
            onChange={(e) => set({ enabled: e.target.checked })} />
          <span className="text-[13px] font-semibold">
            Use visitor scoring for trip day plans. Off, visitors get the same scoring as locals.
          </span>
        </label>

        <h3 className="text-[13px] font-bold mb-2">Visitor weights</h3>
        <div className="grid grid-cols-1 md:grid-cols-4 gap-3 mb-5">
          {weightRows.map(({ key, label, hint }) => (
            <label key={key} htmlFor={`visitor-w-${key}`} className="text-xs text-[var(--muted)]">
              {label}
              <input id={`visitor-w-${key}`} className="input w-full mt-1" inputMode="decimal" disabled={!canEdit}
                value={draft.weights[key]} onChange={(e) => set({ weights: { ...draft.weights, [key]: e.target.value } })} />
              <span className="block mt-1">{hint}</span>
            </label>
          ))}
        </div>

        <h3 className="text-[13px] font-bold mb-1">Day slots</h3>
        <p className="text-[12px] text-muted font-semibold mb-2">
          The slots of a trip day, in order, and the occasions each one picks from. A relaxed pace drops the afternoon; a packed pace adds an early slot.
        </p>
        <table className="w-full text-[13px] mb-4">
          <thead>
            <tr className="text-[11.5px] uppercase tracking-wide text-[var(--muted)]">
              <th className="text-left font-bold pb-1 w-20 sm:w-36">Slot</th>
              <th className="text-left font-bold pb-1 w-24 sm:w-28">Time</th>
              <th className="text-left font-bold pb-1">Occasions (comma-separated ids)</th>
            </tr>
          </thead>
          <tbody>
            {draft.slots.map((s, i) => (
              <tr key={s.id} className="border-t border-black/[0.06]">
                <td className="py-1.5 font-semibold">{s.id}</td>
                <td className="py-1.5 pr-2">
                  <input aria-label={`${s.id} time`} className="input w-full py-1.5" placeholder="09:00" disabled={!canEdit}
                    value={s.time} onChange={(e) => setSlot(i, { time: e.target.value })} />
                </td>
                <td className="py-1.5">
                  <input aria-label={`${s.id} occasions`} className="input w-full py-1.5" disabled={!canEdit}
                    value={s.occasions} onChange={(e) => setSlot(i, { occasions: e.target.value })} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>

        <div className="flex flex-wrap items-center justify-end gap-3">
          {parsed.error && <span className="text-sm font-medium text-rose-400 mr-auto" role="alert">{parsed.error}</span>}
          {!parsed.error && save.isError && <span className="text-sm font-medium text-rose-400 mr-auto">{errorMessage(save.error)}</span>}
          {!parsed.error && save.isSuccess && !changed && <span className="text-sm font-medium text-emerald-400 mr-auto">Saved.</span>}
          {canEdit ? (
            <button type="submit" disabled={!changed || !!parsed.error || save.isPending}
              className="rounded-xl px-5 py-2.5 text-sm font-semibold text-white bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:cursor-not-allowed">
              {save.isPending ? 'Saving…' : 'Save visitor matching'}
            </button>
          ) : (
            <span className="text-xs text-[var(--muted)] font-medium">You can view these settings; changing them needs settings.edit.</span>
          )}
        </div>
      </form>
    </Section>
  );
}
