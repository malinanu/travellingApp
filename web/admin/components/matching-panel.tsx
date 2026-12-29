'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { AdminMatchSettings, LearningConfig, MatchConfig, MatchWeights } from '@spotto/shared';
import { InlineErrorBanner } from './route-status';
import { useMe } from './shell';
import { api } from '../lib/api';
import { errorMessage } from '@spotto/shared';

/** The form keeps weights as whole percents and the radius steps as text. */
interface Draft {
  weights: Record<keyof MatchWeights, string>;
  weatherPoints: string;
  weatherEnabled: boolean;
  radiusSteps: string;
  minCandidates: string;
  stillOpenMinutes: string;
  roadFactor: string;
  maxResults: string;
  guestMin: string;
  guestStrong: string;
  guestShare: string;
  guestStrongShare: string;
  learningEnabled: boolean;
  learning: Record<LearningNumber, string>;
}

type LearningNumber = Exclude<keyof LearningConfig, 'enabled'>;

const learningDefaults: LearningConfig = {
  enabled: false, saveStep: 0.03, directionsStep: 0.02, reservationStep: 0.05, redeemStep: 0.05,
  lovedStep: 0.08, likedStep: 0.04, notForMeStep: 0.08, maxLearned: 0.5, sliderRate: 0.05,
  maxSliderDrift: 0.5, weeklyDecay: 0.1, occasionMinPicks: 3,
};

/** Learning fields; percent ones are shown as 0-100. */
const learningRows: { key: LearningNumber; label: string; hint: string; percent?: boolean }[] = [
  { key: 'saveStep', label: 'Save', hint: 'Affinity added to the place’s tags.' },
  { key: 'directionsStep', label: 'Directions tap', hint: 'Affinity added to the place’s tags.' },
  { key: 'reservationStep', label: 'Reservation', hint: 'Affinity added to the place’s tags.' },
  { key: 'redeemStep', label: 'Deal scanned', hint: 'Affinity added; also drifts the sliders.' },
  { key: 'lovedStep', label: 'Would go back, 4-5 stars', hint: 'Affinity added; also drifts the sliders.' },
  { key: 'likedStep', label: 'Would go back', hint: 'Affinity added; also drifts the sliders.' },
  { key: 'notForMeStep', label: 'Wouldn’t go back', hint: 'Affinity taken off.' },
  { key: 'maxLearned', label: 'Learned affinity cap', hint: 'Per tag, plus or minus.' },
  { key: 'sliderRate', label: 'Slider drift per visit', hint: 'Share of the way to the visited mode’s value.', percent: true },
  { key: 'maxSliderDrift', label: 'Slider drift cap', hint: 'Most a slider can move from onboarding.' },
  { key: 'weeklyDecay', label: 'Weekly decay', hint: 'Every learned value shrinks this much each week.', percent: true },
  { key: 'occasionMinPicks', label: 'Picks to reorder occasions', hint: 'Chip picks in a time block before it moves up.' },
];

const weightRows: { key: keyof MatchWeights; label: string; hint: string }[] = [
  { key: 'occasion', label: 'Occasion fit (O)', hint: 'Is the chosen occasion what this place is best for, and is it good for this company?' },
  { key: 'vibe', label: 'Vibe fit (V)', hint: 'How close the place feels to the person\u2019s sliders and tastes.' },
  { key: 'distance', label: 'Distance (D)', hint: 'Nearer scores higher, out to the search radius.' },
  { key: 'value', label: 'Value (P)', hint: 'Within budget, plus any deal running then.' },
  { key: 'quality', label: 'Quality (Q)', hint: 'In-app ratings, smoothed so new places start at 75%.' },
];

function pct(n: number): string {
  return String(Math.round(n * 1000) / 10);
}

function draftFrom(c: MatchConfig): Draft {
  const g = c.guestVibe ?? { minAnswers: 10, strongAnswers: 30, guestShare: 0.5, strongGuestShare: 0.7 };
  return {
    weights: {
      occasion: pct(c.weights.occasion), vibe: pct(c.weights.vibe), distance: pct(c.weights.distance),
      value: pct(c.weights.value), quality: pct(c.weights.quality),
    },
    weatherPoints: String(c.weatherPoints),
    weatherEnabled: c.weatherEnabled,
    radiusSteps: c.radiusStepsKm.join(', '),
    minCandidates: String(c.minCandidates),
    stillOpenMinutes: String(c.stillOpenMinutes),
    roadFactor: String(c.roadFactor),
    maxResults: String(c.maxResults),
    guestMin: String(g.minAnswers),
    guestStrong: String(g.strongAnswers),
    guestShare: pct(g.guestShare),
    guestStrongShare: pct(g.strongGuestShare),
    learningEnabled: !!c.learning?.enabled,
    learning: Object.fromEntries(learningRows.map(({ key, percent }) => {
      const v = c.learning?.[key] || learningDefaults[key];
      return [key, percent ? pct(v) : String(v)];
    })) as Record<LearningNumber, string>,
  };
}

function num(s: string): number {
  return s.trim() === '' ? NaN : Number(s);
}

/** Turns the form into a config, or the first problem to fix. */
function configFrom(d: Draft): { config?: MatchConfig; error?: string } {
  const w = Object.fromEntries(weightRows.map(({ key }) => [key, num(d.weights[key]) / 100])) as unknown as MatchWeights;
  if (Object.values(w).some((v) => Number.isNaN(v) || v < 0 || v > 1)) return { error: 'Each weight is a percent from 0 to 100.' };
  const sum = Object.values(w).reduce((a, b) => a + b, 0);
  if (Math.abs(sum - 1) > 0.005) return { error: `The weights must add up to 100% (now ${Math.round(sum * 1000) / 10}%).` };
  const steps = d.radiusSteps.split(',').map((s) => num(s));
  if (steps.length < 1 || steps.length > 5 || steps.some((r) => Number.isNaN(r) || r < 0.5 || r > 50)) {
    return { error: 'Give 1 to 5 search radius steps, each 0.5 to 50 km, like 5, 10, 20.' };
  }
  if (steps.some((r, i) => i > 0 && r <= steps[i - 1])) return { error: 'Radius steps must get wider, smallest first.' };
  const config: MatchConfig = {
    weights: w,
    weatherPoints: num(d.weatherPoints),
    weatherEnabled: d.weatherEnabled,
    radiusStepsKm: steps,
    minCandidates: num(d.minCandidates),
    stillOpenMinutes: num(d.stillOpenMinutes),
    roadFactor: num(d.roadFactor),
    maxResults: num(d.maxResults),
    guestVibe: {
      minAnswers: num(d.guestMin),
      strongAnswers: num(d.guestStrong),
      guestShare: num(d.guestShare) / 100,
      strongGuestShare: num(d.guestStrongShare) / 100,
    },
    learning: {
      enabled: d.learningEnabled,
      ...(Object.fromEntries(learningRows.map(({ key, percent }) => [key, num(d.learning[key]) / (percent ? 100 : 1)])) as Record<LearningNumber, number>),
    },
  };
  if (Number.isNaN(config.weatherPoints) || config.weatherPoints < 0 || config.weatherPoints > 20) return { error: 'Rain points must be 0 to 20.' };
  if (!Number.isInteger(config.minCandidates) || config.minCandidates < 1 || config.minCandidates > 50) return { error: 'Places needed before widening must be a whole number from 1 to 50.' };
  if (!Number.isInteger(config.stillOpenMinutes) || config.stillOpenMinutes < 0 || config.stillOpenMinutes > 180) return { error: 'Still-open minutes must be a whole number from 0 to 180.' };
  if (Number.isNaN(config.roadFactor) || config.roadFactor < 1 || config.roadFactor > 3) return { error: 'Road factor must be from 1 to 3.' };
  if (!Number.isInteger(config.maxResults) || config.maxResults < 1 || config.maxResults > 30) return { error: 'Results shown must be a whole number from 1 to 30.' };
  const g = config.guestVibe!;
  if (!Number.isInteger(g.minAnswers) || g.minAnswers < 1 || g.minAnswers > 1000) return { error: 'Guest answers before correcting must be a whole number from 1 to 1000.' };
  if (!Number.isInteger(g.strongAnswers) || g.strongAnswers < g.minAnswers || g.strongAnswers > 10000) return { error: 'Guest answers for the bigger say must be a whole number, at least the first one.' };
  if ([g.guestShare, g.strongGuestShare].some((v) => Number.isNaN(v) || v < 0 || v > 1)) return { error: 'Guest shares are percents from 0 to 100.' };
  if (g.strongGuestShare < g.guestShare) return { error: 'The bigger guest share can\u2019t be smaller than the first.' };
  const l = config.learning!;
  if (learningRows.some(({ key }) => Number.isNaN(l[key]) || l[key] <= 0)) return { error: 'Each learning value must be a number above 0.' };
  if (['saveStep', 'directionsStep', 'reservationStep', 'redeemStep', 'lovedStep', 'likedStep', 'notForMeStep']
    .some((k) => l[k as LearningNumber] > 0.25)) return { error: 'Learning steps must be at most 0.25.' };
  if (l.maxLearned > 1) return { error: 'The learned affinity cap must be at most 1.' };
  if (l.sliderRate > 0.5) return { error: 'Slider drift per visit must be at most 50%.' };
  if (l.maxSliderDrift > 2) return { error: 'The slider drift cap must be at most 2.' };
  if (l.weeklyDecay > 1) return { error: 'Weekly decay must be at most 100%.' };
  if (!Number.isInteger(l.occasionMinPicks) || l.occasionMinPicks > 100) return { error: 'Picks to reorder occasions must be a whole number from 1 to 100.' };
  return { config };
}

/**
 * Matching engine settings: the score weights, the search radius steps, the
 * still-open rule and rain. Changes apply to the next search in the app,
 * with no app release. Super-admins change them; other admins see them.
 */
export default function MatchingSettingsPanel() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const { data, isError, refetch } = useQuery<AdminMatchSettings>({
    queryKey: ['admin-matching'],
    queryFn: () => api.get<AdminMatchSettings>('/admin/settings/matching'),
  });
  const [draft, setDraft] = useState<Draft | null>(null);
  useEffect(() => {
    if (data) setDraft(draftFrom(data.config));
  }, [data]);

  const save = useMutation({
    mutationFn: (config: MatchConfig) => api.put<AdminMatchSettings>('/admin/settings/matching', config),
    onSuccess: (saved) => qc.setQueryData(['admin-matching'], saved),
  });

  if (!data || !draft) return (
    <div className="md:col-span-2 rounded-2xl panel p-6 flex items-center justify-center">
      {isError && !data
        ? <InlineErrorBanner className="w-full" message="Couldn't load the matching settings." onRetry={() => refetch()} />
        : <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />}
    </div>
  );

  const canEdit = !!me?.isSuperAdmin;
  const parsed = configFrom(draft);
  const changed = JSON.stringify(draft) !== JSON.stringify(draftFrom(data.config));
  const isDefault = JSON.stringify(draft) === JSON.stringify(draftFrom(data.defaults));
  const set = (patch: Partial<Draft>) => setDraft({ ...draft, ...patch });
  const field = (id: string, label: string, value: string, onChange: (v: string) => void, hint: string, unit?: string) => (
    <label htmlFor={id} className="text-xs text-[var(--muted)]">
      {label}
      <div className="flex items-center gap-2 mt-1">
        <input id={id} className="input" inputMode="decimal" disabled={!canEdit} value={value}
          onChange={(e) => onChange(e.target.value)} />
        {unit && <span className="text-xs text-[var(--muted)]">{unit}</span>}
      </div>
      <span className="block mt-1">{hint}</span>
    </label>
  );

  return (
    <div className="md:col-span-2 rounded-2xl panel p-6">
      <h2 className="text-lg font-semibold text-[color:var(--ink)] mb-2">Matching</h2>
      <p className="text-sm text-[var(--muted)] mb-4">
        How places are scored out of 100 for someone&apos;s moment. Changes apply to the next search in the app, no release needed.
        The defaults are the matching spec&apos;s values.
      </p>

      <form noValidate onSubmit={(e) => {
        e.preventDefault();
        if (canEdit && changed && parsed.config && !save.isPending) save.mutate(parsed.config);
      }}>
        <h3 className="text-sm font-semibold text-[color:var(--ink)] mb-2">Score weights (add up to 100%)</h3>
        <div className="grid grid-cols-1 md:grid-cols-5 gap-3 mb-5">
          {weightRows.map(({ key, label, hint }) => (
            <div key={key}>
              {field(`match-w-${key}`, label, draft.weights[key],
                (v) => set({ weights: { ...draft.weights, [key]: v } }), hint, '%')}
            </div>
          ))}
        </div>

        <h3 className="text-sm font-semibold text-[color:var(--ink)] mb-2">Search</h3>
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 mb-5">
          {field('match-radius', 'Search radius steps', draft.radiusSteps, (v) => set({ radiusSteps: v }),
            'Starts at the first; widens to the next while too few places pass.', 'km')}
          {field('match-min', 'Places needed before widening', draft.minCandidates, (v) => set({ minCandidates: v }),
            'Widen the radius until at least this many places pass.')}
          {field('match-open', 'Still open after', draft.stillOpenMinutes, (v) => set({ stillOpenMinutes: v }),
            'A place must still be open this long after the chosen time.', 'min')}
          {field('match-road', 'Road factor', draft.roadFactor, (v) => set({ roadFactor: v }),
            'Straight-line distance × this = travel distance.')}
          {field('match-max', 'Results shown', draft.maxResults, (v) => set({ maxResults: v }),
            'Cards and map pins for one search.')}
        </div>

        <h3 className="text-sm font-semibold text-[color:var(--ink)] mb-2">Guest-reported vibe</h3>
        <p className="text-xs text-[var(--muted)] mb-2">
          Post-visit answers (quieter / as expected / livelier) move a mode&apos;s energy: matching uses a blend of the vendor&apos;s value and the guests&apos;.
        </p>
        <div className="grid grid-cols-1 md:grid-cols-4 gap-3 mb-5">
          {field('match-guest-min', 'Answers before correcting', draft.guestMin, (v) => set({ guestMin: v }),
            'Until then the vendor\u2019s own energy is used.')}
          {field('match-guest-share', 'Guest share', draft.guestShare, (v) => set({ guestShare: v }),
            'Weight of the guests\u2019 value from then on.', '%')}
          {field('match-guest-strong', 'Answers for a bigger say', draft.guestStrong, (v) => set({ guestStrong: v }),
            'From this many answers the bigger share applies.')}
          {field('match-guest-strong-share', 'Bigger guest share', draft.guestStrongShare, (v) => set({ guestStrongShare: v }),
            'Weight of the guests\u2019 value from then on.', '%')}
        </div>

        <h3 className="text-sm font-semibold text-[color:var(--ink)] mb-2">Learning from behaviour</h3>
        <label className="flex items-center gap-3 mb-2">
          <input type="checkbox" className="h-4 w-4" checked={draft.learningEnabled} disabled={!canEdit}
            onChange={(e) => set({ learningEnabled: e.target.checked })} />
          <span className="text-sm text-[color:var(--ink)]">
            Learn from what people do: saves, directions, bookings, scanned deals and post-visit answers move their tastes and sliders;
            the occasion chips they pick move up for that time of day; everything fades by the weekly decay.
            Off until there is about four weeks of data. Only people with usage analytics on are learned about.
          </span>
        </label>
        {draft.learningEnabled && (
          <div className="grid grid-cols-1 md:grid-cols-4 gap-3 mb-5">
            {learningRows.map(({ key, label, hint, percent }) => (
              <div key={key}>
                {field(`match-learn-${key}`, label, draft.learning[key],
                  (v) => set({ learning: { ...draft.learning, [key]: v } }), hint, percent ? '%' : undefined)}
              </div>
            ))}
          </div>
        )}

        <h3 className="text-sm font-semibold text-[color:var(--ink)] mt-5 mb-2">Rain</h3>
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 items-start">
          <label className="flex items-center gap-3 md:col-span-2 mt-1">
            <input type="checkbox" className="h-4 w-4" checked={draft.weatherEnabled} disabled={!canEdit}
              onChange={(e) => set({ weatherEnabled: e.target.checked })} />
            <span className="text-sm text-[color:var(--ink)]">
              Use the weather: when it rains, sunset and hangout move down the chips, air-conditioned places go up and open-air ones go down.
            </span>
          </label>
          {field('match-rain', 'Rain points', draft.weatherPoints, (v) => set({ weatherPoints: v }),
            'Added or taken off when it rains.')}
        </div>

        <div className="flex flex-wrap items-center justify-end gap-3 mt-5">
          {parsed.error && <span className="text-sm font-medium text-rose-400 mr-auto" role="alert">{parsed.error}</span>}
          {!parsed.error && save.isError && <span className="text-sm font-medium text-rose-400 mr-auto">{errorMessage(save.error)}</span>}
          {!parsed.error && save.isSuccess && !changed && <span className="text-sm font-medium text-emerald-400 mr-auto">Saved.</span>}
          {canEdit ? (
            <>
              <button type="button" disabled={isDefault}
                onClick={() => setDraft(draftFrom(data.defaults))}
                className="rounded-xl px-4 py-2.5 text-sm font-semibold text-[color:var(--ink)] bg-black/[0.06] hover:bg-black/[0.1] disabled:opacity-40 disabled:cursor-not-allowed">
                Use spec defaults
              </button>
              <button type="submit" disabled={!changed || !!parsed.error || save.isPending}
                className="rounded-xl px-5 py-2.5 text-sm font-semibold text-white bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:cursor-not-allowed">
                {save.isPending ? 'Saving…' : 'Save matching'}
              </button>
            </>
          ) : (
            <span className="text-xs text-[var(--muted)] font-medium">Only super-admins can change these settings.</span>
          )}
        </div>
      </form>
    </div>
  );
}
