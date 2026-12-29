'use client';

// Traveller types (server taste.go): travellers who turned on "Learn my
// taste" are grouped by taste into types that come out of the data, each
// with a heat map of the places its members love. Admins turn the feature
// on, set the privacy limits (smallest group, fewest visitors per place,
// how far back to look) and see each type's size and heat map. Members are
// never listed. The tags the types are built from are the Core Engine tags.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import dynamic from 'next/dynamic';
import Link from 'next/link';
import { useEffect, useMemo, useState } from 'react';
import { timeAgo } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

const GeoMap = dynamic(() => import('../../components/geo-map'), {
  ssr: false,
  loading: () => <div className="h-full flex items-center justify-center text-muted font-semibold">Loading map…</div>,
});

/** The server's taste.Config. Every field is kept as sent. */
type TasteConfig = Record<string, number | boolean> & { enabled: boolean };

interface SettingsPayload {
  settings: TasteConfig;
  defaults: TasteConfig;
}

interface TravellerType {
  id: string;
  label: string;
  topTags: string[];
  memberCount: number;
  places: number;
  computedAt: string;
}

interface TypePlace {
  placeId: string;
  name: string;
  lat: number;
  lng: number;
  score: number;
  visitors: number;
}

interface TypesPayload {
  types: TravellerType[] | null;
  lastGroupedAt?: string | null;
}

interface PlacesPayload {
  places: TypePlace[] | null;
}

const HEAT_GRADIENT = { 0.3: '#38bdf8', 0.6: '#f59e0b', 1: '#e11d48' };

/** The settings shown on the page; the rest keep their saved values. */
const fields: { key: string; label: string; hint: string; group: 'privacy' | 'mix' | 'stay' }[] = [
  { key: 'minGroupSize', label: 'Smallest traveller type', hint: 'People needed before a type is kept. Smaller groups join the nearest type.', group: 'privacy' },
  { key: 'minPlaceVisitors', label: 'Fewest visitors per place', hint: 'Different members needed before a place shows on a type’s heat map.', group: 'privacy' },
  { key: 'windowDays', label: 'Look back', hint: 'Days of activity used for the heat maps.', group: 'privacy' },
  { key: 'maxTypes', label: 'Most types', hint: 'Upper limit; the data decides how many it really needs.', group: 'privacy' },
  { key: 'groupEveryHours', label: 'Regroup every', hint: 'Hours between regrouping runs.', group: 'privacy' },
  { key: 'tastePoints', label: 'Taste points', hint: 'Most points added to a match for fitting the person’s taste.', group: 'mix' },
  { key: 'typePoints', label: 'Type points', hint: 'Most points added for a place their traveller type loves.', group: 'mix' },
  { key: 'moodShare', label: 'Current mood share', hint: 'How much recent activity counts against their usual taste (0 to 1).', group: 'mix' },
  { key: 'moodHalfLifeHours', label: 'Mood fades in', hint: 'Hours for the current mood to halve.', group: 'mix' },
  { key: 'weeklyDecay', label: 'Weekly fade', hint: 'Share of the usual taste that fades each week (0 to 1).', group: 'mix' },
  { key: 'dwellMinMinutes', label: 'Shortest stay that counts', hint: 'Minutes at a saved place before it counts as a visit.', group: 'stay' },
  { key: 'dwellLongMinutes', label: 'Long stay', hint: 'Minutes after which a stay counts double.', group: 'stay' },
  { key: 'dwellMaxMinutes', label: 'Longest stay', hint: 'Longer stays (a missed exit) are ignored.', group: 'stay' },
];

type Draft = Record<string, string> & { enabled: string };

function draftFrom(c: TasteConfig): Draft {
  const d: Draft = { enabled: c.enabled ? '1' : '' };
  for (const f of fields) d[f.key] = String(c[f.key] ?? '');
  return d;
}

function configFrom(base: TasteConfig, d: Draft): { config?: TasteConfig; error?: string } {
  const out: TasteConfig = { ...base, enabled: d.enabled === '1' };
  for (const f of fields) {
    const n = Number(d[f.key]);
    if (d[f.key].trim() === '' || !Number.isFinite(n) || n < 0) return { error: `${f.label} must be a number.` };
    out[f.key] = n;
  }
  return { config: out };
}

function SettingsPanel({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const { data, isError, refetch } = useQuery<SettingsPayload>({
    queryKey: ['admin-taste'],
    queryFn: () => api.get<SettingsPayload>('/admin/settings/taste'),
  });
  const [draft, setDraft] = useState<Draft | null>(null);
  useEffect(() => {
    if (data) setDraft(draftFrom(data.settings));
  }, [data]);
  const save = useMutation({
    mutationFn: (c: TasteConfig) => api.put<SettingsPayload>('/admin/settings/taste', c),
    onSuccess: (saved) => qc.setQueryData(['admin-taste'], saved),
  });

  if (!data || !draft) return (
    <div className="rounded-2xl panel p-6 flex items-center justify-center">
      {isError && !data
        ? <InlineErrorBanner className="w-full" message="Couldn't load the taste settings." onRetry={() => refetch()} />
        : <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />}
    </div>
  );

  const parsed = configFrom(data.settings, draft);
  const changed = JSON.stringify(draft) !== JSON.stringify(draftFrom(data.settings));
  const group = (g: 'privacy' | 'mix' | 'stay', title: string) => (
    <>
      <h3 className="text-sm font-semibold text-[color:var(--ink)] mt-5 mb-2">{title}</h3>
      <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
        {fields.filter((f) => f.group === g).map((f) => (
          <label key={f.key} htmlFor={`taste-${f.key}`} className="text-xs text-[var(--muted)]">
            {f.label}
            <input id={`taste-${f.key}`} className="input mt-1" inputMode="decimal" disabled={!canEdit} value={draft[f.key]}
              onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value })} />
            <span className="block mt-1">{f.hint}</span>
          </label>
        ))}
      </div>
    </>
  );

  return (
    <form className="rounded-2xl panel p-6" noValidate onSubmit={(e) => {
      e.preventDefault();
      if (canEdit && changed && parsed.config && !save.isPending) save.mutate(parsed.config);
    }}>
      <label className="flex items-start gap-3">
        <input type="checkbox" className="h-4 w-4 mt-0.5" checked={draft.enabled === '1'} disabled={!canEdit}
          onChange={(e) => setDraft({ ...draft, enabled: e.target.checked ? '1' : '' })} />
        <span className="text-sm text-[color:var(--ink)]">
          Learn tastes and group travellers. Only people who turned on &quot;Learn my taste&quot; in the app, with usage analytics on,
          are learned from, and only from the moment they turned it on. Off, nothing is learned and matching is unchanged.
        </span>
      </label>
      {group('privacy', 'Privacy and grouping')}
      {group('mix', 'How much it changes suggestions')}
      {group('stay', 'Time spent at saved places')}
      <p className="text-xs text-[var(--muted)] mt-4">
        Raw stays expire after the &quot;Dwell events&quot; period on the data retention settings. Taste is built from the{' '}
        <Link href="/tags" className="underline">Core Engine tags</Link>, so a new tag there can show up in types on the next regroup.
      </p>
      <div className="flex flex-wrap items-center justify-end gap-3 mt-5">
        {parsed.error && <span className="text-sm font-medium text-rose-400 mr-auto" role="alert">{parsed.error}</span>}
        {!parsed.error && save.isError && <span className="text-sm font-medium text-rose-400 mr-auto">{(save.error as Error).message}</span>}
        {!parsed.error && save.isSuccess && !changed && <span className="text-sm font-medium text-emerald-400 mr-auto">Saved.</span>}
        {canEdit ? (
          <button type="submit" disabled={!changed || !!parsed.error || save.isPending}
            className="rounded-xl px-5 py-2.5 text-sm font-semibold text-white bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:cursor-not-allowed">
            {save.isPending ? 'Saving…' : 'Save'}
          </button>
        ) : (
          <span className="text-xs text-[var(--muted)] font-medium">You can see these settings but not change them.</span>
        )}
      </div>
    </form>
  );
}

export default function TravellerTypesPage() {
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'settings.edit');
  const { data, isError, refetch } = useQuery<TypesPayload>({
    queryKey: ['admin-traveller-types'],
    queryFn: () => api.get<TypesPayload>('/admin/traveller-types'),
  });
  const types = data?.types ?? [];
  const [picked, setPicked] = useState<string | null>(null);
  const typeId = picked ?? types[0]?.id ?? null;
  const places = useQuery<PlacesPayload>({
    queryKey: ['admin-traveller-type-places', typeId],
    queryFn: () => api.get<PlacesPayload>(`/admin/traveller-types/${encodeURIComponent(typeId ?? '')}/places`),
    enabled: !!typeId,
  });
  const list = useMemo(() => places.data?.places ?? [], [places.data]);
  const noCategories = useMemo(() => new Map(), []);
  const heat = useMemo(() => list.filter((p) => p.lat || p.lng).map((p) => ({ lat: p.lat, lng: p.lng, w: p.score })), [list]);

  return (
    <Shell>
      <h1 className="text-xl font-bold">Traveller types</h1>
      <p className="text-[13px] text-muted mt-1 mb-5 max-w-3xl">
        Travellers with similar tastes are grouped into types that come out of the data, so new types appear on their own.
        Each type has a heat map of the places its members love, which lifts those places in its members&apos; suggestions
        (&quot;Loved by travellers like you&quot;). Only counts are shown here, never who is in a type.
      </p>

      <SettingsPanel canEdit={canEdit} />

      {isError && <InlineErrorBanner className="mt-5" message="Couldn't load the traveller types." onRetry={() => refetch()} />}
      <div className="grid grid-cols-1 lg:grid-cols-[360px_1fr] gap-5 items-start mt-5">
        <div className="panel p-4">
          <h2 className="text-[15px] font-bold mb-1">Types</h2>
          <p className="text-xs text-muted mb-3">
            {data?.lastGroupedAt ? `Grouped ${timeAgo(data.lastGroupedAt)}.` : 'Not grouped yet.'}
          </p>
          {data && types.length === 0 && (
            <p className="text-sm text-muted">No types yet. They appear once enough people have turned on &quot;Learn my taste&quot;.</p>
          )}
          <ul className="space-y-1">
            {types.map((t) => (
              <li key={t.id}>
                <button type="button" onClick={() => setPicked(t.id)}
                  className={`w-full text-left rounded-xl px-3 py-2 ${t.id === typeId ? 'bg-black/[0.07]' : 'hover:bg-black/[0.04]'}`}>
                  <span className="block text-sm font-semibold">{t.label}</span>
                  <span className="block text-xs text-muted">
                    {t.memberCount.toLocaleString()} travellers · {t.places.toLocaleString()} places
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </div>
        <div>
          <div className="panel p-1 overflow-hidden relative h-[50vh] lg:h-[520px]">
            <GeoMap heat={heat} gradient={HEAT_GRADIENT} towns={null} vendors={null} categories={noCategories} area={null} onMapClick={() => {}} />
          </div>
          {list.length > 0 && (
            <div className="panel p-4 mt-4">
              <h3 className="text-[13px] font-bold mb-2">Top places for this type</h3>
              <table className="w-full text-[13px]">
                <thead>
                  <tr className="text-left text-muted">
                    <th className="py-1 font-semibold">Place</th>
                    <th className="py-1 font-semibold text-right">Score</th>
                    <th className="py-1 font-semibold text-right">Visitors</th>
                  </tr>
                </thead>
                <tbody>
                  {list.slice(0, 15).map((p) => (
                    <tr key={p.placeId} className="border-t border-black/[0.06]">
                      <td className="py-1.5">{p.name}</td>
                      <td className="py-1.5 text-right tabular-nums">{Math.round(p.score * 100)}</td>
                      <td className="py-1.5 text-right tabular-nums">{p.visitors}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>
    </Shell>
  );
}
