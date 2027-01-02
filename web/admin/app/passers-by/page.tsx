'use client';

// People passing by (server passers_by.go): how many different travellers
// with "Learn my taste" on came near each vendor in the last few days, how
// many stopped in, the traveller type that passes most and an offer idea
// for it. Admins set which plans see the counts and the offer ideas, the
// smallest number ever shown (never under 5), the window and the ideas
// themselves. No vendor row shows a number under the minimum, and no
// traveller is ever listed.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import Link from 'next/link';
import { useEffect, useState } from 'react';

import type {
  AdminPassersByResponse, AdminPassersBySettingsResponse, PassersByIdea, PassersByLevel, PassersBySettings,
} from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

const LEVELS: { id: PassersByLevel; label: string }[] = [
  { id: 'none', label: 'Every plan' },
  { id: 'basic', label: 'Plans with analytics' },
  { id: 'full', label: 'Plans with Advanced Analytics' },
];

const numbers: { key: 'minPeople' | 'windowDays' | 'visitMinMinutes'; label: string; hint: string }[] = [
  { key: 'minPeople', label: 'Smallest number shown', hint: 'Any count under this is hidden, for vendors and here. Never under 5.' },
  { key: 'windowDays', label: 'Days counted', hint: 'The vendor Reports page counts this many past days. The weekly email always counts its week.' },
  { key: 'visitMinMinutes', label: 'Minutes to count as stopped in', hint: 'A stay at least this long counts as a visit; shorter ones count as passing by.' },
];

// Offer ideas are edited as one line each: tag | segment or category | text.
// An empty tag or segment means "any". {type} is replaced by the type's name.
function ideasToText(ideas: PassersByIdea[]) {
  return ideas.map((i) => [i.tag, i.for, i.text].join(' | ')).join('\n');
}

function textToIdeas(text: string): { ideas?: PassersByIdea[]; error?: string } {
  const ideas: PassersByIdea[] = [];
  const lines = text.split('\n').map((l) => l.trim()).filter(Boolean);
  for (let n = 0; n < lines.length; n++) {
    const parts = lines[n].split('|').map((p) => p.trim());
    if (parts.length < 3 || !parts.slice(2).join('|').trim()) {
      return { error: `Offer idea line ${n + 1} needs a tag, a segment and the idea, split by |.` };
    }
    ideas.push({ tag: parts[0], for: parts[1], text: parts.slice(2).join(' | ') });
  }
  return { ideas };
}

interface Draft {
  enabled: boolean;
  countLevel: PassersByLevel;
  offerLevel: PassersByLevel;
  minPeople: string;
  windowDays: string;
  visitMinMinutes: string;
  ideas: string;
}

function draftFrom(s: PassersBySettings): Draft {
  return {
    enabled: s.enabled, countLevel: s.countLevel, offerLevel: s.offerLevel,
    minPeople: String(s.minPeople), windowDays: String(s.windowDays), visitMinMinutes: String(s.visitMinMinutes),
    ideas: ideasToText(s.ideas ?? []),
  };
}

function settingsFrom(d: Draft, floor: number): { settings?: PassersBySettings; error?: string } {
  const out: Partial<PassersBySettings> = { enabled: d.enabled, countLevel: d.countLevel, offerLevel: d.offerLevel };
  for (const f of numbers) {
    const n = Number(d[f.key]);
    if (d[f.key].trim() === '' || !Number.isInteger(n) || n < 1) return { error: `${f.label} must be a whole number.` };
    out[f.key] = n;
  }
  if ((out.minPeople ?? 0) < floor) return { error: `Smallest number shown can't be under ${floor}.` };
  const rank = (l: PassersByLevel) => LEVELS.findIndex((x) => x.id === l);
  if (rank(d.offerLevel) < rank(d.countLevel)) return { error: 'Offer ideas can only go to plans that also see the counts.' };
  const parsed = textToIdeas(d.ideas);
  if (parsed.error) return { error: parsed.error };
  return { settings: { ...(out as PassersBySettings), ideas: parsed.ideas ?? [] } };
}

function SettingsPanel({ canEdit }: { canEdit: boolean }) {
  const qc = useQueryClient();
  const { data, isError, refetch } = useQuery<AdminPassersBySettingsResponse>({
    queryKey: ['admin-passers-by-settings'],
    queryFn: () => api.get<AdminPassersBySettingsResponse>('/admin/settings/passers-by'),
  });
  const [draft, setDraft] = useState<Draft | null>(null);
  useEffect(() => {
    if (data) setDraft(draftFrom(data.settings));
  }, [data]);
  const save = useMutation({
    mutationFn: (s: PassersBySettings) => api.put<AdminPassersBySettingsResponse>('/admin/settings/passers-by', s),
    onSuccess: (saved) => {
      qc.setQueryData(['admin-passers-by-settings'], saved);
      qc.invalidateQueries({ queryKey: ['admin-passers-by'] });
    },
  });

  if (!data || !draft) return (
    <div className="rounded-2xl panel p-6 flex items-center justify-center">
      {isError && !data
        ? <InlineErrorBanner className="w-full" message="Couldn't load the passer-by settings." onRetry={() => refetch()} />
        : <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />}
    </div>
  );

  const parsed = settingsFrom(draft, data.floorPeople);
  const changed = JSON.stringify(draft) !== JSON.stringify(draftFrom(data.settings));
  const levelSelect = (key: 'countLevel' | 'offerLevel', label: string) => (
    <label htmlFor={`pb-${key}`} className="text-xs text-[var(--muted)]">
      {label}
      <select id={`pb-${key}`} className="input mt-1" disabled={!canEdit} value={draft[key]}
        onChange={(e) => setDraft({ ...draft, [key]: e.target.value as PassersByLevel })}>
        {LEVELS.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}
      </select>
    </label>
  );

  return (
    <form className="rounded-2xl panel p-6" noValidate onSubmit={(e) => {
      e.preventDefault();
      if (canEdit && changed && parsed.settings && !save.isPending) save.mutate(parsed.settings);
    }}>
      <label className="flex items-start gap-3">
        <input type="checkbox" className="h-4 w-4 mt-0.5" checked={draft.enabled} disabled={!canEdit}
          onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })} />
        <span className="text-sm text-[color:var(--ink)]">
          Show vendors how many travellers passed by. Only travellers who turned on &quot;Learn my taste&quot; and Nearby alerts
          are counted, and only near places their phone watches (saved places, trip stops and today&apos;s picks).
        </span>
      </label>
      <div className="grid grid-cols-1 md:grid-cols-2 gap-3 mt-5">
        {levelSelect('countLevel', 'Who sees the counts')}
        {levelSelect('offerLevel', 'Who sees offer ideas')}
      </div>
      <p className="text-xs text-[var(--muted)] mt-2">
        Which plans include analytics is set in the <Link href="/packages" className="underline">Package Builder</Link>.
      </p>
      <div className="grid grid-cols-1 md:grid-cols-3 gap-3 mt-4">
        {numbers.map((f) => (
          <label key={f.key} htmlFor={`pb-${f.key}`} className="text-xs text-[var(--muted)]">
            {f.label}
            <input id={`pb-${f.key}`} className="input mt-1" inputMode="numeric" disabled={!canEdit} value={draft[f.key]}
              onChange={(e) => setDraft({ ...draft, [f.key]: e.target.value })} />
            <span className="block mt-1">{f.hint}</span>
          </label>
        ))}
      </div>
      <label htmlFor="pb-ideas" className="block text-xs text-[var(--muted)] mt-5">
        Offer ideas, one a line: traveller tag | segment or category | idea. Leave a tag or segment empty for any.
        Segments are food_and_drink, things_to_do, shopping and services. {'{type}'} becomes the traveller type&apos;s name.
        The first line that fits the type&apos;s top tags and the vendor&apos;s category is used.
        <textarea id="pb-ideas" className="input mt-1 font-mono text-[12px] min-h-[220px]" disabled={!canEdit} value={draft.ideas}
          onChange={(e) => setDraft({ ...draft, ideas: e.target.value })} />
      </label>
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

export default function PassersByPage() {
  const { data: me } = useMe();
  const canEdit = hasAdminPerm(me, 'passers_by.edit');
  const { data, isError, refetch, isLoading } = useQuery<AdminPassersByResponse>({
    queryKey: ['admin-passers-by'],
    queryFn: () => api.get<AdminPassersByResponse>('/admin/passers-by'),
  });
  const rows = data?.vendors ?? [];

  return (
    <Shell>
      <h1 className="text-xl font-bold">People passing by</h1>
      <p className="text-[13px] text-muted mt-1 mb-5 max-w-3xl">
        Grouped counts of travellers who came near each business, with an offer idea for the traveller type that passes most.
        Vendors see the same on their Reports page and in the weekly email, if their plan includes it. No one traveller is ever shown.
      </p>

      <SettingsPanel canEdit={canEdit} />

      {isError && <InlineErrorBanner className="mt-5" message="Couldn't load the passer-by counts." onRetry={() => refetch()} />}
      <div className="panel p-4 mt-5 overflow-x-auto">
        <h2 className="text-[15px] font-bold">Businesses</h2>
        <p className="text-xs text-muted mb-3">
          {data ? `${data.from} to ${data.to} · businesses with at least ${data.minPeople} travellers passing` : ' '}
        </p>
        {isLoading && <Loader2 className="h-5 w-5 animate-spin text-[var(--muted)]" />}
        {data && rows.length === 0 && (
          <p className="text-sm text-muted">No business has enough travellers passing yet.</p>
        )}
        {rows.length > 0 && (
          <table className="w-full text-[13px] min-w-[640px]">
            <thead>
              <tr className="text-left text-muted">
                <th className="py-1 font-semibold">Business</th>
                <th className="py-1 font-semibold text-right">Passed by</th>
                <th className="py-1 font-semibold text-right">Stopped in</th>
                <th className="py-1 font-semibold pl-4">Most passing</th>
                <th className="py-1 font-semibold pl-4">Offer idea</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.vendorId} className="border-t border-black/[0.06] align-top">
                  <td className="py-1.5">
                    <Link href={`/vendors?id=${encodeURIComponent(r.vendorId)}`} className="font-semibold hover:underline">{r.vendorName || r.vendorId}</Link>
                  </td>
                  <td className="py-1.5 text-right tabular-nums">{r.passedBy}</td>
                  <td className="py-1.5 text-right tabular-nums">{r.stoppedIn ?? `Under ${data?.minPeople}`}</td>
                  <td className="py-1.5 pl-4">{r.topType ? `${r.topType.label} (${r.topType.sharePct}%)` : '—'}</td>
                  <td className="py-1.5 pl-4">{r.offer?.text ?? '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </Shell>
  );
}
