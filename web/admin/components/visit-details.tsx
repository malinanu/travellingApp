'use client';

// Visit details: what a visitor needs to plan a stop at an attraction
// (stored in the place's data as "visit"; the trip planner reads it). Used
// by the Spots edit form and the Attraction review page.

import { taxonomy, taxonomyLabel } from '@spotto/shared';

export interface PlaceVisit {
  highlight?: boolean;
  bestTime?: string;
  visitMinutes?: number;
  /** 0 is free; absent is unknown. */
  entryPriceLkr?: number;
  occasions?: string[];
  bestMonths?: number[];
}

export const BEST_TIMES: { value: string; label: string }[] = [
  { value: '', label: 'Not set' },
  { value: 'early', label: 'Early morning' },
  { value: 'morning', label: 'Morning' },
  { value: 'afternoon', label: 'Afternoon' },
  { value: 'sunset', label: 'Sunset' },
  { value: 'evening', label: 'Evening' },
  { value: 'any', label: 'Any time' },
];

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** The occasions staff can pick: the visitor ones plus sunset. */
export const VISIT_OCCASIONS = taxonomy.occasions.filter((o) => o.audience === 'visitor' || o.id === 'occ_sunset');

/** The form's working copy; numbers are kept as typed. */
export interface VisitDraft {
  highlight: boolean;
  bestTime: string;
  visitMinutes: string;
  entryPriceLkr: string;
  occasions: string[];
  bestMonths: number[];
}

export function visitDraft(v?: PlaceVisit): VisitDraft {
  return {
    highlight: !!v?.highlight,
    bestTime: v?.bestTime ?? '',
    visitMinutes: v?.visitMinutes ? String(v.visitMinutes) : '',
    entryPriceLkr: v?.entryPriceLkr != null ? String(v.entryPriceLkr) : '',
    occasions: v?.occasions ?? [],
    bestMonths: v?.bestMonths ?? [],
  };
}

/** The API value for a draft; {} clears the visit details. */
export function visitFromDraft(d: VisitDraft): PlaceVisit {
  const out: PlaceVisit = {};
  if (d.highlight) out.highlight = true;
  if (d.bestTime) out.bestTime = d.bestTime;
  const mins = Math.round(Number(d.visitMinutes));
  if (d.visitMinutes.trim() && mins > 0) out.visitMinutes = mins;
  const price = Math.round(Number(d.entryPriceLkr));
  if (d.entryPriceLkr.trim() && Number.isFinite(price) && price >= 0) out.entryPriceLkr = price;
  if (d.occasions.length) out.occasions = d.occasions;
  if (d.bestMonths.length) out.bestMonths = [...d.bestMonths].sort((a, b) => a - b);
  return out;
}

/** Whether two visit values say the same thing. */
export function sameVisit(a?: PlaceVisit, b?: PlaceVisit) {
  return JSON.stringify(visitFromDraft(visitDraft(a))) === JSON.stringify(visitFromDraft(visitDraft(b)));
}

/** One line for a visit value, e.g. "Must-see · Morning · 90 min · Rs 2,500 · Temples & heritage · Jan–Mar". */
export function visitSummary(v?: PlaceVisit): string {
  if (!v) return '';
  const parts: string[] = [];
  if (v.highlight) parts.push('Must-see');
  if (v.bestTime) parts.push(BEST_TIMES.find((t) => t.value === v.bestTime)?.label ?? v.bestTime);
  if (v.visitMinutes) parts.push(`${v.visitMinutes} min`);
  if (v.entryPriceLkr != null) parts.push(v.entryPriceLkr === 0 ? 'Free' : `Rs ${v.entryPriceLkr.toLocaleString()}`);
  if (v.occasions?.length) parts.push(v.occasions.map((o) => taxonomyLabel(o) || o).join(', '));
  if (v.bestMonths?.length) parts.push(v.bestMonths.map((m) => MONTHS[m - 1]).join(' '));
  return parts.join(' · ');
}

function toggle<T>(list: T[], v: T): T[] {
  return list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
}

const on = { background: 'color-mix(in srgb, var(--accent) 14%, transparent)', borderColor: 'var(--accent)' };

/** The Visit details fields, inside the Spots form. */
export function VisitFields({ value, onChange }: { value: VisitDraft; onChange: (v: VisitDraft) => void }) {
  const set = (patch: Partial<VisitDraft>) => onChange({ ...value, ...patch });
  return (
    <div className="space-y-3">
      <label className="flex items-center gap-2 text-[12.5px] font-semibold">
        <input type="checkbox" checked={value.highlight} onChange={(e) => set({ highlight: e.target.checked })} />
        Must-see for visitors
      </label>
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <label className="block text-[12px] font-bold text-muted">Best time
          <select value={value.bestTime} onChange={(e) => set({ bestTime: e.target.value })} className="input w-full py-1.5 mt-1 text-ink font-normal">
            {BEST_TIMES.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
          </select>
        </label>
        <label className="block text-[12px] font-bold text-muted">Visit length (minutes)
          <input value={value.visitMinutes} inputMode="numeric" onChange={(e) => set({ visitMinutes: e.target.value })} placeholder="90" className="input w-full py-1.5 mt-1 font-normal" />
        </label>
        <label className="block text-[12px] font-bold text-muted">Entry price (LKR)
          <input value={value.entryPriceLkr} inputMode="numeric" onChange={(e) => set({ entryPriceLkr: e.target.value })} placeholder="0 = free, empty = unknown" className="input w-full py-1.5 mt-1 font-normal" />
        </label>
      </div>
      <fieldset>
        <legend className="text-[12px] font-bold text-muted mb-1">Good for</legend>
        <div className="flex flex-wrap gap-1.5">
          {VISIT_OCCASIONS.map((o) => (
            <button key={o.id} type="button" aria-pressed={value.occasions.includes(o.id)} className="btn py-1 px-2.5 text-[11.5px]"
              style={value.occasions.includes(o.id) ? on : undefined}
              onClick={() => set({ occasions: toggle(value.occasions, o.id) })}>{o.label}</button>
          ))}
        </div>
      </fieldset>
      <fieldset>
        <legend className="text-[12px] font-bold text-muted mb-1">Best months (none = all year)</legend>
        <div className="flex flex-wrap gap-1">
          {MONTHS.map((m, i) => (
            <button key={m} type="button" aria-pressed={value.bestMonths.includes(i + 1)} className="btn py-1 px-2 text-[11.5px]"
              style={value.bestMonths.includes(i + 1) ? on : undefined}
              onClick={() => set({ bestMonths: toggle(value.bestMonths, i + 1) })}>{m}</button>
          ))}
        </div>
      </fieldset>
    </div>
  );
}
