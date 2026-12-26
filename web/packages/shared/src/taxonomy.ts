// The shared Spotto tag list (Matching & Onboarding Spec, section 3): every
// tag, occasion, time block, budget tier and area ID that onboarding, the
// vendor portal, matching and analytics use. The server owns it
// (server/internal/taxonomy/taxonomy.json, also served at
// GET /api/v1/taxonomy); taxonomy.json next to this file is a byte-for-byte
// copy (scripts/sync-taxonomy.sh). Screens show labels from here and store
// IDs, never hard-coded labels.
import taxonomyJson from './taxonomy.json';

export type TaxonomyKind =
  | 'time_block'
  | 'occasion'
  | 'company'
  | 'vibe'
  | 'fact'
  | 'cuisine'
  | 'dietary'
  | 'value'
  | 'trip_focus'
  | 'area';

export type FactLevel = 'place' | 'mode';
export type SliderId = 'energy' | 'style' | 'crowd';

export interface TaxonomyItem {
  id: string;
  label: string;
  /** The vendor portal's wording, when it differs from the user side. */
  vendor_label?: string;
}

export interface TaxonomyTimeBlock {
  id: string;
  label: string;
  /** "HH:MM" in Sri Lanka time. */
  start: string;
  /** "HH:MM", exclusive; earlier than start when the block runs past midnight. */
  end: string;
}

export interface TaxonomyOccasion {
  id: string;
  label: string;
  /** 'visitor' for the trip layer's occasions; absent for everyone's. */
  audience?: 'visitor';
  /** Time blocks a vendor mode must touch to offer this occasion. */
  allowed_time_blocks: string[];
  /** Occasions that count as a partial match in scoring. */
  adjacent: string[];
}

export interface TaxonomySliderWord {
  min: number;
  max: number;
  word: string;
}

export interface TaxonomySlider {
  id: SliderId;
  min: number;
  max: number;
  default: number;
  /** Keyed "1", "3", "5". */
  labels: Record<string, string>;
  vendor_question: string;
  vendor_labels: Record<string, string>;
  summary: TaxonomySliderWord[];
}

export interface TaxonomyFact {
  id: string;
  label: string;
  level: FactLevel;
  /** Can also come from a vendor Event (live music, DJ, sports). */
  event_tag?: boolean;
  /** Set by the system (happy hour from a deal), not ticked by vendors. */
  auto?: boolean;
}

export interface TaxonomyTripFocus {
  id: string;
  label: string;
  phase: number;
  boosted_tags: string[];
}

export interface TaxonomyBudgetTier {
  tier: number;
  label: string;
  range_label: string;
  /** Inclusive. */
  min_lkr: number;
  /** Exclusive; null for the top tier. */
  max_lkr: number | null;
}

export interface TaxonomyArea {
  id: string;
  name: string;
  lat: number;
  lng: number;
  radius_km: number;
}

export interface TaxonomyPhotoTile {
  id: string;
  shows: string;
  image: string | null;
  energy: number;
  style: number;
  crowd: number;
  tags: string[];
}

export interface TaxonomyInterestChip {
  id: string;
  label: string;
  /** 'visitor' for the trip layer's chips; absent for everyone's. */
  audience?: 'visitor';
  tags: string[];
}

export interface SpottoTaxonomy {
  version: string;
  timezone: string;
  currency: string;
  time_block_fallback: string;
  time_blocks: TaxonomyTimeBlock[];
  occasions: TaxonomyOccasion[];
  company: TaxonomyItem[];
  sliders: TaxonomySlider[];
  vibe_tags: TaxonomyItem[];
  facts: TaxonomyFact[];
  cuisines: TaxonomyItem[];
  dietary: TaxonomyItem[];
  values: TaxonomyItem[];
  trip_focus_boost_min: number;
  trip_focus: TaxonomyTripFocus[];
  budget_tiers: TaxonomyBudgetTier[];
  areas: TaxonomyArea[];
  photo_tiles: TaxonomyPhotoTile[];
  interest_chips: TaxonomyInterestChip[];
}

/** The bundled taxonomy. */
export const taxonomy = taxonomyJson as SpottoTaxonomy;

const prefixKinds: Record<string, TaxonomyKind> = {
  tb: 'time_block',
  occ: 'occasion',
  comp: 'company',
  vibe: 'vibe',
  feat: 'fact',
  cui: 'cuisine',
  diet: 'dietary',
  val: 'value',
  trip: 'trip_focus',
  area: 'area',
};

/** What an ID is, from its prefix alone; null for an unknown prefix. */
export function taxonomyKind(id: string): TaxonomyKind | null {
  const i = id.indexOf('_');
  return i > 0 ? (prefixKinds[id.slice(0, i)] ?? null) : null;
}

const labels = new Map<string, string>();
for (const b of taxonomy.time_blocks) labels.set(b.id, b.label);
for (const o of taxonomy.occasions) labels.set(o.id, o.label);
for (const list of [taxonomy.company, taxonomy.vibe_tags, taxonomy.cuisines, taxonomy.dietary, taxonomy.values]) {
  for (const it of list) labels.set(it.id, it.label);
}
for (const f of taxonomy.facts) labels.set(f.id, f.label);
for (const t of taxonomy.trip_focus) labels.set(t.id, t.label);
for (const a of taxonomy.areas) labels.set(a.id, a.name);

/** Whether the ID is in the taxonomy (any list, areas included). */
export function hasTaxonomyId(id: string): boolean {
  return labels.has(id);
}

/** The display label for an ID, or undefined if unknown. */
export function taxonomyLabel(id: string): string | undefined {
  return labels.get(id);
}

/** Keeps known IDs, in order, without duplicates (unknown IDs are dropped). */
export function filterKnownTaxonomyIds(ids: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of ids) {
    const id = raw.trim();
    if (!labels.has(id) || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

export function factLevel(id: string): FactLevel | undefined {
  return taxonomy.facts.find((f) => f.id === id)?.level;
}

/** Tier 1–4 for a spend per person in LKR; minimums are inclusive (1,500 → 2). */
export function budgetTierForSpend(lkr: number): number {
  for (const t of taxonomy.budget_tiers) {
    if (lkr < t.min_lkr) continue;
    if (t.max_lkr === null || lkr < t.max_lkr) return t.tier;
  }
  return taxonomy.budget_tiers[0]?.tier ?? 0;
}

/** Occasions a vendor may pick for a mode that touches these time blocks. */
export function occasionsAllowedIn(timeBlockIds: readonly string[]): TaxonomyOccasion[] {
  const set = new Set(timeBlockIds);
  return taxonomy.occasions.filter((o) => o.allowed_time_blocks.some((b) => set.has(b)));
}

export function adjacentOccasions(id: string): string[] {
  return [...(taxonomy.occasions.find((o) => o.id === id)?.adjacent ?? [])];
}

export function taxonomyArea(id: string): TaxonomyArea | undefined {
  return taxonomy.areas.find((a) => a.id === id);
}
