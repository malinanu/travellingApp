'use client';

// Vendor onboarding for modes (Matching & Onboarding Spec, section 6):
// V1–V2 basics and opening hours (kept in Profile, confirmed here), V3
// modes, then per mode V4 best for, V5 vibe and the per-mode parts of V6
// and V7, then the place-level V6 facts and V7 food & drink, and V10
// "Your Spotto card" with Submit for review. Deals (V8) and events (V9)
// keep their own pages. Every label comes from the shared taxonomy.

import { BRAND_NAME } from '@spotto/shared/brand';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, Check, Moon, Plus, Trash2 } from 'lucide-react';
import Link from 'next/link';
import { useEffect, useMemo, useState } from 'react';

import {
  ApiError,
  MODE_DAYS,
  MODE_LIMITS,
  WEEKDAYS,
  budgetTierForSpend,
  crossesMidnight,
  emptyModeInput,
  formatModeDays,
  formatModeHeader,
  modeToInput,
  modesOverlap,
  occasionsForWindow,
  taxonomy,
  taxonomyLabel,
  tickableFacts,
  type ModeDay,
  type Vendor,
  type VendorMode,
  type VendorModeInput,
  type VendorModesPayload,
  type VendorPlaceFacts,
} from '@spotto/shared';
import Shell from '../../components/shell';
import { api } from '../../lib/api';
import { useVibeTagLabel, useVibeTags } from '../../lib/live-vibe-tags';

export default function VendorModesPage() {
  return (
    <Shell>
      <ModesFlow />
    </Shell>
  );
}

const OVERLAP = "Two modes can't overlap on the same day.";

function errorText(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.message === 'profile_access_locked') return 'Ask the account owner for profile access to change modes.';
    return e.message;
  }
  return e instanceof Error ? e.message : 'Something went wrong. Please try again.';
}

type Step =
  | { kind: 'basics' }
  | { kind: 'modes' }
  | { kind: 'best' | 'vibe' | 'factsPrice'; modeId: string }
  | { kind: 'placeFacts' }
  | { kind: 'food' }
  | { kind: 'review' };

function stepKey(s: Step) {
  return 'modeId' in s ? `${s.kind}:${s.modeId}` : s.kind;
}

function ModesFlow() {
  const qc = useQueryClient();
  const { data, isLoading, error } = useQuery({
    queryKey: ['vendor-modes'],
    queryFn: () => api.get<VendorModesPayload>('/vendor/modes'),
  });
  const { data: business } = useQuery({
    queryKey: ['business'],
    queryFn: () => api.get<Vendor>('/vendor/business'),
  });

  const modes = useMemo(() => data?.modes ?? [], [data]);
  const steps: Step[] = useMemo(
    () => [
      { kind: 'basics' },
      { kind: 'modes' },
      ...modes.flatMap((m) => [
        { kind: 'best' as const, modeId: m.id },
        { kind: 'vibe' as const, modeId: m.id },
        { kind: 'factsPrice' as const, modeId: m.id },
      ]),
      { kind: 'placeFacts' },
      { kind: 'food' },
      { kind: 'review' },
    ],
    [modes],
  );
  const [current, setCurrent] = useState('basics');
  const index = Math.max(0, steps.findIndex((s) => stepKey(s) === current));
  const step = steps[index];

  // Drafts of each saved mode and of the place facts, edited locally and
  // saved when the vendor moves on.
  const [drafts, setDrafts] = useState<Record<string, VendorModeInput>>({});
  const [placeFacts, setPlaceFacts] = useState<VendorPlaceFacts | null>(null);
  useEffect(() => {
    if (!data) return;
    setDrafts(Object.fromEntries(data.modes.map((m) => [m.id, modeToInput(m)])));
    setPlaceFacts(data.placeFacts);
  }, [data]);

  const [err, setErr] = useState('');
  const setPayload = (p: VendorModesPayload) => qc.setQueryData(['vendor-modes'], p);

  const saveMode = useMutation({
    mutationFn: ({ id, input }: { id: string; input: VendorModeInput }) =>
      api.put<VendorModesPayload>(`/vendor/modes/${id}`, input),
    onSuccess: setPayload,
  });
  const savePlace = useMutation({
    mutationFn: (f: VendorPlaceFacts) => api.put<VendorModesPayload>('/vendor/place-facts', f),
    onSuccess: setPayload,
  });

  const go = (to: number) => {
    setErr('');
    const s = steps[Math.min(Math.max(to, 0), steps.length - 1)];
    setCurrent(stepKey(s));
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const next = async () => {
    setErr('');
    try {
      if ('modeId' in step) {
        const d = drafts[step.modeId];
        if (d) await saveMode.mutateAsync({ id: step.modeId, input: d });
      } else if ((step.kind === 'placeFacts' || step.kind === 'food') && placeFacts) {
        await savePlace.mutateAsync(placeFacts);
      } else if (step.kind === 'modes' && modes.length === 0) {
        setErr('Add at least one mode to go on.');
        return;
      }
      go(index + 1);
    } catch (e) {
      setErr(errorText(e));
    }
  };

  if (isLoading) {
    return <div className="rounded-2xl border border-line bg-surface p-8 text-center text-sm text-muted">Loading your modes…</div>;
  }
  if (error || !data) {
    return <div className="rounded-2xl border border-rose-200 bg-rose-50 p-6 text-sm text-rose-700">{errorText(error)}</div>;
  }

  const mode = 'modeId' in step ? modes.find((m) => m.id === step.modeId) : undefined;
  const draft = mode ? drafts[mode.id] : undefined;
  const setDraft = (patch: Partial<VendorModeInput>) =>
    mode && setDrafts((d) => ({ ...d, [mode.id]: { ...d[mode.id], ...patch } }));
  const busy = saveMode.isPending || savePlace.isPending;

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <div>
        <h1 className="text-2xl font-black tracking-tight">Modes</h1>
        <p className="text-sm text-muted">
          How your place changes through the day. About 10 minutes, ideally with your {BRAND_NAME} field rep. You can save and come back later.
        </p>
      </div>

      <div>
        <div className="mb-1 flex justify-between text-xs font-bold text-muted">
          <span>Step {index + 1} of {steps.length}</span>
          {mode && draft && <span className="text-ink">{formatModeHeader(draft)}</span>}
        </div>
        <div className="h-2 overflow-hidden rounded-full bg-black/5">
          <div className="h-full rounded-full bg-accent transition-all" style={{ width: `${((index + 1) / steps.length) * 100}%` }} />
        </div>
      </div>

      {err && <div className="rounded-xl bg-rose-50 p-3 text-sm font-bold text-rose-700">{err}</div>}

      <div className="rounded-2xl border border-line bg-surface p-5 shadow-sm">
        {step.kind === 'basics' && <BasicsStep business={business} />}
        {step.kind === 'modes' && (
          <ModesStep payload={data} business={business} onPayload={setPayload} onError={setErr} />
        )}
        {step.kind === 'best' && draft && <BestForStep draft={draft} setDraft={setDraft} />}
        {step.kind === 'vibe' && draft && <VibeStep draft={draft} setDraft={setDraft} />}
        {step.kind === 'factsPrice' && draft && <ModeFactsStep draft={draft} setDraft={setDraft} />}
        {step.kind === 'placeFacts' && placeFacts && <PlaceFactsStep facts={placeFacts} setFacts={setPlaceFacts} />}
        {step.kind === 'food' && placeFacts && <FoodStep facts={placeFacts} setFacts={setPlaceFacts} />}
        {step.kind === 'review' && <ReviewStep payload={data} business={business} onPayload={setPayload} onEdit={(k) => go(steps.findIndex((s) => stepKey(s) === k))} />}
      </div>

      <div className="flex items-center justify-between">
        <button
          onClick={() => go(index - 1)}
          disabled={index === 0 || busy}
          className="inline-flex items-center gap-2 rounded-xl border border-line px-4 py-2.5 text-sm font-bold hover:bg-black/5 disabled:opacity-40"
        >
          <ArrowLeft size={16} /> Back
        </button>
        {step.kind !== 'review' && (
          <button
            onClick={next}
            disabled={busy}
            className="inline-flex items-center gap-2 rounded-xl bg-accent px-5 py-2.5 text-sm font-bold text-white shadow-sm hover:opacity-95 disabled:opacity-60"
          >
            {busy ? 'Saving…' : step.kind === 'basics' ? 'Looks right' : 'Save and continue'} <ArrowRight size={16} />
          </button>
        )}
      </div>
    </div>
  );
}

// ---- shared bits ---------------------------------------------------------

function StepTitle({ code, title, subtitle }: { code: string; title: string; subtitle?: string }) {
  return (
    <div className="mb-4">
      <p className="text-[11px] font-bold uppercase tracking-wide text-accent">{code}</p>
      <h2 className="text-lg font-black">{title}</h2>
      {subtitle && <p className="mt-0.5 text-sm text-muted">{subtitle}</p>}
    </div>
  );
}

function Chip({ on, disabled, onClick, children, rank }: { on: boolean; disabled?: boolean; onClick: () => void; children: React.ReactNode; rank?: number }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled && !on}
      aria-pressed={on}
      className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-sm font-bold transition ${
        on ? 'border-accent bg-accent text-white' : 'border-line bg-surface hover:bg-black/5'
      } disabled:opacity-40`}
    >
      {rank !== undefined && <span className="grid h-5 w-5 place-items-center rounded-full bg-white/25 text-[11px]">{rank}</span>}
      {children}
    </button>
  );
}

function omit<T>(rec: Record<string, T>, key: string): Record<string, T> {
  const out = { ...rec };
  delete out[key];
  return out;
}

function toggle(list: string[], id: string, max = Infinity): string[] {
  if (list.includes(id)) return list.filter((x) => x !== id);
  if (list.length >= max) return list;
  return [...list, id];
}

function Checkbox({ checked, onChange, label }: { checked: boolean; onChange: () => void; label: string }) {
  return (
    <label className="flex cursor-pointer items-center gap-2.5 rounded-xl border border-line px-3 py-2.5 text-sm hover:bg-black/5">
      <input type="checkbox" checked={checked} onChange={onChange} className="h-4 w-4 accent-[var(--accent)]" />
      <span className="font-semibold">{label}</span>
    </label>
  );
}

function tierFor(spend: number) {
  if (!spend || spend <= 0) return undefined;
  const tier = budgetTierForSpend(spend);
  return taxonomy.budget_tiers.find((t) => t.tier === tier);
}

function sliderWord(id: string, value: number) {
  const s = taxonomy.sliders.find((x) => x.id === id);
  if (!s) return '';
  return (s.summary.find((w) => value <= w.max) ?? s.summary[s.summary.length - 1])?.word ?? '';
}

const companyLabel = (id: string) => taxonomy.company.find((c) => c.id === id)?.vendor_label ?? taxonomyLabel(id) ?? id;
const dietLabel = (id: string) => taxonomy.dietary.find((c) => c.id === id)?.vendor_label ?? taxonomyLabel(id) ?? id;

// ---- V1–V2 ---------------------------------------------------------------

function BasicsStep({ business }: { business?: Vendor }) {
  const hours = business?.profile?.hours;
  return (
    <div>
      <StepTitle code="V1–V2 · Basics and opening hours" title="Is this right?" subtitle="Your name, location and hours come from your Profile. Fix anything there first." />
      <dl className="grid gap-3 text-sm sm:grid-cols-2">
        <div>
          <dt className="text-xs font-bold text-muted">Business</dt>
          <dd className="font-bold">{business?.name ?? '…'}</dd>
        </div>
        <div>
          <dt className="text-xs font-bold text-muted">Area</dt>
          <dd className="font-bold">{business?.town || 'Not set'}</dd>
        </div>
      </dl>
      <div className="mt-4">
        <p className="mb-1 text-xs font-bold text-muted">When are you open?</p>
        {hours ? (
          <ul className="grid gap-1 text-sm sm:grid-cols-2">
            {WEEKDAYS.map((d) => {
              const h = hours[d];
              return (
                <li key={d} className="flex justify-between rounded-lg bg-black/[0.03] px-3 py-1.5">
                  <span className="font-semibold capitalize">{d}</span>
                  <span>{!h ? '—' : h.closed ? 'Closed' : `${h.open}–${h.close}`}</span>
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="text-sm text-muted">No opening hours yet.</p>
        )}
      </div>
      <Link href="/profile" className="mt-4 inline-block text-sm font-bold text-accent hover:underline">
        Edit in Profile
      </Link>
    </div>
  );
}

// ---- V3 ------------------------------------------------------------------

/** One mode covering the opening hours ("No, it's the same all day"). */
function allDayMode(business?: Vendor): VendorModeInput {
  const base = emptyModeInput('All day');
  const hours = business?.profile?.hours;
  if (!hours) return { ...base, start: '08:00', end: '22:00' };
  const toMin = (s: string) => {
    const [h, m] = s.split(':').map(Number);
    return h * 60 + (m || 0);
  };
  const days: ModeDay[] = [];
  let start = Infinity;
  let end = -Infinity;
  WEEKDAYS.forEach((d, i) => {
    const h = hours[d];
    if (!h || h.closed || !h.open || !h.close) return;
    days.push(MODE_DAYS[i].id);
    const o = toMin(h.open);
    let c = toMin(h.close);
    if (c <= o) c += 1440;
    start = Math.min(start, o);
    end = Math.max(end, c);
  });
  if (!days.length || !Number.isFinite(start)) return { ...base, start: '08:00', end: '22:00' };
  if (end - start >= 1440) end = start + 1439;
  const fmt = (m: number) => `${String(Math.floor((m % 1440) / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
  return { ...base, days, start: fmt(start), end: fmt(end) };
}

function ModesStep({
  payload, business, onPayload, onError,
}: {
  payload: VendorModesPayload;
  business?: Vendor;
  onPayload: (p: VendorModesPayload) => void;
  onError: (msg: string) => void;
}) {
  const modes = payload.modes;
  const [adding, setAdding] = useState<VendorModeInput | null>(null);
  const [editing, setEditing] = useState<Record<string, VendorModeInput>>({});
  const [busy, setBusy] = useState(false);

  const run = async (fn: () => Promise<VendorModesPayload>) => {
    setBusy(true);
    onError('');
    try {
      onPayload(await fn());
      return true;
    } catch (e) {
      onError(errorText(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const clash = (input: VendorModeInput, exceptId?: string) =>
    modes.some((m) => m.id !== exceptId && modesOverlap(input, editing[m.id] ?? m));

  // Occasions that no longer fit the new hours are dropped before saving.
  const fitOccasions = (input: VendorModeInput): VendorModeInput => {
    const allowed = new Set(occasionsForWindow(input.start, input.end).map((o) => o.id));
    return { ...input, occasions: input.occasions.filter((o) => allowed.has(o)) };
  };

  const create = async (input: VendorModeInput) => {
    if (clash(input)) return onError(OVERLAP);
    if (await run(() => api.post('/vendor/modes', fitOccasions(input)))) setAdding(null);
  };

  const saveEdit = async (m: VendorMode) => {
    const input = editing[m.id];
    if (!input) return;
    if (clash(input, m.id)) return onError(OVERLAP);
    const fitted = fitOccasions(input);
    const dropped = input.occasions.filter((o) => !fitted.occasions.includes(o));
    if (await run(() => api.put(`/vendor/modes/${m.id}`, fitted))) {
      setEditing((s) => omit(s, m.id));
      if (dropped.length) {
        onError(`${dropped.map((o) => taxonomyLabel(o)).join(', ')} no longer fit these hours, so we took them off. Pick new ones in the next steps.`);
      }
    }
  };

  const move = (i: number, dir: -1 | 1) => {
    const ids = modes.map((m) => m.id);
    const j = i + dir;
    if (j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    run(() => api.put('/vendor/modes/order', { ids }));
  };

  return (
    <div>
      <StepTitle
        code="V3 · Modes"
        title="Does your place change through the day?"
        subtitle="Many places are a café in the morning and a bar at night. Guests look for different things at different times, so tell us about each one."
      />
      <p className="mb-4 rounded-xl bg-accent/5 px-3 py-2 text-sm text-ink">
        Most places have 1 or 2. Bars that do lunch and nights usually have 2.
      </p>

      {modes.length === 0 && !adding && (
        <div className="grid gap-3 sm:grid-cols-2">
          <button
            disabled={busy}
            onClick={() => create(allDayMode(business))}
            className="rounded-2xl border border-line p-4 text-left hover:border-accent hover:bg-accent/5"
          >
            <p className="font-bold">No, it&apos;s the same all day</p>
            <p className="mt-1 text-xs text-muted">One mode covering your opening hours.</p>
          </button>
          <button
            disabled={busy}
            onClick={() => setAdding(emptyModeInput(''))}
            className="rounded-2xl border border-line p-4 text-left hover:border-accent hover:bg-accent/5"
          >
            <p className="font-bold">Yes, it changes</p>
            <p className="mt-1 text-xs text-muted">Add up to {MODE_LIMITS.modes} modes, e.g. Café and Bar.</p>
          </button>
        </div>
      )}

      <div className="space-y-3">
        {modes.map((m, i) => {
          const e = editing[m.id];
          return (
            <div key={m.id} className="rounded-2xl border border-line p-4">
              {e ? (
                <ModeWhenForm
                  value={e}
                  onChange={(v) => setEditing((s) => ({ ...s, [m.id]: v }))}
                  overlaps={clash(e, m.id)}
                  onCancel={() => setEditing((s) => omit(s, m.id))}
                  onSave={() => saveEdit(m)}
                  busy={busy}
                />
              ) : (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <p className="font-extrabold">{m.name}</p>
                    <p className="text-sm text-muted">
                      {formatModeDays(m.days)} · {m.start}–{m.end}
                      {crossesMidnight(m.start, m.end) && ' (past midnight)'}
                    </p>
                  </div>
                  <div className="flex items-center gap-1">
                    <button aria-label="Move up" disabled={busy || i === 0} onClick={() => move(i, -1)} className="rounded-lg p-1.5 hover:bg-black/5 disabled:opacity-30"><ArrowUp size={15} /></button>
                    <button aria-label="Move down" disabled={busy || i === modes.length - 1} onClick={() => move(i, 1)} className="rounded-lg p-1.5 hover:bg-black/5 disabled:opacity-30"><ArrowDown size={15} /></button>
                    <button onClick={() => setEditing((s) => ({ ...s, [m.id]: modeToInput(m) }))} className="rounded-lg border border-line px-3 py-1.5 text-xs font-bold hover:bg-black/5">Edit</button>
                    <button
                      aria-label={`Delete ${m.name}`}
                      disabled={busy}
                      onClick={() => {
                        if (window.confirm(`Delete the ${m.name} mode?`)) run(() => api.del(`/vendor/modes/${m.id}`));
                      }}
                      className="rounded-lg border border-rose-200 p-1.5 text-rose-600 hover:bg-rose-50"
                    >
                      <Trash2 size={14} />
                    </button>
                  </div>
                </div>
              )}
            </div>
          );
        })}

        {adding && (
          <div className="rounded-2xl border border-accent/40 bg-accent/5 p-4">
            <ModeWhenForm
              value={adding}
              onChange={setAdding}
              overlaps={clash(adding)}
              onCancel={() => setAdding(null)}
              onSave={() => create(adding)}
              busy={busy}
            />
          </div>
        )}
      </div>

      {modes.length > 0 && !adding && modes.length < MODE_LIMITS.modes && (
        <button
          onClick={() => setAdding(emptyModeInput(''))}
          className="mt-4 inline-flex items-center gap-2 rounded-xl border border-line px-4 py-2 text-sm font-bold hover:bg-black/5"
        >
          <Plus size={15} /> Yes, add another mode (max {MODE_LIMITS.modes})
        </button>
      )}

      {payload.warnings.length > 0 && (
        <ul className="mt-4 space-y-1 rounded-xl bg-amber-50 p-3 text-xs font-semibold text-amber-800">
          {payload.warnings.map((w) => <li key={w}>{w}</li>)}
        </ul>
      )}
    </div>
  );
}

function ModeWhenForm({
  value, onChange, overlaps, onCancel, onSave, busy,
}: {
  value: VendorModeInput;
  onChange: (v: VendorModeInput) => void;
  overlaps: boolean;
  onCancel: () => void;
  onSave: () => void;
  busy: boolean;
}) {
  return (
    <div className="space-y-3">
      <div>
        <label className="mb-1 block text-xs font-bold">Name</label>
        <input
          value={value.name}
          maxLength={MODE_LIMITS.nameChars}
          onChange={(e) => onChange({ ...value, name: e.target.value })}
          placeholder='e.g. "Café", "Bar"'
          className="w-full rounded-xl border border-line px-3 py-2 text-sm"
        />
      </div>
      <div>
        <p className="mb-1 text-xs font-bold">Days</p>
        <div className="flex flex-wrap gap-1.5">
          {MODE_DAYS.map((d) => (
            <Chip key={d.id} on={value.days.includes(d.id)} onClick={() => onChange({ ...value, days: toggle(value.days, d.id) as ModeDay[] })}>
              {d.short}
            </Chip>
          ))}
        </div>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <label className="mb-1 block text-xs font-bold">From</label>
          <input type="time" value={value.start} onChange={(e) => onChange({ ...value, start: e.target.value })} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
        </div>
        <div>
          <label className="mb-1 block text-xs font-bold">To</label>
          <input type="time" value={value.end} onChange={(e) => onChange({ ...value, end: e.target.value })} className="w-full rounded-xl border border-line px-3 py-2 text-sm" />
        </div>
      </div>
      {crossesMidnight(value.start, value.end) && (
        <p className="inline-flex items-center gap-1.5 text-xs text-muted"><Moon size={13} /> Runs past midnight into the next day.</p>
      )}
      {overlaps && <p className="text-xs font-bold text-rose-600">{OVERLAP}</p>}
      <div className="flex justify-end gap-2">
        <button onClick={onCancel} className="rounded-lg border border-line px-3 py-1.5 text-xs font-bold hover:bg-black/5">Cancel</button>
        <button
          onClick={onSave}
          disabled={busy || !value.name.trim() || value.days.length === 0 || value.start === value.end || overlaps}
          className="inline-flex items-center gap-1 rounded-lg bg-accent px-3 py-1.5 text-xs font-bold text-white disabled:opacity-50"
        >
          <Check size={13} /> Save mode
        </button>
      </div>
    </div>
  );
}

// ---- V4 (per mode) -------------------------------------------------------

type DraftProps = { draft: VendorModeInput; setDraft: (patch: Partial<VendorModeInput>) => void };

function BestForStep({ draft, setDraft }: DraftProps) {
  const allowed = occasionsForWindow(draft.start, draft.end);
  return (
    <div>
      <StepTitle code="V4 · What you're best for" title="What are guests coming for in this mode?" subtitle="Pick up to 3, best one first." />
      <div className="flex flex-wrap gap-2">
        {allowed.map((o) => {
          const rank = draft.occasions.indexOf(o.id);
          return (
            <Chip
              key={o.id}
              on={rank >= 0}
              rank={rank >= 0 ? rank + 1 : undefined}
              disabled={draft.occasions.length >= MODE_LIMITS.occasions}
              onClick={() => setDraft({ occasions: toggle(draft.occasions, o.id, MODE_LIMITS.occasions) })}
            >
              {o.label}
            </Chip>
          );
        })}
      </div>
      <p className="mt-2 text-xs text-muted">Only occasions that fit {draft.start}–{draft.end} are shown. Tap again to remove.</p>

      <h3 className="mt-6 text-base font-black">Who is it great for?</h3>
      <p className="mb-2 text-sm text-muted">Pick up to 3.</p>
      <div className="flex flex-wrap gap-2">
        {taxonomy.company.map((c) => (
          <Chip
            key={c.id}
            on={draft.company.includes(c.id)}
            disabled={draft.company.length >= MODE_LIMITS.company}
            onClick={() => setDraft({ company: toggle(draft.company, c.id, MODE_LIMITS.company) })}
          >
            {c.vendor_label ?? c.label}
          </Chip>
        ))}
      </div>
    </div>
  );
}

// ---- V5 (per mode) -------------------------------------------------------

function VibeStep({ draft, setDraft }: DraftProps) {
  const vibeTags = useVibeTags();
  const vibeLabel = useVibeTagLabel();
  // A tag the admin has since hidden stays listed while picked, so it can be untaken.
  const shown = [...vibeTags.map((v) => v.id), ...draft.vibeTags.filter((id) => !vibeTags.some((v) => v.id === id))];
  return (
    <div>
      <StepTitle code="V5 · Vibe" title="How does it feel in this mode?" />
      <div className="space-y-6">
        {taxonomy.sliders.map((s) => {
          const value = draft[s.id];
          return (
            <div key={s.id}>
              <label htmlFor={`slider-${s.id}`} className="text-sm font-black">{s.vendor_question}</label>
              <input
                id={`slider-${s.id}`}
                type="range"
                min={s.min}
                max={s.max}
                step={1}
                value={value}
                onChange={(e) => setDraft({ [s.id]: Number(e.target.value) } as Partial<VendorModeInput>)}
                className="mt-2 w-full accent-[var(--accent)]"
              />
              <div className="mt-1 grid grid-cols-3 text-[11px] font-semibold text-muted">
                <span>{s.vendor_labels['1']}</span>
                <span className="text-center">{s.vendor_labels['3']}</span>
                <span className="text-right">{s.vendor_labels['5']}</span>
              </div>
            </div>
          );
        })}
      </div>
      <h3 className="mt-6 text-base font-black">Pick up to 3 words that describe it</h3>
      <div className="mt-2 flex flex-wrap gap-2">
        {shown.map((id) => (
          <Chip
            key={id}
            on={draft.vibeTags.includes(id)}
            disabled={draft.vibeTags.length >= MODE_LIMITS.vibeTags}
            onClick={() => setDraft({ vibeTags: toggle(draft.vibeTags, id, MODE_LIMITS.vibeTags) })}
          >
            {vibeLabel(id)}
          </Chip>
        ))}
      </div>
    </div>
  );
}

// ---- V6 and V7, per mode -------------------------------------------------

function ModeFactsStep({ draft, setDraft }: DraftProps) {
  const tier = tierFor(draft.spendPerPersonLkr);
  return (
    <div>
      <StepTitle code="V6 · Facts in this mode" title="What do you have?" subtitle="Only tick what's true every time. We check these." />
      <div className="grid gap-2 sm:grid-cols-2">
        {tickableFacts('mode').map((f) => (
          <Checkbox key={f.id} label={f.label} checked={draft.modeFacts.includes(f.id)} onChange={() => setDraft({ modeFacts: toggle(draft.modeFacts, f.id) })} />
        ))}
      </div>
      <p className="mt-2 text-xs text-muted">
        Live music or DJ on some nights only? Add it as an <Link href="/events" className="font-bold text-accent hover:underline">Event</Link>, not here.
      </p>

      <h3 className="mt-6 text-base font-black">Typical spend per person</h3>
      <p className="mb-2 text-sm text-muted">What does one guest usually spend, for food and one drink?</p>
      <div className="flex flex-wrap items-center gap-3">
        <div className="flex items-center rounded-xl border border-line">
          <span className="pl-3 text-sm font-bold text-muted">LKR</span>
          <input
            type="number"
            min={0}
            step={100}
            inputMode="numeric"
            value={draft.spendPerPersonLkr || ''}
            onChange={(e) => setDraft({ spendPerPersonLkr: Math.max(0, Math.round(Number(e.target.value) || 0)) })}
            className="w-36 rounded-xl px-3 py-2 text-sm outline-none"
            placeholder="2,500"
          />
        </div>
        {tier && (
          <span className="rounded-full bg-accent/10 px-3 py-1 text-sm font-bold text-accent">
            {tier.label} · {tier.range_label}
          </span>
        )}
      </div>
    </div>
  );
}

// ---- V6 and V7, once per place -------------------------------------------

type FactsProps = { facts: VendorPlaceFacts; setFacts: (f: VendorPlaceFacts) => void };

function PlaceFactsStep({ facts, setFacts }: FactsProps) {
  return (
    <div>
      <StepTitle code="V6 · Facts" title="What do you have?" subtitle="Only tick what's true every time. We check these." />
      <div className="grid gap-2 sm:grid-cols-2">
        {tickableFacts('place').map((f) => (
          <Checkbox key={f.id} label={f.label} checked={facts.facts.includes(f.id)} onChange={() => setFacts({ ...facts, facts: toggle(facts.facts, f.id) })} />
        ))}
      </div>
      <h3 className="mt-6 text-base font-black">Anything your place stands for?</h3>
      <p className="mb-2 text-sm text-muted">Optional. Pick any that are true.</p>
      <div className="flex flex-wrap gap-2">
        {taxonomy.values.map((v) => (
          <Chip key={v.id} on={facts.values.includes(v.id)} onClick={() => setFacts({ ...facts, values: toggle(facts.values, v.id) })}>
            {v.label}
          </Chip>
        ))}
      </div>
    </div>
  );
}

function FoodStep({ facts, setFacts }: FactsProps) {
  return (
    <div>
      <StepTitle code="V7 · Food, drink and price" title="Cuisines" subtitle="Pick up to 3." />
      <div className="flex flex-wrap gap-2">
        {taxonomy.cuisines.map((c) => (
          <Chip
            key={c.id}
            on={facts.cuisines.includes(c.id)}
            disabled={facts.cuisines.length >= MODE_LIMITS.cuisines}
            onClick={() => setFacts({ ...facts, cuisines: toggle(facts.cuisines, c.id, MODE_LIMITS.cuisines) })}
          >
            {c.label}
          </Chip>
        ))}
      </div>
      <h3 className="mt-6 text-base font-black">Dietary</h3>
      <p className="mb-2 text-sm text-muted">Tick what you can always serve.</p>
      <div className="grid gap-2 sm:grid-cols-2">
        {taxonomy.dietary.map((d) => (
          <Checkbox key={d.id} label={d.vendor_label ?? d.label} checked={facts.dietaryOptions.includes(d.id)} onChange={() => setFacts({ ...facts, dietaryOptions: toggle(facts.dietaryOptions, d.id) })} />
        ))}
      </div>
      <p className="mt-3 text-xs text-muted">Spend per person is set for each mode.</p>
    </div>
  );
}

// ---- V10 -----------------------------------------------------------------

const MISSING_WORDS: Record<string, string> = {
  occasions: 'what guests come for',
  company: "who it's great for",
  spendPerPersonLkr: 'spend per person',
};

function SpottoCardPreview({ mode, placeFacts, name }: { mode: VendorMode; placeFacts: VendorPlaceFacts; name: string }) {
  const vibeLabel = useVibeTagLabel();
  const tier = taxonomy.budget_tiers.find((t) => t.tier === mode.budgetTier);
  const facts = [...placeFacts.facts, ...mode.modeFacts];
  return (
    <div className="rounded-2xl border border-line bg-surface p-4 shadow-sm">
      <div className="flex items-start justify-between gap-2">
        <div>
          <p className="text-base font-extrabold">{name}</p>
          <p className="text-xs font-bold text-muted">{formatModeHeader(mode)}</p>
        </div>
        {tier && <span className="rounded-full bg-black/5 px-2.5 py-0.5 text-[11px] font-bold">{tier.label}</span>}
      </div>
      <div className="mt-3 flex flex-wrap gap-1.5">
        {mode.occasions.map((o, i) => (
          <span key={o} className={`rounded-full px-2.5 py-1 text-xs font-bold ${i === 0 ? 'bg-accent text-white' : 'bg-accent/10 text-accent'}`}>
            {taxonomyLabel(o)}
          </span>
        ))}
      </div>
      <p className="mt-2 text-xs text-muted">
        {[sliderWord('energy', mode.energy), sliderWord('style', mode.style), sliderWord('crowd', mode.crowd)].join(' · ')}
        {mode.vibeTags.length > 0 && ` · ${mode.vibeTags.map(vibeLabel).join(', ')}`}
      </p>
      {mode.company.length > 0 && <p className="mt-1 text-xs text-muted">Great for: {mode.company.map(companyLabel).join(', ')}</p>}
      {facts.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1">
          {facts.map((f) => (
            <span key={f} className="rounded-md bg-black/5 px-2 py-0.5 text-[11px] font-semibold">{taxonomyLabel(f)}</span>
          ))}
        </div>
      )}
      {(placeFacts.cuisines.length > 0 || placeFacts.dietaryOptions.length > 0) && (
        <p className="mt-2 text-[11px] text-muted">
          {[...placeFacts.cuisines.map((c) => taxonomyLabel(c)), ...placeFacts.dietaryOptions.map(dietLabel)].join(' · ')}
        </p>
      )}
      {!mode.complete && (
        <p className="mt-3 rounded-lg bg-amber-50 px-2.5 py-1.5 text-xs font-bold text-amber-800">
          Still needs {mode.missing.map((m) => MISSING_WORDS[m] ?? m).join(', ')}.
        </p>
      )}
    </div>
  );
}

function ReviewStep({
  payload, business, onPayload, onEdit,
}: {
  payload: VendorModesPayload;
  business?: Vendor;
  onPayload: (p: VendorModesPayload) => void;
  onEdit: (stepKey: string) => void;
}) {
  const [err, setErr] = useState('');
  const submit = useMutation({
    mutationFn: () => api.post<VendorModesPayload>('/vendor/modes/submit'),
    onSuccess: (p) => {
      setErr('');
      onPayload(p);
    },
    onError: (e) => setErr(errorText(e)),
  });
  const ready = payload.modes.length > 0 && payload.modes.every((m) => m.complete);
  const submitted = payload.submittedAt && !payload.changedSinceSubmit;

  return (
    <div>
      <StepTitle code="V10 · Review and submit" title={`Your ${BRAND_NAME} card`} subtitle="This is how your place appears in the app, mode by mode." />
      <div className="grid gap-3 md:grid-cols-2">
        {payload.modes.map((m) => (
          <div key={m.id}>
            <SpottoCardPreview mode={m} placeFacts={payload.placeFacts} name={business?.name ?? ''} />
            <button onClick={() => onEdit(`best:${m.id}`)} className="mt-1 text-xs font-bold text-accent hover:underline">Edit {m.name}</button>
          </div>
        ))}
      </div>
      {payload.warnings.length > 0 && (
        <ul className="mt-4 space-y-1 rounded-xl bg-amber-50 p-3 text-xs font-semibold text-amber-800">
          {payload.warnings.map((w) => <li key={w}>{w}</li>)}
        </ul>
      )}
      <div className="mt-4 rounded-xl border border-dashed border-line p-3 text-sm text-muted">
        Optional, any time: <Link href="/offers" className="font-bold text-accent hover:underline">add a {BRAND_NAME} deal</Link> or{' '}
        <Link href="/events" className="font-bold text-accent hover:underline">add an event</Link>.
      </div>
      {err && <div className="mt-4 rounded-xl bg-rose-50 p-3 text-sm font-bold text-rose-700">{err}</div>}
      <div className="mt-5 flex flex-wrap items-center justify-between gap-3">
        <p className="text-xs text-muted">
          {submitted
            ? `Submitted for review on ${new Date(payload.submittedAt!).toLocaleDateString()}. Our field team will check your facts.`
            : payload.submittedAt
              ? 'You changed your modes since you last submitted.'
              : 'Our field team checks your facts before they are used to filter results.'}
        </p>
        <button
          onClick={() => submit.mutate()}
          disabled={!ready || submit.isPending || !!submitted}
          className="inline-flex items-center gap-2 rounded-xl bg-accent px-5 py-2.5 text-sm font-bold text-white shadow-sm hover:opacity-95 disabled:opacity-50"
        >
          {submit.isPending ? 'Submitting…' : submitted ? 'Submitted' : 'Submit for review'}
        </button>
      </div>
    </div>
  );
}
