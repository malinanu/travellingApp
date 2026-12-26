// Vendor-category taxonomy for web/vendor and web/admin. The server is the
// single source: GET /categories (every category with its segment label,
// review questions, sort and active flag) and GET /categories/meta (the
// segments and the review-question catalogue). useCategoryTaxonomy
// (category-taxonomy.ts) loads both and swaps them into VENDOR_CATEGORIES
// and VENDOR_SEGMENTS below, so every helper in this file reads live data.
// The lists below are only the fallback until that load finishes (or if it
// fails); server/internal/seed/data.go seeds a fresh database.
//
// This package has no UI-framework dependency, so `icon` is a Lucide icon
// *name* (string), not a component — each app resolves it locally
// (web/vendor/lib/business-categories.ts owns the lucide-react import).

export type VendorSegment =
  | 'food_and_drink'
  | 'things_to_do'
  | 'shopping'
  | 'services'
  | 'brand'
  | 'future'
  // Admins can add segments (vendor_segments table).
  | (string & {});

export type PinTone = 'coral' | 'sun' | 'plum' | 'clay' | 'teal';

export interface VendorSegmentInfo {
  id: VendorSegment;
  label: string;
  /** From GET /categories/meta; absent in the built-in fallback. */
  pinTone?: PinTone;
  sort?: number;
  /** false for the affiliate-only "future" group. */
  onboardable?: boolean;
  active?: boolean;
}

/** One review sub-rating question (GET /categories/meta). */
export interface ReviewDimension {
  id: string;
  label: string;
  /** Lucide icon name. */
  icon: string;
  sort: number;
  active: boolean;
}

export interface CategoryMeta {
  /** Every segment, hidden and non-onboardable ones included. */
  segments: VendorSegmentInfo[];
  reviewDimensions: ReviewDimension[];
  vibeDimensions: string[];
  pinTones: PinTone[];
}

// The segments a business can sign up under: active and onboardable ones,
// in the server's order. "future" (accommodation/flight/insurance/transfer/
// booking platforms) is never among them. Replaced in place by
// applyCategoryTaxonomy.
export const VENDOR_SEGMENTS: VendorSegmentInfo[] = [
  { id: 'food_and_drink', label: 'Food & Drink' },
  { id: 'things_to_do', label: 'Things to do' },
  { id: 'shopping', label: 'Shopping' },
  { id: 'services', label: 'Services' },
  { id: 'brand', label: 'Brand Partner' },
];

/** Place.color pin-tone key per segment — mirrors
 * server/internal/domain/vendor_category.go's PinColorForSegment and
 * app/lib/core/theme/palette.dart's pinTones exactly. Keep all three in
 * sync if either changes. */
export const PIN_TONE_COLORS: Record<string, string> = {
  food_and_drink: '#F0682F', // coral
  things_to_do: '#EAA200', // sun
  shopping: '#7C5CFF', // plum
  services: '#C2683F', // clay
  brand: '#0B6F86', // teal
  future: '#0B6F86', // teal
};

/** Hex colour per pin tone key (app/lib/core/theme/palette.dart). */
export const PIN_TONE_HEX: Record<PinTone, string> = {
  coral: '#F0682F',
  sun: '#EAA200',
  plum: '#7C5CFF',
  clay: '#C2683F',
  teal: '#0B6F86',
};

export type BookingType = 'session' | 'table' | 'stay' | 'rental' | 'experience' | 'event';

export interface VendorCategory {
  id: string;
  label: string;
  segment: VendorSegment;
  /** Lucide icon name — resolve via a local icon-name→component map. */
  icon: string;
  /** Subset of "productive"/"loud"/"crowded" meaningful for this category
   * (e.g. "productive" doesn't mean anything for a beach bar). Omitted for
   * non-venue categories (brand partners) where vibe is irrelevant. */
  relevantVibeDimensions?: string[];
  /** This category's main booking flow, if any — undefined means not
   * bookable (walk-in businesses, brand partners). Mirrors
   * server/internal/domain/vendor_category.go's BookingType exactly. */
  bookingType?: BookingType;
  /** Every booking type the category's vendors may offer (a bar takes
   * tables and sells event tickets); absent means just bookingType. */
  allowedBookingTypes?: BookingType[];
  /** Review sub-rating question ids (ReviewDimension.id), in order; empty
   * means the review form asks none. Absent in the built-in fallback. */
  reviewDimensions?: string[];
  /** Order within the segment (lower first, then label). */
  sort?: number;
  /** false hides it from filters and sign-up pickers; existing businesses
   * keep it. Absent means active. */
  active?: boolean;
  /** Read-only copies of the segment's label, order and hidden switch. */
  segmentLabel?: string;
  segmentSort?: number;
  segmentHidden?: boolean;
}

export const VENDOR_CATEGORIES: VendorCategory[] = [
  // Food & Drink
  { id: 'restaurants', label: 'Restaurants', segment: 'food_and_drink', icon: 'UtensilsCrossed', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'table', allowedBookingTypes: ['table', 'event'] },
  { id: 'takeout', label: 'Takeout', segment: 'food_and_drink', icon: 'ShoppingBag', relevantVibeDimensions: ['crowded'] },
  { id: 'bars', label: 'Bars', segment: 'food_and_drink', icon: 'Martini', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'table', allowedBookingTypes: ['table', 'event'] },
  { id: 'delivery', label: 'Delivery', segment: 'food_and_drink', icon: 'Truck', relevantVibeDimensions: [] },
  { id: 'coffee', label: 'Coffee', segment: 'food_and_drink', icon: 'Coffee', relevantVibeDimensions: ['productive', 'loud', 'crowded'], bookingType: 'table' },

  // Things to do
  { id: 'parks', label: 'Parks', segment: 'things_to_do', icon: 'TreePine', relevantVibeDimensions: ['crowded'] },
  { id: 'gyms', label: 'Gyms', segment: 'things_to_do', icon: 'Dumbbell', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'session' },
  { id: 'art', label: 'Art', segment: 'things_to_do', icon: 'Image', relevantVibeDimensions: ['crowded'] },
  { id: 'attractions', label: 'Attractions', segment: 'things_to_do', icon: 'Ticket', relevantVibeDimensions: ['crowded'], bookingType: 'session' },
  { id: 'nightlife', label: 'Nightlife', segment: 'things_to_do', icon: 'Music', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'table', allowedBookingTypes: ['table', 'event'] },
  { id: 'live-music', label: 'Live music', segment: 'things_to_do', icon: 'Mic', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'table', allowedBookingTypes: ['table', 'event'] },
  { id: 'movies', label: 'Movies', segment: 'things_to_do', icon: 'Film', relevantVibeDimensions: ['crowded'], bookingType: 'session' },
  { id: 'museums', label: 'Museums', segment: 'things_to_do', icon: 'Landmark', relevantVibeDimensions: ['crowded'], bookingType: 'session' },
  { id: 'libraries', label: 'Libraries', segment: 'things_to_do', icon: 'Library', relevantVibeDimensions: ['productive', 'crowded'] },

  // Experiences: run by local hosts (no venue needed) or by venues.
  { id: 'bar-tours', label: 'Bar tours', segment: 'things_to_do', icon: 'Martini', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'wild-camping', label: 'Wild camping', segment: 'things_to_do', icon: 'Backpack', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'surf', label: 'Surf', segment: 'things_to_do', icon: 'Waves', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event', 'rental'] },
  { id: 'cooking', label: 'Cooking', segment: 'things_to_do', icon: 'ChefHat', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'whale-watching', label: 'Whale watching', segment: 'things_to_do', icon: 'Ship', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'workshops', label: 'Workshops', segment: 'things_to_do', icon: 'Hammer', relevantVibeDimensions: ['productive', 'crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'city-tours', label: 'City & cultural tours', segment: 'things_to_do', icon: 'Compass', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'safari-wildlife', label: 'Safari & wildlife', segment: 'things_to_do', icon: 'PawPrint', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'boat-trips', label: 'Boat trips', segment: 'things_to_do', icon: 'Anchor', relevantVibeDimensions: ['crowded'], bookingType: 'experience', allowedBookingTypes: ['experience', 'event'] },
  { id: 'events', label: 'Events', segment: 'things_to_do', icon: 'PartyPopper', relevantVibeDimensions: ['loud', 'crowded'], bookingType: 'event' },

  // Shopping
  { id: 'groceries', label: 'Groceries', segment: 'shopping', icon: 'ShoppingCart', relevantVibeDimensions: ['crowded'] },
  { id: 'beauty-supplies', label: 'Beauty supplies', segment: 'shopping', icon: 'Gem', relevantVibeDimensions: ['crowded'] },
  { id: 'car-dealers', label: 'Car dealers', segment: 'shopping', icon: 'Car', relevantVibeDimensions: ['crowded'] },
  { id: 'home-garden', label: 'Home & garden', segment: 'shopping', icon: 'Home', relevantVibeDimensions: ['crowded'] },
  { id: 'apparel', label: 'Apparel', segment: 'shopping', icon: 'Shirt', relevantVibeDimensions: ['crowded'] },
  { id: 'shopping-centers', label: 'Shopping centers', segment: 'shopping', icon: 'Store', relevantVibeDimensions: ['crowded'] },
  { id: 'electronics', label: 'Electronics', segment: 'shopping', icon: 'Tv', relevantVibeDimensions: ['crowded'] },
  { id: 'sporting-goods', label: 'Sporting goods', segment: 'shopping', icon: 'Trophy', relevantVibeDimensions: ['crowded'] },
  { id: 'convenience-stores', label: 'Convenience stores', segment: 'shopping', icon: 'Package', relevantVibeDimensions: ['crowded'] },

  // Services
  { id: 'hotels', label: 'Hotels', segment: 'services', icon: 'Building2', relevantVibeDimensions: ['crowded'], bookingType: 'stay' },
  { id: 'atms', label: 'ATMs', segment: 'services', icon: 'Banknote', relevantVibeDimensions: ['crowded'] },
  { id: 'beauty-salons', label: 'Beauty salons', segment: 'services', icon: 'Scissors', relevantVibeDimensions: ['crowded'], bookingType: 'session' },
  { id: 'car-rental', label: 'Car rental', segment: 'services', icon: 'Key', relevantVibeDimensions: ['crowded'], bookingType: 'rental' },
  { id: 'car-wash', label: 'Car wash', segment: 'services', icon: 'Droplets', relevantVibeDimensions: ['crowded'] },
  { id: 'dry-cleaning', label: 'Dry cleaning', segment: 'services', icon: 'WashingMachine', relevantVibeDimensions: ['crowded'] },
  { id: 'charging-stations', label: 'Charging stations', segment: 'services', icon: 'Zap', relevantVibeDimensions: ['crowded'] },
  { id: 'gas', label: 'Gas', segment: 'services', icon: 'Fuel', relevantVibeDimensions: ['crowded'] },
  { id: 'hospitals-clinics', label: 'Hospitals & clinics', segment: 'services', icon: 'Stethoscope', relevantVibeDimensions: ['crowded'], bookingType: 'session' },
  { id: 'mail-shipping', label: 'Mail & shipping', segment: 'services', icon: 'Mail', relevantVibeDimensions: ['crowded'] },
  { id: 'parking', label: 'Parking', segment: 'services', icon: 'SquareParking', relevantVibeDimensions: ['crowded'] },
  { id: 'pharmacies', label: 'Pharmacies', segment: 'services', icon: 'Pill', relevantVibeDimensions: ['crowded'] },

  // Brand
  { id: 'beverage-brand', label: 'Beverage Brand', segment: 'brand', icon: 'GlassWater' },
  { id: 'alcohol-brand', label: 'Beer & Alcohol Brand', segment: 'brand', icon: 'Wine' },
  { id: 'food-brand', label: 'Food Brand', segment: 'brand', icon: 'UtensilsCrossed' },
  { id: 'lifestyle-brand', label: 'Lifestyle Brand', segment: 'brand', icon: 'Sparkles' },
  { id: 'tourism-company', label: 'Tourism Company', segment: 'brand', icon: 'Plane' },

  // "future" segment deliberately has no categories — see VENDOR_SEGMENTS.
];

// Every segment from the server (hidden ones too), for labels and pin tones.
let allSegments: VendorSegmentInfo[] = [];

/** Swaps the server's lists into VENDOR_CATEGORIES and VENDOR_SEGMENTS (in
 * place, so existing imports see them). An empty or missing list keeps the
 * current one. */
export function applyCategoryTaxonomy(categories?: VendorCategory[] | null, segments?: VendorSegmentInfo[] | null) {
  if (segments?.length) {
    allSegments = [...segments].sort((a, b) => (a.sort ?? 0) - (b.sort ?? 0) || a.label.localeCompare(b.label));
    VENDOR_SEGMENTS.splice(0, VENDOR_SEGMENTS.length,
      ...allSegments.filter((sg) => sg.active !== false && sg.onboardable !== false));
  }
  if (categories?.length) {
    VENDOR_CATEGORIES.splice(0, VENDOR_CATEGORIES.length, ...categories);
  }
}

/** Every segment the server knows (hidden ones too), falling back to
 * VENDOR_SEGMENTS before the server's list has loaded. */
export function allVendorSegments(): VendorSegmentInfo[] {
  return allSegments.length ? allSegments : VENDOR_SEGMENTS;
}

/** A segment's label, for any segment id. */
export function segmentLabel(segment: string | undefined): string {
  const sg = allVendorSegments().find((s) => s.id === segment);
  if (sg) return sg.label;
  const fromCategory = VENDOR_CATEGORIES.find((c) => c.segment === segment && c.segmentLabel)?.segmentLabel;
  return fromCategory || (segment ?? '');
}

/** A segment's pin colour (hex): its admin-set tone, else the built-in one. */
export function segmentPinColor(segment: string | undefined): string {
  const tone = allVendorSegments().find((s) => s.id === segment)?.pinTone;
  if (tone && PIN_TONE_HEX[tone]) return PIN_TONE_HEX[tone];
  return PIN_TONE_COLORS[segment ?? ''] ?? PIN_TONE_HEX.teal;
}

/** Whether a category is offered in filters and pickers. */
export function isActiveCategory(c: VendorCategory): boolean {
  return c.active !== false && !c.segmentHidden;
}

function bySortThenLabel(a: VendorCategory, b: VendorCategory): number {
  return (a.sort ?? 0) - (b.sort ?? 0) || a.label.localeCompare(b.label);
}

export function categoryById(id: string | undefined): VendorCategory | undefined {
  const norm = (id ?? '').toLowerCase().trim();
  return VENDOR_CATEGORIES.find((c) => c.id.toLowerCase() === norm);
}

/** Active categories of a segment, in their admin-set order. */
export function categoriesBySegment(segment: VendorSegment): VendorCategory[] {
  return VENDOR_CATEGORIES.filter((c) => c.segment === segment && isActiveCategory(c)).sort(bySortThenLabel);
}

/** Every active category in an onboardable segment — what a
 * registration/profile picker or admin dropdown should offer. */
export function onboardableCategories(): VendorCategory[] {
  const onboardable = new Set(VENDOR_SEGMENTS.map((s) => s.id));
  return VENDOR_CATEGORIES.filter((c) => isActiveCategory(c) && onboardable.has(c.segment));
}

/** Whether this category's vendors can take real bookings through the
 * platform — drives the vendor portal's Services/Bookings nav visibility. */
export function isBookableCategory(category: string | undefined): boolean {
  return !!categoryById(category)?.bookingType;
}

/** Every booking type a category allows (see VendorCategory.allowedBookingTypes). */
export function allowedBookingTypes(category: string | undefined): BookingType[] {
  const c = categoryById(category);
  if (!c?.bookingType) return [];
  return c.allowedBookingTypes?.length ? c.allowedBookingTypes : [c.bookingType];
}

/** True for categories that represent hostable experiences or events. */
export function isExperienceCategory(c: VendorCategory): boolean {
  return (
    c.bookingType === 'experience' ||
    c.bookingType === 'event' ||
    !!c.allowedBookingTypes?.includes('experience')
  );
}

/** Deduplicates and normalizes a vendor's selected categories, keeping the
 * primary category first for backward compatibility with single-category APIs. */
export function normalizeCategories(
  primary: string | undefined,
  categories?: string[] | null,
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const push = (id: string | undefined) => {
    const norm = (id ?? '').toLowerCase().trim();
    if (!norm || seen.has(norm)) return;
    const canonical = categoryById(norm)?.id ?? norm;
    if (seen.has(canonical)) return;
    seen.add(canonical);
    out.push(canonical);
  };
  push(primary);
  if (categories) {
    for (const c of categories) push(c);
  }
  return out;
}

export function categoriesByIds(ids: string[] | undefined | null): VendorCategory[] {
  if (!ids?.length) return [];
  return ids.map((id) => categoryById(id)).filter((c): c is VendorCategory => !!c);
}

export function isAnyBookableCategory(categories: (string | undefined)[] | undefined | null): boolean {
  return !!categories?.some((c) => isBookableCategory(c));
}

export function allowedBookingTypesForCategories(
  categories: (string | undefined)[] | undefined | null,
): BookingType[] {
  const seen = new Set<BookingType>();
  const out: BookingType[] = [];
  for (const cat of categories ?? []) {
    for (const bt of allowedBookingTypes(cat)) {
      if (!seen.has(bt)) {
        seen.add(bt);
        out.push(bt);
      }
    }
  }
  return out;
}

/** Segments shown during onboarding based on whether the business is a venue or experience host. */
export function segmentsForKind(kind: 'venue' | 'host'): VendorSegmentInfo[] {
  if (kind === 'host') {
    return [{ id: 'things_to_do', label: 'Experiences & Events' }];
  }
  // Only segments that have something to pick.
  return VENDOR_SEGMENTS.filter((s) => categoriesBySegment(s.id).length > 0);
}

/** Categories shown for a segment during onboarding, tailored to venue vs host. */
export function categoriesForSegmentAndKind(
  segment: VendorSegment,
  kind: 'venue' | 'host',
): VendorCategory[] {
  const items = categoriesBySegment(segment);
  if (kind === 'host') return items.filter(isExperienceCategory);
  return items;
}
