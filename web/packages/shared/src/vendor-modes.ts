// Vendor modes (Matching & Onboarding Spec, sections 2 and 6): the parts of
// a vendor's day that get matched on their own, e.g. a café in the morning
// and a bar at night. Not the same thing as VENDOR_BUSINESS_MODES (business
// types). The server owns the rules (server/internal/vendormodes); these
// helpers mirror them so the portal can guide the vendor before saving.
// Tag fields hold taxonomy IDs; read labels with taxonomyLabel().
import { occasionsAllowedIn, taxonomy, type TaxonomyOccasion } from './taxonomy';

export type ModeDay = 'mon' | 'tue' | 'wed' | 'thu' | 'fri' | 'sat' | 'sun';

/** Monday first, as the server stores them. */
export const MODE_DAYS: { id: ModeDay; short: string }[] = [
  { id: 'mon', short: 'Mon' },
  { id: 'tue', short: 'Tue' },
  { id: 'wed', short: 'Wed' },
  { id: 'thu', short: 'Thu' },
  { id: 'fri', short: 'Fri' },
  { id: 'sat', short: 'Sat' },
  { id: 'sun', short: 'Sun' },
];

export const MODE_LIMITS = {
  modes: 3,
  occasions: 3,
  company: 3,
  vibeTags: 3,
  cuisines: 3,
  nameChars: 40,
} as const;

/** What a vendor or staff sends to save one mode. */
export interface VendorModeInput {
  name: string;
  days: ModeDay[];
  /** "HH:MM", Sri Lanka time. */
  start: string;
  /** "HH:MM"; earlier than start means it runs past midnight. */
  end: string;
  /** occ_*, ranked: first = best fit. */
  occasions: string[];
  /** comp_* */
  company: string[];
  /** 1–5 */
  energy: number;
  style: number;
  crowd: number;
  /** vibe_* */
  vibeTags: string[];
  /** feat_* with level "mode". */
  modeFacts: string[];
  spendPerPersonLkr: number;
}

export interface VendorMode extends VendorModeInput {
  id: string;
  vendorId: string;
  /** 1–4 from spend per person; 0 until a spend is set. */
  budgetTier: number;
  position: number;
  createdAt: string;
  updatedAt: string;
  /** Has occasions, company and a spend, so matching can use it. */
  complete: boolean;
  missing: ('occasions' | 'company' | 'spendPerPersonLkr')[];
  /** On right now, in Sri Lanka time. */
  activeNow: boolean;
}

/** Place-level facts (whole venue, every mode). */
export interface VendorPlaceFacts {
  /** feat_* with level "place". */
  facts: string[];
  /** cui_*, up to 3. */
  cuisines: string[];
  /** diet_* */
  dietaryOptions: string[];
  /** val_* */
  values: string[];
}

/** GET /vendor/modes and GET /admin/vendors/{id}/modes. */
export interface VendorModesPayload {
  modes: VendorMode[];
  placeFacts: VendorPlaceFacts;
  submittedAt: string | null;
  changedSinceSubmit: boolean;
  /** Days a mode runs outside the opening hours on file. */
  warnings: string[];
}

export function emptyModeInput(name = ''): VendorModeInput {
  return {
    name,
    days: ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'],
    start: '08:00',
    end: '17:00',
    occasions: [],
    company: [],
    energy: 3,
    style: 3,
    crowd: 3,
    vibeTags: [],
    modeFacts: [],
    spendPerPersonLkr: 0,
  };
}

export function modeToInput(m: VendorMode): VendorModeInput {
  return {
    name: m.name,
    days: m.days,
    start: m.start,
    end: m.end,
    occasions: m.occasions,
    company: m.company,
    energy: m.energy,
    style: m.style,
    crowd: m.crowd,
    vibeTags: m.vibeTags,
    modeFacts: m.modeFacts,
    spendPerPersonLkr: m.spendPerPersonLkr,
  };
}

function minutes(hhmm: string): number | null {
  const m = /^(\d{1,2}):(\d{2})$/.exec(hhmm.trim());
  if (!m) return null;
  const h = Number(m[1]);
  const mm = Number(m[2]);
  if (h > 23 || mm > 59) return null;
  return h * 60 + mm;
}

function blockAt(minute: number): string {
  for (const b of taxonomy.time_blocks) {
    const s = minutes(b.start);
    const e = minutes(b.end);
    if (s === null || e === null) continue;
    if (s <= e ? minute >= s && minute < e : minute >= s || minute < e) return b.id;
  }
  return taxonomy.time_block_fallback;
}

/** Time blocks (tb_*) a window from start to end touches, from start. */
export function timeBlocksIn(start: string, end: string): string[] {
  const s = minutes(start);
  const e = minutes(end);
  if (s === null || e === null || s === e) return [];
  let len = e - s;
  if (len <= 0) len += 1440;
  const out: string[] = [];
  for (let i = 0; i < len; i++) {
    const b = blockAt((s + i) % 1440);
    if (!out.includes(b)) out.push(b);
  }
  return out;
}

/** Occasions a mode with these hours may pick (spec V4). */
export function occasionsForWindow(start: string, end: string): TaxonomyOccasion[] {
  return occasionsAllowedIn(timeBlocksIn(start, end));
}

/** True when the window runs past midnight. */
export function crossesMidnight(start: string, end: string): boolean {
  const s = minutes(start);
  const e = minutes(end);
  return s !== null && e !== null && e < s;
}

/** "Thu–Sat", "Mon, Wed", "Every day". */
export function formatModeDays(days: readonly string[]): string {
  const idx = MODE_DAYS.map((d) => d.id as string);
  const sorted = [...days].filter((d) => idx.includes(d)).sort((a, b) => idx.indexOf(a) - idx.indexOf(b));
  if (sorted.length === 7) return 'Every day';
  if (sorted.length === 0) return 'No days';
  const label = (d: string) => MODE_DAYS[idx.indexOf(d)].short;
  const consecutive = sorted.every((d, i) => i === 0 || idx.indexOf(d) === idx.indexOf(sorted[i - 1]) + 1);
  if (consecutive && sorted.length >= 3) return `${label(sorted[0])}–${label(sorted[sorted.length - 1])}`;
  return sorted.map(label).join(', ');
}

/** The header the spec shows per mode, e.g. "Bar · Thu–Sat 18:00–02:00". */
export function formatModeHeader(m: Pick<VendorModeInput, 'name' | 'days' | 'start' | 'end'>): string {
  return `${m.name || 'Mode'} · ${formatModeDays(m.days)} ${m.start}–${m.end}`;
}

/** Whether two modes share any minute of the week (mirrors the server). */
export function modesOverlap(
  a: Pick<VendorModeInput, 'days' | 'start' | 'end'>,
  b: Pick<VendorModeInput, 'days' | 'start' | 'end'>,
): boolean {
  const windows = (m: Pick<VendorModeInput, 'days' | 'start' | 'end'>) => {
    const s = minutes(m.start);
    const e = minutes(m.end);
    if (s === null || e === null || s === e) return [];
    let len = e - s;
    if (len <= 0) len += 1440;
    return m.days.map((d) => {
      const i = MODE_DAYS.findIndex((x) => x.id === d);
      return [i * 1440 + s, i * 1440 + s + len] as const;
    });
  };
  const week = 7 * 1440;
  for (const [as, ae] of windows(a)) {
    for (const [bs, be] of windows(b)) {
      for (const shift of [-week, 0, week]) {
        if (as < be + shift && bs + shift < ae) return true;
      }
    }
  }
  return false;
}

/** Facts a vendor ticks at this level (the automatic happy-hour fact is left out). */
export function tickableFacts(level: 'place' | 'mode') {
  return taxonomy.facts.filter((f) => f.level === level && !f.auto);
}
