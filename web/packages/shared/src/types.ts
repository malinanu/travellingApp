// Hand-maintained TS mirror of the Go API's JSON shapes (see server/internal/domain).

export type Role = 'traveller' | 'vendor' | 'admin';
export type VendorStatus = 'pending' | 'approved' | 'rejected' | 'edits' | 'suspended';
export type OfferStatus = 'draft' | 'scheduled' | 'live' | 'ending' | 'ended';
export type ClaimStatus = 'claimed' | 'redeemed' | 'expired' | 'void';

export type VendorRole = 'owner' | 'staff' | 'manager';

export interface User {
  id: string;
  email: string;
  role: Role;
  name: string;
  country: string;
  travelStyle: string;
  interests: string[] | null;
  vendorId?: string;
  vendorRole?: VendorRole;
  createdAt: string;
  vendorStatus?: VendorStatus; // present on GET /me for vendor users
  /** True only for admin accounts listed in the server's SUPER_ADMIN_EMAILS. */
  isSuperAdmin?: boolean;
  /** Admin may hand vendor logins over to their owners (super-admins always). */
  canManageVendorLogins?: boolean;
  /** May write travel content in the Command Center (admins always can). */
  publisher?: boolean;
  /** Developer demo privilege (forces staging Mirissa location override). */
  demoPrivilege?: boolean;
  demoLocation?: string;
  demoLat?: number;
  demoLng?: number;
  adminGroupId?: string;
  adminGroupName?: string;
  adminPermissions?: string[];
  totpEnabled: boolean;
  phone: string;
  /** Confirmed with a one-time code (WhatsApp or SMS); a new number resets it. */
  phoneVerified: boolean;
  /** Confirmed through the emailed link, or by Google or Apple at sign-in; a new email resets it. */
  emailVerified: boolean;
  shareLocation: boolean;
  notifyRedemptions: boolean;
  notifyReviews: boolean;
  notifyPayouts: boolean;
  notifyGrowthTips: boolean;
  notifyWeeklyReport: boolean;
  /** Public R2 URL of the profile picture, or "" to fall back to initials. */
  avatarUrl: string;
}

/** One uploaded object in Cloudflare R2 — GET /vendor/media,
 * /admin/vendors/{id}/media. role is cover|gallery|promo|doc|avatar|... */
export interface Media {
  id: string;
  ownerType: string;
  ownerId: string;
  kind: 'image' | 'video' | 'doc' | 'audio';
  role: string;
  objectKey: string;
  url: string;
  /** A small (~320px) JPEG derivative for grid/list tiles — absent for
   * media uploaded before this existed, non-image kinds, or if generation
   * failed; fall back to `url` whenever this is missing. */
  thumbUrl?: string;
  contentType: string;
  size: number;
  width: number;
  height: number;
  uploadedBy: string;
  status: string;
  sort: number;
  createdAt: string;
}

export interface TeamMember {
  id: string;
  name: string;
  email: string;
  vendorRole: VendorRole;
  createdAt: string;
}

export interface TeamInvite {
  id: string;
  code: string;
  email?: string;
  role: 'staff' | 'manager';
  createdAt: string;
  expiresAt: string;
}

export interface TeamResponse {
  members: TeamMember[];
  invites: TeamInvite[];
}

/** A time-limited PIN grant giving a manager temporary Business Profile
 * edit access — see server/internal/http/vendor_grants.go. */
export interface VendorProfileGrant {
  id: string;
  vendorId: string;
  granteeId: string;
  createdBy: string;
  durationMins: number;
  createdAt: string;
  pinExpiresAt: string;
  redeemedAt?: string;
  accessExpiresAt?: string;
  revokedAt?: string;
  revokedBy?: string;
}

/** Joined, display-ready row for the platform admin's cross-vendor grant
 * list — GET /admin/vendor-grants. */
export interface AdminVendorProfileGrant extends VendorProfileGrant {
  vendorName: string;
  granteeName: string;
  ownerName: string;
  status: 'active' | 'pending' | 'expired' | 'revoked';
}

export interface AuthResponse {
  token: string;
  /** The session's refresh token (absent from servers before sessions). */
  refreshToken?: string;
  user: User;
}

/** Returned by POST /auth/login instead of AuthResponse when 2FA is enabled. */
export interface TwoFactorRequiredResponse {
  twoFactorRequired: true;
  twoFactorToken: string;
}

export function isTwoFactorRequired(
  res: AuthResponse | TwoFactorRequiredResponse,
): res is TwoFactorRequiredResponse {
  return (res as TwoFactorRequiredResponse).twoFactorRequired === true;
}

export interface TwoFactorSetupResponse {
  secret: string;
  otpauthUrl: string;
}

export interface Vendor {
  id: string;
  name: string;
  category: string;
  /** "venue" (a place people walk into) or "host" (a local running
   * experiences from a meeting point). */
  kind?: 'venue' | 'host';
  town: string;
  /** ISO 3166-1 alpha-2 code (e.g. "LK", "US") — picks the right public-
   * holiday calendar for the closure-prompt feature. Defaults to "LK". */
  country: string;
  regionId?: string;
  owner: string;
  status: VendorStatus;
  priority: string;
  docs: boolean;
  photos: number;
  wifi?: number;
  flags: string[] | null;
  note: string;
  tier: string;
  profile: VendorProfile;
  menu: StoredMenuDoc | null;
  submittedAt: string;
  lat: number;
  lng: number;
  /** Business Registration certificate number (e.g. "PV00334782") — Gemini
   * pre-fills this from an uploaded "br_cert" doc, always editable by the
   * vendor, then verified in the background against Sri Lanka's DRC eROC
   * registry. See brCertOcrStatus/brCertVerifyStatus for pipeline state. */
  brCertNumber: string;
  brCertOcrStatus: '' | 'pending' | 'done' | 'error';
  brCertVerifyStatus: '' | 'pending' | 'verified' | 'invalid' | 'manual_review';
  brCertCompanyName?: string;
  brCertMessage?: string;
  brCertAttempts?: number;
  brCertVerifiedAt?: string;
  badReviewCount?: number;
  flagged?: boolean;
  /** Crowdsourced Current Vibe reading for this vendor's synced place —
   * only present from GET /vendor/business (vendor's own view) and the
   * admin per-vendor vibe endpoint, undefined everywhere else. Distinct
   * from the vendor-entered Wi-Fi/speed "Connectivity & vibe" card, which
   * is self-reported, not traveller check-in data. */
  vibe?: VibeAggregate;
  /** The free period for deals; only in the admin vendor list. */
  dealsAccess?: VendorDealsAccess;
}

/** Where a vendor is with deals (GET /vendor/deals-access and
 * /admin/vendors/{id}/deals-access). Listing is always free; deals are free
 * until visitLimit staff-scanned visits in one calendar month or freeMonths
 * after the first deal, whichever comes first. After that new deals need
 * the tier's plan. */
export type DealsAccessStatus = 'not_started' | 'free' | 'subscribed' | 'needs_subscription';

export interface VendorDealsAccess {
  status: DealsAccessStatus;
  inFreePeriod: boolean;
  subscribed: boolean;
  canOfferDeals: boolean;
  /** Staff-scanned visits this calendar month (Sri Lanka time). */
  scannedThisMonth: number;
  visitLimit: number;
  /** When the free months run out; absent before the first deal or once ended. */
  freeEndsAt?: string;
  firstDealAt?: string;
  freeMonths: number;
  endedAt?: string;
  endReason?: '' | 'visits' | 'months';
  /** The tier deals need after the free period, and its monthly price (LKR). */
  tierName?: string;
  monthlyPrice: number;
}

/** Admin deals settings (GET/PUT /admin/settings/deals). */
export interface DealsSettings {
  freeVisitsPerMonth: number;
  freeMonths: number;
  /** Heads-up when this many visits are left in the month; 0 = off. */
  warnVisitsLeft: number;
  /** Heads-up this many days before the months run out; 0 = off. */
  warnDaysLeft: number;
  /** Days after the free period before a running deal with no end date
   * ends, for vendors without a plan; 0 = keeps running. */
  openEndedDealDays: number;
  /** Loyalty card: a second scan of a traveller inside this many minutes adds no stamp. */
  loyaltyStampGapMinutes: number;
  /** Loyalty card: a coupon used this close to a stamp is the same visit. */
  loyaltySameVisitMinutes: number;
  /** Loyalty card: how long a personal QR works before the app shows a new one. */
  loyaltyQrSeconds: number;
}

/** A vendor's loyalty card setup (GET/PUT /vendor/loyalty). */
export interface LoyaltyProgram {
  stampsNeeded: number;
  reward: string;
  active: boolean;
  updatedAt?: string;
}

export interface VendorLoyalty {
  /** Null until the vendor sets a card up. */
  program: LoyaltyProgram | null;
  /** Travellers see the card and staff can stamp it now. */
  offered: boolean;
  dealsAccess: VendorDealsAccess;
  stats: {
    holders: number;
    rewardsWaiting: number;
    stampsThisMonth: number;
    rewardsGivenThisMonth: number;
    stampsWithCouponThisMonth: number;
  };
  limits: {
    minStamps: number;
    maxStamps: number;
    maxRewardLength: number;
    stampGapMinutes: number;
    sameVisitMinutes: number;
  };
}

/** What happened on a loyalty card scan. */
export type LoyaltyScanStep =
  | 'stamped' | 'reward_earned' | 'reward_given' | 'too_soon' | 'paused' | 'qr_used' | 'qr_expired';

/** Current Vibe reading for a place — 1-5 per dimension (0 = no data yet),
 * averaged from real traveller check-ins. See sampleSize for how many
 * distinct travellers contributed within the rolling window. */
export interface VibeAggregate {
  productive: number;
  loud: number;
  crowded: number;
  sampleSize: number;
}

/** What guests said on the post-visit card about one place (or one of its
 * modes): "The vibe was quieter / as expected / livelier than expected",
 * "Would you go back?" and optional stars. energyShift is the average
 * answer, -1 (quieter) to +1 (livelier); guestEnergyReady from 10 answers. */
export interface VibeFeedbackSummary {
  modeId?: string;
  answers: number;
  quieter: number;
  asExpected: number;
  livelier: number;
  energyShift: number;
  guestEnergyReady: boolean;
  wouldReturnYes: number;
  wouldReturnNo: number;
  ratings: number;
  avgRating: number;
  dismissed: number;
}

/** One post-visit answer, as the admin panel lists it (no guest identity). */
export interface VisitFeedbackEntry {
  id: string;
  placeId: string;
  modeId?: string;
  visitKind: 'claim' | 'booking';
  visitRef: string;
  visitTime: string;
  vibeAnswer?: 'quieter' | 'as_expected' | 'livelier';
  wouldReturn?: boolean;
  rating?: number;
  createdAt: string;
}

/** GET /vendor/vibe-feedback and GET /admin/vendors/{id}/feedback. */
export interface VibeFeedbackResponse extends VibeFeedbackSummary {
  minAnswers: number;
  modes: VibeFeedbackSummary[];
  recent?: VisitFeedbackEntry[];
}

/** A traveller's rating/text for a Place; 1-2 star reviews count against the
 * owning vendor for the admin map's red-flag threshold. */
export interface Review {
  id: string;
  placeId: string;
  vendorId?: string;
  travellerId: string;
  rating: number;
  text: string;
  createdAt: string;
  travellerName?: string;
}

export type Weekday = 'monday' | 'tuesday' | 'wednesday' | 'thursday' | 'friday' | 'saturday' | 'sunday';
export const WEEKDAYS: Weekday[] = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'];

export interface DayHours {
  open: string;
  close: string;
  closed?: boolean;
}

/** An owner/manager's explicit open/closed decision for one date, recorded
 * via POST /vendor/holidays/decision — a Closed:true entry for today always
 * overrides the regular weekly `hours` schedule. */
export interface HolidayOverride {
  date: string; // "YYYY-MM-DD"
  name: string;
  closed: boolean;
}

/** An upcoming public holiday the vendor hasn't yet recorded a decision
 * for — GET /vendor/holidays/upcoming. */
export interface UpcomingHoliday {
  date: string; // "YYYY-MM-DD"
  name: string;
}

export type VendorBusinessMode =
  | 'dine_in'
  | 'experience'
  | 'stay'
  | 'cowork'
  | 'tour'
  | 'rental'
  | 'wellness'
  | 'shopping';

export interface VendorModeOption {
  id: VendorBusinessMode;
  label: string;
  description: string;
}

export const VENDOR_BUSINESS_MODES: VendorModeOption[] = [
  { id: 'dine_in', label: 'Dine-in & Café', description: 'Table service, café seating, or walk-in food & drinks.' },
  { id: 'experience', label: 'Experience', description: 'Workshops, surf lessons, cooking classes, or activities.' },
  { id: 'stay', label: 'Stay', description: 'Hotels, villas, hostels, or boutique accommodation.' },
  { id: 'cowork', label: 'Cowork', description: 'Dedicated desks, fast Wi-Fi, and work-friendly seating.' },
  { id: 'tour', label: 'Tour', description: 'Guided day trips, safaris, boat rides, or local walks.' },
  { id: 'rental', label: 'Rental', description: 'Surfboards, scooters, bikes, or gear hire.' },
  { id: 'wellness', label: 'Wellness', description: 'Yoga, spa, Ayurveda, or fitness sessions.' },
  { id: 'shopping', label: 'Shopping', description: 'Boutiques, craft markets, or local retail.' },
];

export interface VendorFactVerification {
  businessNameConfirmed?: boolean;
  locationPinConfirmed?: boolean;
  hoursConfirmed?: boolean;
  contactConfirmed?: boolean;
  pricingAccurate?: boolean;
  brCertSubmitted?: boolean;
  wifiSpeedTested?: boolean;
  safetyStandardsMet?: boolean;
  verifiedBy?: string;
  verifiedAt?: string;
  notes?: string;
}

export type VendorFactVerificationKey = keyof Omit<
  VendorFactVerification,
  'verifiedBy' | 'verifiedAt' | 'notes'
>;

export interface VendorFactVerificationItem {
  key: VendorFactVerificationKey;
  label: string;
  description: string;
  required?: boolean;
}

export const VENDOR_FACT_VERIFICATION_ITEMS: VendorFactVerificationItem[] = [
  {
    key: 'businessNameConfirmed',
    label: 'Business name & category match signage',
    description: 'Listing name and primary category accurately reflect what travelers see on arrival.',
    required: true,
  },
  {
    key: 'locationPinConfirmed',
    label: 'Map pin & address verified',
    description: 'Exact coordinates point to the entrance or meeting point.',
    required: true,
  },
  {
    key: 'hoursConfirmed',
    label: 'Opening hours & holiday closures current',
    description: 'Weekly schedule reflects actual open and closed times.',
  },
  {
    key: 'contactConfirmed',
    label: 'Direct phone / booking contact active',
    description: 'Travelers can reach your team on the listed number or link.',
  },
  {
    key: 'pricingAccurate',
    label: 'Menu, session & rate pricing accurate',
    description: 'Displayed LKR prices match on-site rates without hidden fees.',
  },
  {
    key: 'brCertSubmitted',
    label: 'Business registration / host ID on file',
    description: 'BR certificate or host verification document uploaded for review.',
  },
  {
    key: 'wifiSpeedTested',
    label: 'Wi-Fi availability & speed checked',
    description: 'Connectivity rating reflects a real speed test at the venue.',
  },
  {
    key: 'safetyStandardsMet',
    label: 'Safety & equipment standards met',
    description: 'Gear, food hygiene, or venue safety checks are in place.',
  },
];

/** Field team check before go-live (spec section 6, V10) —
 * GET/PATCH /admin/vendors/{id}/field-verification. Staff-only. */
export type FieldCheckMethod = 'visit' | 'video_call';
export type FieldCheckFactStatus = 'verified' | 'not_verified' | 'unchecked';
export type FieldCheckPhotoStatus = 'approved' | 'rejected' | 'unchecked';

export interface VendorFieldCheckFact {
  /** feat_* taxonomy ID, "amenity:<label>", or a self-check key. */
  id: string;
  label: string;
  group: 'facts' | 'amenities' | 'checklist';
  status: FieldCheckFactStatus;
  verifiedBy?: string;
  verifiedAt?: string;
}

export interface VendorFieldCheckPhoto extends Media {
  status: FieldCheckPhotoStatus;
  checkedBy?: string;
  checkedAt?: string;
}

export interface VendorFieldCheck {
  check: {
    vendorId: string;
    method?: FieldCheckMethod;
    notes: string;
    confirmedSpendLkr?: number;
    spendConfirmedBy?: string;
    spendConfirmedAt?: string;
    completedBy?: string;
    completedAt?: string;
    updatedBy?: string;
    updatedAt?: string;
  };
  facts: VendorFieldCheckFact[];
  photos: VendorFieldCheckPhoto[];
  vendorSpend: { priceRange?: string; spendPerPerson?: number };
  complete: boolean;
  /** What still has to be done before the check can be marked complete. */
  missing: string[];
  verifiedFactIds: string[];
}

export interface VendorFieldCheckUpdate {
  method?: FieldCheckMethod | '';
  notes?: string;
  /** 0 clears it. */
  confirmedSpendLkr?: number;
  facts?: Record<string, boolean>;
  photos?: Record<string, boolean>;
}

export interface VendorProfile {
  /** Full ordered list of selected category IDs when a business spans multiple
   * categories; `Vendor.category` remains the primary category. */
  categories?: string[];
  /** Operating modes supported by the vendor (e.g. dine_in, experience, stay, cowork, tour). */
  modes?: VendorBusinessMode[];
  /** Self-attested / admin-checked fact verification checklist for V1-V10 onboarding & profile. */
  factVerification?: VendorFactVerification;
  wifi?: { enabled: boolean; score: number; speed: number };
  bestTimes?: string[];
  seaView?: boolean;
  hours?: Partial<Record<Weekday, DayHours>>;
  holidayOverrides?: HolidayOverride[];
  amenities?: string[];
  blurb?: string;
  special?: string;
  popularFor?: string;
  targetCustomer?: string;
  priceRange?: string;
  reservationNote?: string;
  contact?: { phone?: string; website?: string; instagram?: string; facebook?: string };
}

export interface MenuItem {
  id: string;
  name: string;
  price: number;
  desc: string;
  img?: string | null;
  icon: string;
  /** Whitelist, not a blacklist: absent = available every day (the default,
   * and the state of every item that predates this field). Once present,
   * only days explicitly mapped to `true` are shown to travellers — an
   * unlisted or `false` day is excluded. Only ever create this map when the
   * vendor deliberately restricts to specific days. */
  availableDays?: Partial<Record<Weekday, boolean>>;
}

export interface MenuSection {
  id: string;
  name: string;
  items: MenuItem[];
  /** Same whitelist semantics as MenuItem.availableDays. */
  availableDays?: Partial<Record<Weekday, boolean>>;
}

/** A whole named menu the vendor can create and manually toggle live — see
 * StoredMenuDoc.activePresetId. Only one preset is served to travellers at
 * a time, chosen by the owner, independent of which one they're editing. */
export interface MenuPreset {
  id: string;
  name: string;
  sections: MenuSection[];
}

/** Wire/storage shape for Vendor.menu and GET/PUT /vendor/menu. May still be
 * the pre-preset legacy shape ({} or {sections:[...]}) for any vendor who
 * hasn't resaved since presets shipped — the vendor portal normalizes this
 * into an implicit single preset on load (see menu/page.tsx), never assume
 * `presets` is populated. */
export interface StoredMenuDoc {
  sections?: MenuSection[]; // legacy-only, ignored once `presets` is non-empty
  presets?: MenuPreset[];
  activePresetId?: string;
}

export interface Offer {
  id: string;
  vendorId: string;
  title: string;
  type: string;
  value: string;
  status: OfferStatus;
  start: string;
  end: string;
  startsAt?: string;
  endsAt?: string;
  terms?: string;
  category?: string;
  reservationRequired?: boolean;
  /** Reserve-to-unlock: the bookable service a traveller books to get this
   * deal's code. Only set when reservationRequired is true. */
  serviceId?: string;
  /** Coupon limit; 0 means unlimited. */
  limit: number;
  /** What `limit` counts: all coupons ('total', the default) or each day's ('day'). */
  limitPer?: 'total' | 'day';
  /** Daily hours, "HH:MM" Sri Lankan time (e.g. 14:00-17:00). Unset means all day.
   * An end at or before the start runs past midnight. */
  dailyStart?: string;
  dailyEnd?: string;
  /** Coupons that can still be claimed now (today's, for a per-day limit).
   * Unset when the deal has no limit. Expired unused coupons come back. */
  couponsLeft?: number;
  /** Live-computed from real claims, not a stored counter. */
  claimed: number;
  /** Live-computed from real claims, not a stored counter. */
  redeemed: number;
  /** Coupons whose customer said "yes, I used it" (their word, not a staff
   * scan; never added to redeemed). */
  customerUsed?: number;
  /** Real traveller impressions, via POST /offers/:id/view. */
  views: number;
  updatedAt?: string;
}

export interface Claim {
  id: string;
  code: string;
  placeId: string;
  /** Links back to the specific vendor Offer, when resolvable. */
  offerId?: string;
  offerLabel: string;
  offerValue: string;
  vendorId?: string;
  travellerId: string;
  status: ClaimStatus;
  claimedAt: string;
  redeemedAt?: string;
  /** When an unused coupon stops working (the end of its deal's window). */
  expiresAt?: string;
  /** Venue the coupon is for. */
  placeName?: string;
  /** The staff account that scanned it, and their name. */
  redeemedBy?: string;
  redeemedByName?: string;
  /** The customer's answer to "Did you use this deal?": unset until they
   * answer. Their word only, kept apart from the staff scan. */
  confirmedByCustomer?: boolean;
  travellerName?: string;
  travellerCountry?: string;
  travellerStyle?: string;
}

export type ValidateResult = 'valid' | 'already_redeemed' | 'wrong_vendor' | 'unknown' | 'not_paid' | 'cancelled' | 'booking_cancelled' | 'expired' | 'outside_window' | 'loyalty';

export interface ValidateResponse {
  result: ValidateResult;
  claim?: Claim;
  /** Set instead of `claim` when the scanned/entered code is a BOOK- code
   * (booking check-in) rather than a SPOTTO- code (offer redemption) — see
   * server's handleValidate prefix dispatch. */
  booking?: Booking;
  redeemedAt?: string;
  /** Set with result 'booking_cancelled': the status of the booking that
   * unlocked this deal code. */
  bookingStatus?: BookingStatus;
  /** Set with result 'expired': when the coupon's window ended. */
  expiresAt?: string;
  /** Set with result 'outside_window': the deal's daily hours, e.g. "2:00 PM - 5:00 PM". */
  hours?: string;
  /** Deal coupons: the line explaining the result ("This coupon is for another venue."). */
  reason?: string;
  /** Set with result 'loyalty': a traveller's loyalty card QR was scanned. */
  loyalty?: {
    step: LoyaltyScanStep;
    stamps: number;
    stampsNeeded: number;
    reward: string;
    status: 'collecting' | 'reward_ready' | 'redeemed' | '';
    travellerName: string;
    /** A coupon was used in the same visit (that visit is counted once, by the coupon). */
    withCoupon: boolean;
  };
}

export type BookingServiceType = 'session' | 'table' | 'stay' | 'rental' | 'experience' | 'event';
export type BookingStatus = 'awaiting_payment' | 'confirmed' | 'cancelled' | 'completed' | 'no_show' | 'expired';
export type PaymentStatus = 'not_required' | 'pending' | 'paid' | 'refunded' | 'partially_refunded' | 'failed';
export type PricingMode = 'free' | 'per_person' | 'per_booking' | 'per_night';
export type CapacityUnit = 'bookings' | 'guests';
export type Scheduling = 'weekly' | 'occurrences';

export interface ServiceAvailabilityWindow {
  start: string; // "HH:MM"
  end: string;
}
export type ServiceAvailabilityDoc = Record<string, ServiceAvailabilityWindow[]>;

/** One bookable thing a vendor offers (e.g. "Beginner surf lesson", "Deluxe
 * Room", "Dawn whale watch"). Paid services are paid for in the traveller
 * app through the payment gateway; money is in minor units (cents) of LKR. */
export interface BookableService {
  id: string;
  vendorId: string;
  type: BookingServiceType;
  name: string;
  description: string;
  /** How long one booking (or a dated occurrence, by default) lasts. */
  durationMins?: number;
  /** How much may be booked concurrently, counted in capacityUnit. */
  capacity: number;
  capacityUnit?: CapacityUnit;
  partySizeMin?: number;
  partySizeMax?: number;
  guestsPerRoom?: number; // stay only
  /** Optional extra text shown next to the price ("includes breakfast"). */
  priceLabel: string;
  priceMinor?: number;
  currency?: string;
  pricingMode?: PricingMode;
  /** Full refund when the traveller cancels at least this long before. */
  freeCancelHours?: number;
  /** Refund for later cancellations, 0–100. */
  lateCancelRefundPct?: number;
  scheduling?: Scheduling;
  /** "YYYY-MM-DD" Sri Lankan days a weekly service is closed. */
  blackoutDates?: string[];
  meetingPoint?: { note: string; lat?: number; lng?: number };
  /** Weekly windows for weekly-scheduled services (absent: the vendor's
   * own hours apply). */
  availability?: ServiceAvailabilityDoc;
  active: boolean;
  /** Set while an admin has taken the service down: it stays off, whatever
   * the vendor does, until an admin reinstates it. */
  takenDownAt?: string;
  /** The admin's note to the vendor about the takedown. */
  takedownReason?: string;
  createdAt: string;
  updatedAt: string;
}

/** Admin Experiences page: status of a service. */
export type AdminServiceStatus = 'live' | 'paused' | 'taken_down' | 'archived';

/** One service in the admin Experiences list. */
export interface AdminServiceRow {
  service: BookableService;
  status: AdminServiceStatus;
  vendorName: string;
  vendorCategory: string;
  vendorTown: string;
  vendorRegion: string;
  vendorStatus: string;
  bookingsTotal: number;
  upcomingBookings: number;
  nextOccurrenceAt?: string;
}

export interface AdminServicesPage {
  items: AdminServiceRow[];
  total: number;
  counts: Partial<Record<AdminServiceStatus, number>>;
}

/** GET /admin/services/{id}. */
export interface AdminServiceDetail {
  service: BookableService;
  status: AdminServiceStatus;
  vendor: { id: string; name: string; category: string; town: string; status: string };
  photos: Media[];
  occurrences: ServiceOccurrence[];
  bookingCounts: Partial<Record<BookingStatus, number>>;
  upcomingBookings: number;
  recentBookings: Booking[];
  reports: { id: string; reason: string; details: string; createdAt: string }[];
  takenDownBy: string;
}

/** One dated run of a service: a departure, an event night. */
export interface ServiceOccurrence {
  id: string;
  serviceId: string;
  startAt: string;
  endAt: string;
  capacity?: number;
  status: 'scheduled' | 'cancelled';
  remaining?: number;
  createdAt: string;
}

/** A traveller's booking against a BookableService. Paid bookings start
 * awaiting payment and are confirmed by the gateway; the vendor checks the
 * traveller in with the BOOK-XXXX code. */
export interface Booking {
  id: string;
  code: string;
  vendorId: string;
  serviceId: string;
  type: BookingServiceType;
  placeId: string;
  travellerId: string;
  startAt: string;
  endAt: string;
  partySize: number;
  status: BookingStatus;
  note?: string;
  createdAt: string;
  cancelledAt?: string;
  cancelledBy?: 'traveller' | 'vendor' | 'admin' | 'system';
  checkedInAt?: string;
  holdExpiresAt?: string;
  occurrenceId?: string;
  amountMinor?: number;
  currency?: string;
  paymentStatus?: PaymentStatus;
  refundedMinor?: number;
  commissionMode?: 'none' | 'percent' | 'per_guest_fee';
  commissionRateBps?: number;
  feePerGuestMinor?: number;
  commissionMinor?: number;
  vendorNetMinor?: number;
  freeCancelHours?: number;
  lateCancelRefundPct?: number;
  serviceName?: string;
  travellerName?: string;
  travellerCountry?: string;
  vendorName?: string;
}

/** One line of what Spotto and a vendor owe each other: positive is owed
 * to the vendor, negative by the vendor. */
export interface LedgerEntry {
  id: string;
  vendorId: string;
  bookingId?: string;
  payoutId?: string;
  kind: 'booking_net' | 'per_guest_fee' | 'refund_reversal' | 'adjustment';
  amountMinor: number;
  currency: string;
  payableAt: string;
  memo: string;
  createdBy: string;
  createdAt: string;
  bookingCode?: string;
  serviceName?: string;
  vendorName?: string;
}

export type PayoutStatus = 'draft' | 'approved' | 'paid' | 'failed' | 'cancelled';

export interface Payout {
  id: string;
  vendorId: string;
  vendorName: string;
  amountMinor: number;
  currency: string;
  periodEnd: string;
  status: PayoutStatus;
  approvedBy: string;
  approvedAt?: string;
  paidAt?: string;
  bankReference: string;
  note: string;
  entryCount: number;
  createdAt: string;
  accountHolder?: string;
  bankName?: string;
  branch?: string;
  accountLast4?: string;
}

export interface VendorEarnings {
  payableMinor: number;
  pendingMinor: number;
  owedToSpottoMinor: number;
  minPayoutMinor: number;
  currency: string;
  nextPayoutAt: string;
  payoutAccount: { set: boolean; bankName?: string; accountLast4?: string; accountHolder?: string; verified?: boolean };
  payouts: Payout[];
}

export interface PayoutAccount {
  set?: boolean;
  vendorId?: string;
  accountHolder: string;
  bankName: string;
  branch: string;
  accountLast4: string;
  accountNumber?: string;
  verified?: boolean;
  verifiedAt?: string;
  updatedAt?: string;
}

export type RefundStatus = 'requested' | 'succeeded' | 'failed' | 'manual' | 'manual_done';

export interface Refund {
  id: string;
  bookingId: string;
  paymentId?: string;
  amountMinor: number;
  currency: string;
  reason: string;
  status: RefundStatus;
  gatewayRefundId: string;
  requestedBy: string;
  createdAt: string;
  updatedAt: string;
  bookingCode?: string;
  vendorName?: string;
  travellerName?: string;
  travellerEmail?: string;
  gateway?: string;
  /** What goes back through the gateway, in the currency it charged. */
  gatewayAmountMinor?: number;
  gatewayCurrency?: string;
}

export interface PaymentRecord {
  id: string;
  bookingId: string;
  gateway: string;
  gatewayOrderId: string;
  gatewayPaymentId: string;
  /** What the gateway charges, in the gateway's currency. */
  amountMinor: number;
  currency: string;
  /** The booking's own price (LKR) this payment covers. */
  bookingAmountMinor?: number;
  bookingCurrency?: string;
  /** LKR per unit of `currency`, in millionths; 0 when nothing was converted. */
  fxRateMicros?: number;
  status: 'created' | 'succeeded' | 'failed' | 'cancelled' | 'chargeback';
  createdAt: string;
  updatedAt: string;
}

/** An exchange rate finance sets for a gateway that can't charge LKR. */
export interface FxRate {
  currency: string;
  /** LKR per unit, in millionths (302.5 LKR = 302_500_000). */
  lkrPerUnitMicros: number;
  setBy: string;
  setAt: string;
  stale: boolean;
  /** Checkouts in this currency stop within 48 hours (or already have). */
  staleSoon: boolean;
  staleAt: string;
  /** The worker refreshed it from the public source. */
  autoSet: boolean;
}

/** The latest rate the worker fetched from a public source. */
export interface FxSuggestion {
  currency: string;
  lkrPerUnitMicros: number;
  source: string;
  fetchedAt: string;
}

/** A gateway notification that needs a person (chargeback, mismatch...). */
// A payment gateway notification the API refused (bad signature, unknown
// order, amount mismatch...). Kept 90 days.
export interface WebhookRejection {
  id: number;
  endpoint: 'bookings' | 'billing' | 'purchases' | string;
  gateway: string;
  reason: string;
  detail: string;
  orderRef: string;
  remoteIp: string;
  receivedAt: string;
}

export interface WebhookRejectionCount {
  endpoint: string;
  gateway: string;
  reason: string;
  count: number;
}

export interface WebhookRejectionsResponse {
  days: number;
  rejections: WebhookRejection[];
  counts: WebhookRejectionCount[];
}

// One payment notification as it reached the API (BG7), secrets masked.
export interface WebhookLogEntry {
  id: number;
  endpoint: 'bookings' | 'billing' | 'purchases' | string;
  gateway: string;
  path: string;
  /** valid, invalid, error (couldn't be checked) or none (never checked). */
  signature: string;
  /** applied, duplicate, ignored, failed, rejected or a rejection reason. */
  outcome: string;
  detail: string;
  httpStatus: number;
  orderRef: string;
  subscriptionRef: string;
  eventKey: string;
  contentType: string;
  headers?: Record<string, string>;
  /** Masked payload; only on the single-entry endpoint. */
  payload?: string;
  payloadTruncated: boolean;
  remoteIp: string;
  replayOf?: number;
  replayedBy?: string;
  replayCount: number;
  lastReplayAt?: string;
  lastReplayOutcome?: string;
  resolvedAt?: string;
  receivedAt: string;
  replayable: boolean;
  bookingId?: string;
  bookingCode?: string;
  vendorId?: string;
  orderKind?: string;
}

export interface WebhookLogResponse {
  entries: WebhookLogEntry[];
  counts: { gateway: string; outcome: string; count: number }[];
  retentionDays: number;
}

export interface WebhookLogDetail {
  entry: WebhookLogEntry;
  replays: WebhookLogEntry[];
}

export interface WebhookReplayResult {
  outcome: string;
  signature: string;
  httpStatus: number;
  detail: string;
  replayId: number;
  resolved: boolean;
}

export interface PaymentIssue {
  eventId: string;
  gateway: string;
  status: string;
  outcome: string;
  receivedAt: string;
  paymentId: string;
  bookingId: string;
  bookingCode: string;
  vendorName: string;
  amountMinor: number;
  currency: string;
}

export interface FxRatesResponse {
  rates: FxRate[];
  suggestions: FxSuggestion[];
  /** Whether the worker may refresh a rate that's about to go stale. */
  autoApply: boolean;
  autoApplyMaxDriftBps: number;
  gateways: { name: string; displayName: string; chargeCurrency: string }[];
  marginBps: number;
  maxAgeHours: number;
}

export type CommissionScope = 'default' | 'booking_type' | 'category' | 'vendor';

export interface CommissionRule {
  id: string;
  scope: CommissionScope;
  scopeKey: string;
  mode: 'percent' | 'per_guest_fee';
  rateBps: number;
  feePerGuestMinor: number;
  activeFrom: string;
  note: string;
  createdBy: string;
  createdAt: string;
}

export interface FinanceSummary {
  from: string;
  to: string;
  bookings: number;
  paidBookings: number;
  grossMinor: number;
  refundedMinor: number;
  commissionMinor: number;
  guestFeesMinor: number;
  vendorNetMinor: number;
  openRefunds: number;
  /** Payments pulled back or disputed, all time. */
  chargebacks?: number;
  pendingPayouts: number;
  pendingPayoutMinor: number;
  currency: string;
  byCategory: { category: string; bookings: number; grossMinor: number; commissionMinor: number }[];
}

export interface VendorNotification {
  id: string;
  icon: string;
  tone: string;
  title: string;
  sub: string;
  time: string;
  unread: boolean;
}

/** Totals for one period on /vendor/reports, computed from real activity. */
export interface VendorPeriodTotals {
  impressions: number;
  profileViews: number;
  directions: number;
  calls: number;
  websites: number;
  socials: number;
  offerViews: number;
  claims: number;
  redemptions: number;
  bookings: number;
  checkins: number;
}

/**
 * Response of /vendor/dashboard and /vendor/reports. Every number is
 * aggregated from real traveller activity (place_events, claims, bookings);
 * `delta` is week-over-week %, null when last week had nothing to compare.
 */
export interface DashboardBlob {
  /** What the vendor's package shows: none (free), basic or full. */
  analytics?: AnalyticsLevel;
  /** Reports only: true when the package includes no analytics. */
  locked?: boolean;
  kpis?: { id: string; label: string; value: number; icon: string; delta: number | null; tone: string; hint: string }[];
  week?: { day: string; views: number; redemptions: number }[];
  /** Dashboard only: false until travellers have seen or used the listing. */
  hasActivity?: boolean;
  popular?: { h: number; v: number }[];
  /** `cat` is the category median, null when fewer than 5 vendors share the category. */
  trend?: { wk: string; you: number; cat: number | null }[];
  benchmarkAvailable?: boolean;
  totals?: VendorPeriodTotals;
  previousTotals?: VendorPeriodTotals;
  questClaimsToday?: number;
  questCompletionsToday?: number;
  subRatings?: {
    dimension: string;
    vendorAvg: number;
    categoryMedian?: number | null;
    count: number;
    low: boolean;
  }[];
}

/** Map appearances, profile views and direction taps in one time slot. */
export interface SlotStat {
  impressions: number;
  profileViews: number;
  directions: number;
}

/** One time block (tb_*) or weekday in GET /vendor/insights/search-trends. */
export interface TrendSlot {
  id: string;
  label: string;
  hours?: string;
  you: SlotStat;
  /** The category's totals (you included); null without a comparison. */
  category: SlotStat | null;
  /** Your share of the category's activity in this slot, in %. */
  sharePct: number | null;
}

/**
 * Response of GET /vendor/insights/search-trends ("What people look for"),
 * read from a nightly rollup of the last 30 days. Searches are only shown
 * once searched at least `minSearches` times, and the category comparison
 * only for groups of at least `minBusinesses` businesses.
 */
export interface SearchTrends {
  windowDays: number;
  minSearches: number;
  minBusinesses: number;
  searches: {
    scope: 'area_category' | 'area' | 'country_category' | 'country' | 'none';
    areaName: string;
    terms: { term: string; searches: number }[];
  };
  comparison: 'area' | 'country' | 'none';
  areaName: string;
  categoryLabel: string;
  businesses: number;
  blocks: TrendSlot[];
  days: TrendSlot[];
  busiestBlock: string;
  computedAt: string | null;
}

/** A traveller finishing one day's quest (GET /admin/quests/completions,
 * GET /vendor/quest/completions — the vendor list has no travellerEmail). */
export interface QuestCompletion {
  travellerId: string;
  travellerName: string;
  travellerEmail?: string;
  date: string; // UTC quest day, YYYY-MM-DD
  vendorId?: string;
  sponsorName: string;
  goal: number;
  rewardDescription: string;
  completedAt: string;
  redeemedAt?: string;
}

/** One row of GET /admin/users?q=. */
export interface AdminUserSummary {
  id: string;
  name: string;
  email: string;
  role: Role;
  vendorName?: string;
  publisher: boolean;
  demoPrivilege?: boolean;
  demoLocation?: string;
  demoLat?: number;
  demoLng?: number;
  adminGroupId?: string;
  adminGroupName?: string;
  createdAt: string;
  activeSessions: number;
  lastActiveAt?: string;
}

/** A signed-in device (server session); the refresh token is never sent. */
export interface AdminUserSession {
  id: string;
  userId: string;
  client: 'app' | 'admin' | 'vendor';
  deviceLabel: string;
  createdAt: string;
  lastUsedAt: string;
  expiresAt: string;
}

/** GET /admin/users/{id}. */
export interface AdminUserDetail {
  user: User;
  sessions: AdminUserSession[];
  questCompletions: QuestCompletion[];
  audit: AdminAuditLogEntry[];
  /** Extra powers granted to an admin by a super-admin, e.g. 'vendor_logins'. */
  adminPermissions: string[];
  isSuperAdmin: boolean;
}

export type PermissionRisk = 'low' | 'medium' | 'high' | 'critical';

export interface CommandCenterPermission {
  id: string;
  featureId: string;
  name: string;
  description: string;
  risk: PermissionRisk;
}

export interface CommandCenterFeature {
  id: string;
  name: string;
  description: string;
  category: 'operations' | 'security' | 'monetization' | 'editorial' | 'intelligence';
  icon: string;
  subPermissions: CommandCenterPermission[];
}

export interface AdminGroup {
  id: string;
  name: string;
  description: string;
  icon: string;
  isSystem: boolean;
  permissions: string[];
  memberCount?: number;
  createdAt: string;
  updatedAt: string;
}

export interface AdminAccessUser {
  id: string;
  name: string;
  email: string;
  role: Role;
  isSuperAdmin: boolean;
  adminGroupId?: string;
  adminGroupName?: string;
  adminPermissions: string[];
  activeSessions: number;
  lastActiveAt?: string;
  createdAt: string;
}

/** POST /admin/users/{id}/role — super-admins move an account between
 * traveller and vendor (server/internal/http/admin_superadmin.go). */
export interface AdminChangeRoleRequest {
  role: 'traveller' | 'vendor';
  reason: string;
  /** Becoming a vendor: join an existing business with a team role… */
  vendorId?: string;
  vendorRole?: VendorRole;
  /** …or own a new pending business. */
  newBusiness?: { name: string; category: string; town: string };
  /** Required when they own a business that still has other members. */
  newOwnerId?: string;
}

export interface AdminChangeRoleResponse {
  user: User;
  /** Google/Apple-only sign-up: they need "Forgot password" before they
   * can sign in to the vendor site. */
  noPassword: boolean;
}

/** A vendor's daily quest sponsorship proposal (GET /admin/quests/sponsorships, GET /vendor/sponsorships). */
export interface VendorSponsorship {
  id?: string;
  vendorId: string;
  vendorName?: string;
  vendorCategory?: string;
  vendorTown?: string;
  title?: string;
  rewardDescription: string;
  rewardLimit: number;
  isActive: boolean;
  status: 'pending' | 'approved' | 'rejected' | 'none';
  createdAt?: string;
  updatedAt?: string;
}

/** One scheduled day (GET /admin/quests/schedules, GET /vendor/quest/schedules). */
export interface QuestSchedule {
  date: string;
  vendorId: string;
  sponsorshipId?: string;
  goal: number;
  sponsorName?: string;
  rewardTitle?: string;
  rewardDescription?: string;
  vendorCategory?: string;
  vendorTown?: string;
  completions: number;
  redemptions: number;
}

export interface GrowthBlob {
  flash?: {
    radiusKm: number;
    /** Distinct travellers seen within radiusKm today. */
    inRange: number;
    nomads: number;
    surfers: number;
    /** Of those, how many opted in to offer alerts and would get a flash sale push. */
    reachable?: number;
    /** Minutes since the last flash sale; null if never sent. */
    lastSentMins: number | null;
    cooldownMins?: number;
    discountPct?: number;
    /** True when the business has no map pin, so reach can't be measured. */
    locationMissing?: boolean;
    /** Flash sales the plan allows each month: 0 = none, -1 = unlimited. */
    monthlyLimit?: number;
    /** Flash sales sent since the 1st (Colombo time). */
    sentThisMonth?: number;
  };
  /** Null until loyalty stamp cards have a real data model. */
  stampCard?: null | {
    reward: string;
    stampsNeeded: number;
    buckets: { away: number; count: number; label: string }[];
    totalHolders: number;
    redeemedThisMonth: number;
  };
  btsClips?: { id: string; title: string; secs: number; views: number; grad: string; icon: string }[];
  boost?: {
    event: { name: string; when: string; dj: string };
    tiers: { id: string; label: string; reach: string; days: number; price: number; icon: string; best?: boolean }[];
  };
}

export interface Region {
  id: string;
  name: string;
  x: number;
  y: number;
  lat: number;
  lng: number;
  /** Traveller check-ins, reviews and saves on places in this town. */
  travelers: number;
  /** Live (approved) businesses in this town. */
  vendors: number;
}

/** Admin row per vendor (id = vendor id). Money is LKR. */
export interface Subscription {
  id: string;
  vendorId?: string;
  vendor: string;
  town: string;
  /** Package slug: starter | growth | pro. */
  tier: string;
  /** Monthly LKR this plan brings in; 0 for free and comped plans. */
  mrr: number;
  renewsAt?: string;
  state: 'active' | 'soon' | 'cancelling' | 'overdue' | 'pending' | 'comp' | 'free' | string;
  since: string;
  provider?: 'payhere' | 'manual' | '';
  interval?: BillingInterval | '';
  amount: number;
  currency: string;
}

/** How often a vendor plan is charged. six_month is the seasonal package. */
export type BillingInterval = 'monthly' | 'six_month' | 'yearly';

/** A vendor's paid plan (vendor_subscriptions). Absent = free package. */
export interface VendorSubscription {
  vendorId: string;
  packageSlug: string;
  interval: BillingInterval;
  status: 'pending' | 'active' | 'past_due' | 'cancelled' | 'expired';
  amount: number;
  currency: string;
  provider: 'payhere' | 'manual';
  currentPeriodEnd?: string;
  cancelAtPeriodEnd: boolean;
  lastPaymentFailedAt?: string;
  createdAt: string;
  updatedAt: string;
}

export interface PaymentTransaction {
  id: string;
  amountCents: number;
  currency: string;
  status: 'succeeded' | 'pending' | 'failed' | 'cancelled' | 'chargedback' | string;
  description: string;
  provider: string;
  orderId?: string;
  kind: string;
  createdAt: string;
}

/** GET /vendor/billing */
export interface VendorBilling {
  /** The vendor's tier slug (set by an admin). */
  currentPackage: string;
  /** The vendor's tier: the one package it pays for, with its price and limits. */
  tier?: VendorPackage;
  subscription: VendorSubscription | null;
  transactions: PaymentTransaction[];
  packages: VendorPackage[];
  paymentsEnabled: boolean;
  canCancelOnline: boolean;
  sandbox: boolean;
}

/** POST /vendor/billing/checkout: a form to auto-submit to PayHere. */
export interface CheckoutForm {
  action: string;
  fields: Record<string, string>;
  orderId: string;
}

export interface PackageFeature {
  id: string;
  name: string;
  description: string;
  category: 'discovery' | 'marketing' | 'loyalty' | 'operations' | 'insights' | 'trust' | string;
  icon: string;
}

export interface VendorPackage {
  id: string;
  slug: string;
  name: string;
  tagline: string;
  /** Always LKR: what PayHere charges. */
  currency: string;
  /** Whole rupees a month. */
  monthlyPrice: number;
  yearlyPrice: number;
  /** Seasonal package: one charge for six months. 0 or absent = not offered. */
  sixMonthPrice?: number;
  badge?: string;
  highlighted: boolean;
  activeOffers: number;
  flashSalesPerMonth: number;
  teamSeats: number;
  /** Included promotions each month (a profile boost or a small ad
   * campaign). 0 none, -1 unlimited. */
  includedPromotionsPerMonth?: number;
  /** Upcoming published events allowed, -1 = unlimited. The server fills a missing value with the tier default. */
  activeEvents?: number;
  /** Listing gallery photos allowed, -1 = unlimited. */
  galleryPhotos?: number;
  features: PackageFeature[];
  excludedFeatures?: string[];
  sortOrder: number;
}

/** One-off promotion prices, set in the package builder. */
export interface PromotionSettings {
  /** Whole rupees for a paid profile boost. 0 turns paid boosts off. */
  boostPrice: number;
  /** How long a boost lasts, 1 to 30 days. */
  boostDays: number;
  /** Largest ad campaign (impressions) an included promotion pays for. 0 = boosts only. */
  campaignCreditImpressions: number;
}

export interface PackagesConfig {
  packages: VendorPackage[];
  featurePool: PackageFeature[];
  promotions?: PromotionSettings;
  catalogueVersion?: number;
  updatedAt: string;
}

/** How much analytics the vendor's package shows. */
export type AnalyticsLevel = 'none' | 'basic' | 'full';

/** GET /vendor/promotions */
export interface VendorPromotions {
  /** -1 unlimited */
  includedPerMonth: number;
  usedThisMonth: number;
  /** -1 unlimited */
  remaining: number;
  boostedUntil?: string;
  boostPriceLkr: number;
  boostDays: number;
  campaignCreditImpressions: number;
  paymentsEnabled: boolean;
}

/** Travel content written in the Command Center (/studio/content) and read
 * by travellers (/content). */
export type ContentType = 'audio' | 'blog' | 'guide' | 'itinerary' | 'tip';
export type ContentStatus = 'draft' | 'in_review' | 'published' | 'rejected' | 'archived';

/** A point in an audio guide; it runs until the next chapter starts. */
export interface ContentChapter {
  title: string;
  startSec: number;
  /** Photo of the spot this part describes (a signed /media/raw link), shown
   * to listeners while it plays. */
  imageUrl?: string;
}

/** A Spotto place (placeId) or a named point, optionally at a time of day. */
export interface ItineraryStop {
  placeId?: string;
  name: string;
  lat?: number;
  lng?: number;
  /** "09:30" */
  time?: string;
  note?: string;
}

export interface ItineraryDay {
  title: string;
  stops: ItineraryStop[];
}

/** One line of an audio guide's transcript, timed in seconds. */
export interface TranscriptSegment {
  start: number;
  end: number;
  text: string;
}

export type TranscriptStatus = 'queued' | 'working' | 'done' | 'failed';

/** Written by the worker's Gemini transcript job after an audio upload. Travellers only
 * get a finished one, without status, edited or error. */
export interface ContentTranscript {
  status?: TranscriptStatus;
  /** Detected language code, e.g. "en". */
  language: string;
  durationSec: number;
  segments: TranscriptSegment[];
  /** Someone corrected the lines. */
  edited?: boolean;
  /** Why it failed (status failed). */
  error?: string;
  updatedAt: string;
}

export interface ContentPlace {
  id: string;
  name: string;
  category: string;
  lat: number;
  lng: number;
  cover?: string;
}

export interface ContentItem {
  id: string;
  type: ContentType;
  slug: string;
  title: string;
  summary: string;
  /** Markdown; left out of list responses. */
  body?: string;
  /** Signed /media/raw paths (resolveMediaUrl), or "". */
  coverUrl: string;
  audioUrl: string;
  audioSeconds: number;
  chapters: ContentChapter[];
  placeIds: string[];
  days: ItineraryDay[];
  tags: string[];
  regionId: string | null;
  regionName: string;
  regionLat?: number;
  regionLng?: number;
  language: string;
  authorId: string | null;
  authorName: string;
  status: ContentStatus;
  /** Why an admin sent it back (status rejected). */
  reviewNote: string;
  reviewedBy: string | null;
  submittedAt: string | null;
  publishedAt: string | null;
  createdAt: string;
  updatedAt: string;
  views: number;
  plays: number;
  /** Price to unlock the full post, in minor units (0 = free). */
  priceMinor?: number;
  currency?: string;
  /** Length of the free audio preview of a paid post. */
  previewSeconds?: number;
  /** A paid post this viewer hasn't unlocked: audio and most of the body are withheld. */
  locked?: boolean;
  owned?: boolean;
  previewUrl?: string;
  /** A live post's linked places (GET /content/{key} only). */
  places?: ContentPlace[];
  /** Audio posts: the transcript, if one was made (the Command Center also
   * gets it while it's being made, or when it failed). */
  transcript?: ContentTranscript;
  /** Language + depth variants for audio guides. */
  audioVariants?: AudioVariant[];
}

export type AudioDepth = 'quick' | 'standard' | 'in_depth';

export interface AudioVariant {
  id: string;
  contentId: string;
  language: string;
  depth: AudioDepth;
  audioUrl: string;
  audioSeconds: number;
  readLaterText?: string;
  isAiVoice: boolean;
  status: 'pending_review' | 'approved' | 'rejected';
  reviewedBy?: string | null;
  reviewedAt?: string | null;
  createdAt: string;
}

export interface AdminOffer {
  id: string;
  vendorId: string;
  title: string;
  type: string;
  value: string;
  status: OfferStatus;
  start: string;
  end: string;
  startsAt?: string;
  endsAt?: string;
  terms?: string;
  category?: string;
  reservationRequired?: boolean;
  limit: number;
  claimed: number;
  redeemed: number;
  views: number;
  updatedAt?: string;
  vendorName: string;
  vendorCategory: string;
  vendorRegion: string;
  vendorStatus: string;
}

export interface AdminOffersList {
  items: AdminOffer[];
  counts: Partial<Record<OfferStatus, number>>;
}

/** Deals 5/8: a deal's three numbers in a month, always shown apart and
 * never added together. A claim is not a visit; customerConfirmed is the
 * customer's "I used it"; staffScanned is the visit staff confirmed. All
 * counted by the month the coupon was claimed (Sri Lanka time). */
export interface DealNumbers {
  claimed: number;
  customerConfirmed: number;
  staffScanned: number;
}

export interface DealMonthNumbers extends DealNumbers {
  vendorId: string;
  offerId: string;
  offerTitle: string;
  /** "2026-12" */
  month: string;
}

/** GET /vendor/deal-numbers?months=6 */
export interface VendorDealNumbers {
  /** Oldest first. */
  months: string[];
  /** One entry per month in each deal. */
  deals: { offerId: string; title: string; months: DealMonthNumbers[] }[];
  totals: DealMonthNumbers[];
}

/** GET /admin/deal-numbers?month=2026-12&threshold=30&minClaims=10 */
export interface AdminDealNumbers {
  month: string;
  /** Scan rate (percent) under which a vendor is flagged... */
  threshold: number;
  /** ...once it has at least this many claims in the month. */
  minClaims: number;
  vendors: (DealNumbers & {
    vendorId: string;
    vendorName: string;
    deals: number;
    /** staffScanned / claimed, percent; null with no claims. */
    scanRate: number | null;
    lowScanRate: boolean;
  })[];
  totals: DealNumbers;
}

/** GET /studio/content */
export interface StudioContentList {
  items: ContentItem[];
  /** Posts per status (the caller's own for publishers). */
  counts: Partial<Record<ContentStatus, number>>;
}

/** GET /studio/regions — the towns a post can be about. */
export interface StudioTown {
  id: string;
  name: string;
  lat: number;
  lng: number;
}

/** GET /admin/search?q=... — grouped results across the entities the
 * command bar's search box can match by name (vendors, subscriptions). */
export interface AdminSearchResults {
  vendors: Vendor[];
  subscriptions: Subscription[];
}

/** GET /admin/notifications — derived live from current pending-vendor and
 * bad-review data, same shape as VendorNotification (see server's
 * domain.AdminNotification doc comment). */
export interface AdminNotification {
  id: string;
  icon: string;
  tone: string;
  title: string;
  sub: string;
  time: string;
  unread: boolean;
  /** The admin page that resolves this bucket, when the server sends one. */
  href?: string;
}

/** One tile from GET /admin/ops/attention: something an admin should act
 * on (failed jobs, rejected webhooks, open tickets, ...). The server only
 * returns items whose page the caller has permission to open. */
export interface AdminOpsAttentionItem {
  id: string;
  label: string;
  detail: string;
  count: number;
  tone: 'danger' | 'warn' | 'info';
  href: string;
  /** Newest row behind the count, or the next scheduled push (RFC 3339). */
  at?: string;
}

export interface AdminOpsAttention {
  items: AdminOpsAttentionItem[];
  checkedAt: string;
}

/** A single entry from GET /admin/audit-log — one destructive action a
 * platform admin took, with a denormalized actor identity so entries stay
 * readable even if that admin account is later deleted. */
export interface AdminAuditLogEntry {
  id: number;
  actorId: string;
  actorEmail: string;
  actorName: string;
  action: string;
  targetType: string;
  targetId: string;
  metadata?: unknown;
  createdAt: string;
}

/** GET/PUT /admin/settings/phone-codes — the daily limits on phone
 * verification codes (each a paid SMS/WhatsApp message), kept apart for
 * Sri Lankan and foreign numbers, and how many went out in the last 24
 * hours. Only super-admins may change the limits. */
export interface AdminPhoneCodeSettings {
  limitSriLanka: number;
  limitOther: number;
  sentSriLanka: number;
  sentOther: number;
}

/** WhatsApp/SMS routing on the admin dashboard (GET /admin/settings/messaging). */
export type MessagingRoute = 'sms' | 'whatsapp';

export interface AdminMessagingKind {
  id: string;
  label: string;
  description: string;
  userRequested: boolean;
  templateCategory: 'AUTHENTICATION' | 'UTILITY' | 'MARKETING';
  route: MessagingRoute;
  template: string;
  templateLang: string;
}

/** Matching engine tuning (spec section 8), at /admin/settings/matching. */
export interface MatchWeights {
  occasion: number;
  vibe: number;
  distance: number;
  value: number;
  quality: number;
}

export interface MatchConfig {
  weights: MatchWeights;
  weatherPoints: number;
  weatherEnabled: boolean;
  radiusStepsKm: number[];
  minCandidates: number;
  stillOpenMinutes: number;
  roadFactor: number;
  maxResults: number;
  /** Post-visit vibe correction (spec section 10); optional for older configs. */
  guestVibe?: GuestVibeConfig;
  /** Learning from behaviour (spec sections 7 and 10), off by default. */
  learning?: LearningConfig;
}

/** Learning from behaviour. Steps are affinity added to a place's tags per
 * action (notForMeStep is taken off); sliderRate and weeklyDecay are 0-1. */
export interface LearningConfig {
  enabled: boolean;
  saveStep: number;
  directionsStep: number;
  reservationStep: number;
  redeemStep: number;
  lovedStep: number;
  likedStep: number;
  notForMeStep: number;
  maxLearned: number;
  sliderRate: number;
  maxSliderDrift: number;
  weeklyDecay: number;
  occasionMinPicks: number;
}

/** After minAnswers answers a mode's energy is (1 - guestShare) vendor + guestShare guests; from strongAnswers, strongGuestShare. */
export interface GuestVibeConfig {
  minAnswers: number;
  strongAnswers: number;
  guestShare: number;
  strongGuestShare: number;
}

export interface AdminMatchSettings {
  config: MatchConfig;
  defaults: MatchConfig;
}

/** Extra scoring for visitors on a trip (platform_settings "matching_visitor"). */
export interface VisitorMatchWeights {
  highlight: number;
  bestTime: number;
  noRepeat: number;
  distanceFromBase: number;
  /** Set by the server (matching.VisitorWeights); kept as-is by the form. */
  visitLength?: number;
  season?: number;
  interest?: number;
  avoid?: number;
}

/** One slot of a trip day: e.g. slot_morning at "09:00" for occ_sightseeing, occ_heritage. */
export interface VisitorSlotTemplate {
  id: string;
  time: string;
  occasions: string[];
  /** Trip paces that get this slot (relaxed, balanced, packed). */
  paces?: string[];
}

/** Mirrors matching.VisitorConfig on the server. Fields the form doesn't edit are sent back unchanged. */
export interface VisitorMatchConfig {
  enabled: boolean;
  weights: VisitorMatchWeights;
  slots: VisitorSlotTemplate[];
  distanceHalfLifeKm?: number;
  radiusStepsKm?: number[];
  picksPerSlot?: number;
  lastSlotMinutes?: number;
}

/** GET/PUT /admin/settings/matching-visitor. */
export interface AdminVisitorMatchSettings {
  config: VisitorMatchConfig;
  defaults?: VisitorMatchConfig;
}

/** GET /admin/trips/analytics. available is false until the trip tables exist. */
export interface AdminTripAnalytics {
  available: boolean;
  tripsCreated7d: number;
  tripsCreated30d: number;
  activeTripsToday: number;
  topDestinations: { destinationId: string; stops: number }[];
  /** Picks and skips per day-planner slot, last 30 days. */
  slotFeedback: { slot: string; picks: number; skips: number }[];
}

export interface AdminMessagingSettings {
  whatsappEnabled: boolean;
  kinds: AdminMessagingKind[];
  providers: {
    whatsapp: boolean;
    whatsappDefaultTemplate: boolean;
    whatsappWebhook: boolean;
    textlk: boolean;
    twilio: boolean;
  };
  /** Sends in the last 24 hours: channel -> status -> count. */
  last24h: Record<string, Record<string, number>>;
  /** Channel a verification code goes by when none is picked: sms | whatsapp. */
  codeDefaultChannel: 'sms' | 'whatsapp';
  /** text.lk balance alert level; null uses the server default (health.textlkLowBalanceDefault). 0 = off. */
  textlkLowBalance: number | null;
  health: AdminMessagingHealth;
}

/** Sends and failures through one provider and channel. */
export interface AdminMessageProviderStat {
  provider: string;
  channel: string;
  total: number;
  failed: number;
  lastFailedAt?: string;
  lastError?: string;
}

export interface AdminSMSBalance {
  provider: string;
  state: 'ok' | 'low' | 'error' | 'not_configured';
  balance?: number;
  balanceText?: string;
  threshold: number;
  detail?: string;
  checkedAt: string;
  stateSince: string;
}

export interface AdminMessagingHealth {
  last24h: AdminMessageProviderStat[];
  last7d: AdminMessageProviderStat[];
  textlkBalance?: AdminSMSBalance;
  textlkLowBalanceDefault: number;
  /** Channel codes go by right now when none is picked. */
  codeChannel: 'sms' | 'whatsapp';
}

/** GET /admin/settings/messaging/sends: one WhatsApp/SMS send (never the code). */
export interface AdminMessageSend {
  id: number;
  kind: string;
  channel: string;
  provider: string;
  /** Last four digits only. */
  phone: string;
  status: string;
  error?: string;
  createdAt: string;
  updatedAt: string;
}

export interface AdminKPIs {
  pendingVendors: number;
  /** LKR per month from paying PayHere plans (comps excluded). */
  mrr: number;
  /** Paying vendors. */
  activeSubs: number;
  currency?: string;
  revenue?: {
    mrr: number;
    payingVendors: number;
    compedVendors: number;
    revenue30d: number;
    revenueThisYear: number;
  };
}

/** One vendor's live activity roll-up, for the admin Vendors monitor pane.
 * Derived on read from claims/checkins/reviews/offers — not a
 * stored snapshot, so it never goes stale. */
export interface AdminVendorStats {
  claimed: number;
  redeemed: number;
  redeemed30d: number;
  checkins: number;
  checkins30d: number;
  reviews: number;
  avgRating: number;
  badReviews: number;
  flagged: boolean;
  offers: number;
  offersLive: number;
  offersDraft: number;
  teamTotal: number;
  teamManagers: number;
  teamStaff: number;
  pendingInvites: number;
  /** Absent for vendors with no subscriptions row (typical for Free tier). */
  subTier?: string;
  subMrr?: number;
  subState?: string;
  subRenewsAt?: string;
}

/** One heat-map layer on the admin geo page — GET /admin/geo/heat. `previous*`
 * is the period before the chosen one (absent meaning for `trips`, which
 * looks ahead). */
export interface AdminGeoHeat {
  layer: 'travellers' | 'activity' | 'opportunity' | 'businesses' | 'wanted' | 'trips';
  days: number;
  points: { lat: number; lng: number; w: number }[];
  total: number;
  previousTotal: number;
  regions: AdminGeoTown[];
  /** Activity layers only: actions per type in the period. */
  breakdown?: Record<string, number>;
  /** Wanted layer only: most-saved places that aren't on Spotto. */
  wanted?: AdminWantedPlace[];
}

export interface AdminGeoTown {
  id: string;
  name: string;
  lat: number;
  lng: number;
  value: number;
  previous: number;
  /** Live (approved) businesses near the town, in the chosen category. */
  businesses: number;
  /** A traveller count too small to show (under 3). */
  hidden?: boolean;
}

export interface AdminWantedPlace {
  id: string;
  name: string;
  city: string;
  kind: string;
  lat: number;
  lng: number;
  mapsUrl: string;
  savers: number;
  previous: number;
  lastSaved: string;
}

export interface AdminGeoFilters {
  countries: { value: string; count: number }[];
  styles: { value: string; count: number }[];
  activityTypes: string[];
}

/** Everything within radiusKm of a clicked point — GET /admin/geo/area. */
export interface AdminGeoArea {
  lat: number;
  lng: number;
  radiusKm: number;
  days: number;
  travellers: number;
  travellersHidden?: boolean;
  activity: Record<string, number>;
  liveBusinesses: number;
  newBusinesses: number;
  wantedPlaces: number;
  upcomingStops: number;
}

/** Network-wide vendor roll-up behind the Vendors page's aggregate band —
 * the same activity metrics as AdminVendorStats summed across every vendor,
 * plus a status breakdown. `flagged` counts vendors, not reviews. */
export interface AdminVendorSummary {
  total: number;
  pending: number;
  approved: number;
  edits: number;
  suspended: number;
  rejected: number;
  flagged: number;
  redeemed: number;
  redeemed30d: number;
  checkins: number;
  checkins30d: number;
  reviews: number;
  avgRating: number;
  badReviews: number;
  offers: number;
  offersLive: number;
  offersDraft: number;
  activeSubs: number;
  mrr: number;
}

/** A still-pending team invite an owner generated — GET
 * /admin/vendors/{id}/team (and the vendor-side team endpoint). */
export interface VendorInvite {
  id: string;
  vendorId: string;
  code: string;
  email?: string;
  role: string;
  createdAt: string;
  expiresAt: string;
}

/** Team tab payload for the admin vendor detail: staff roster, pending
 * invites, and any profile-access PIN grants for this vendor. */
/** POST /admin/vendors/{id}/members/{userId}/login result. */
export interface VendorLoginHandoverResult {
  mode: 'password' | 'link' | 'none';
  email: string;
  emailSent: boolean;
  /** Returned when the set-password email couldn't be sent, to pass on by hand. */
  setupLink?: string;
  emailError?: string;
}

export interface AdminVendorTeam {
  members: User[];
  invites: VendorInvite[];
  grants: AdminVendorProfileGrant[];
}

/** Local Guide dashboard's aggregate summary — GET /admin/local-guide/stats.
 * The 7d-suffixed fields are rolling-window counts, not calendar weeks. */
export interface AdminGuideStats {
  totalConversations: number;
  totalMessages: number;
  messagesToday: number;
  messages7d: number;
  requests7d: number;
  okCount7d: number;
  rateLimitedCount7d: number;
  errorCount7d: number;
  avgLatencyMs7d: number;
  semanticQueryCount7d: number;
  placesEmbedded: number;
  placesTotal: number;
}

export interface AdminGuideToolUsage {
  tool: string;
  count: number;
}

/** GET /admin/local-guide/stats' full response. */
export interface AdminGuideStatsResponse {
  stats: AdminGuideStats;
  toolUsage: AdminGuideToolUsage[];
  rateLimitRPM: number;
  /** false when GEMINI_API_KEY isn't set on the server. */
  configured: boolean;
  models: { chat: string; embed: string };
  aiUsage: AdminAIUsageRow[];
  /** 14 Pacific-time days, oldest first, zero-filled. */
  daily: AdminAIDailyPoint[];
  quota: AdminAIQuota;
  quotaUsed: AdminAIQuotaUsage;
  embeddings: AdminEmbeddingStats;
  /** In-memory snapshot of the embedding worker's last sweep (resets on deploy). */
  embedWorker: { lastRunAt?: string; lastError: string; lastEmbedded: number; pausedUntil?: string };
  /** Local Guide web search switch and daily cap; absent on older servers. */
  webSearch?: AdminGuideWebSearch;
}

/** Local Guide web search (Google Search grounding): PUT /admin/local-guide/web-search. */
export interface AdminGuideWebSearch {
  enabled: boolean;
  /** Most web searches the guide may run per Sri Lanka day. */
  dailyCap: number;
  /** Searches so far today (GET only). */
  usedToday?: number;
}

/** One feature+model's Gemini calls over today (Pacific) / 7d / 30d. */
export interface AdminAIUsageRow {
  feature: string;
  kind: 'chat' | 'embed';
  model: string;
  requestsToday: number;
  requests7d: number;
  requests30d: number;
  errors7d: number;
  rateLimited7d: number;
  inputTokensToday: number;
  outputTokensToday: number;
  inputTokens7d: number;
  outputTokens7d: number;
  inputTokens30d: number;
  outputTokens30d: number;
  /** Embedding token counts are a characters/4 estimate — the API reports none. */
  tokensEstimated: boolean;
}

export interface AdminAIDailyPoint {
  day: string;
  requests: number;
  inputTokens: number;
  outputTokens: number;
}

/** Admin-entered daily limits — Gemini has no remaining-quota API. */
export interface AdminAIQuota {
  chatRequestsPerDay: number;
  chatTokensPerDay: number;
  embedRequestsPerDay: number;
}

export interface AdminAIQuotaUsage {
  chatRequestsToday: number;
  chatTokensToday: number;
  embedRequestsToday: number;
}

export interface AdminEmbeddingStats {
  model: string;
  total: number;
  /** Embedded with the current model. */
  embedded: number;
  /** Never embedded, or embedded with a previous model. */
  pending: number;
}

/** POST /admin/local-guide/health — one live call per model. */
export interface AdminAIHealthCheck {
  model: string;
  ok: boolean;
  latencyMs: number;
  error?: string;
}

export interface AdminAIHealthResponse {
  chat: AdminAIHealthCheck;
  embed: AdminAIHealthCheck;
}

/** One row in the Local Guide dashboard's browsable conversation list —
 * GET /admin/local-guide/conversations. */
export interface AdminGuideUserSummary {
  travellerId: string;
  travellerName: string;
  totalMessages: number;
  errorCount: number;
  inputTokens: number;
  outputTokens: number;
  tripsPlanned: number;
  lastActiveAt: string;
}

/** One turn in a Local Guide conversation — GET
 * /admin/local-guide/users/{id}/messages */
export interface AdminGuideMessage {
  conversationId: string;
  role: 'user' | 'model';
  content: string;
  placeIds?: string[];
  /** Card shown with a trip-planner reply (server guide_planner.go). */
  payload?: AdminGuidePayload;
  createdAt: string;
}

export interface AdminGuidePayload {
  type: 'questions' | 'plan' | 'calendar';
  questions?: { questions: { id: string; text: string }[] };
  plan?: { title: string; days: { stops: unknown[] }[] };
  calendar?: { mode: string; stops: unknown[] };
}

/** One failed Gemini call from any feature — GET /admin/local-guide/errors.
 * The traveller only ever sees a generic "unexpected error" message, so this
 * is the real upstream failure reason (auth, quota, retired model, etc.). */
export interface AdminGuideErrorEntry {
  feature: string;
  model: string;
  status: 'error' | 'rate_limited';
  errorMessage: string;
  createdAt: string;
}

/** "12 min ago" style rendering for server timestamps. */
export function timeAgo(iso: string | undefined): string {
  if (!iso) return '';
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return 'just now';
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h} hr ago`;
  const d = Math.floor(h / 24);
  return d === 1 ? 'yesterday' : `${d} days ago`;
}

export interface ContentReport {
  id: string;
  targetType: 'place' | 'review' | 'photo';
  targetId: string;
  placeId: string;
  reporterId: string;
  reporterName?: string;
  reason: 'wrong_info' | 'closed' | 'inappropriate' | 'spam';
  details: string;
  status: 'open' | 'resolved' | 'dismissed';
  resolutionNote?: string;
  createdAt: string;
}

export type SupportAudience = 'traveller' | 'vendor';
export type SupportCategory = 'booking' | 'payment' | 'account' | 'place_info' | 'other';

/** open = waiting on staff, answered = waiting on the user, closed = resolved. */
export interface SupportTicket {
  id: string;
  vendorId?: string | null;
  vendorName?: string;
  userId: string;
  userEmail?: string;
  userName?: string;
  subject: string;
  message: string;
  status: 'open' | 'answered' | 'closed';
  adminReply?: string;
  repliedAt?: string | null;
  createdAt: string;
  updatedAt: string;
  audience?: SupportAudience;
  category?: SupportCategory;
  bookingId?: string | null;
  bookingCode?: string;
  placeId?: string;
  placeName?: string;
  assigneeId?: string | null;
  assigneeName?: string;
  awaitingSince?: string | null;
  /** Open and waiting on staff longer than the SLA. */
  overdue?: boolean;
}

export interface SupportMessage {
  id: string;
  ticketId: string;
  authorId?: string | null;
  authorName?: string;
  authorKind: 'user' | 'staff';
  body: string;
  /** Staff-only note, never shown to the user. */
  internal: boolean;
  attachmentUrl?: string;
  createdAt: string;
}

export interface SupportCannedReply {
  id: string;
  title: string;
  body: string;
  createdAt: string;
  updatedAt: string;
}

export interface SupportBookingSummary {
  id: string;
  code: string;
  status: string;
  paymentStatus: string;
  amountMinor: number;
  refundedMinor: number;
  currency: string;
  startAt: string;
  vendorId: string;
  vendorName: string;
  placeId: string;
  cancelledAt?: string | null;
}

export interface SupportAssignee {
  id: string;
  name: string;
  email: string;
}

export interface SupportInboxMeta {
  slaHours: number;
  categories: SupportCategory[];
  assignees: SupportAssignee[];
}

export interface SupportTicketDetail {
  ticket: SupportTicket;
  messages: SupportMessage[];
  booking?: SupportBookingSummary;
}

export interface AdminGrowthPoint {
  bucket: string;
  newUsers: number;
  activeUsers: number;
  approvedVendors: number;
  claims: number;
  redemptions: number;
  bookings: number;
  revenueMinor: number;
}

// ---- Ads ----

export type AdObjective = 'vendor' | 'offer' | 'brand';
export type AdStatus = 'draft' | 'pending_review' | 'pending_payment' | 'scheduled' | 'live' | 'paused' | 'ended' | 'rejected';
export type AdPlacement = 'spots_feed' | 'search' | 'discover';
export type AdCTA = 'View' | 'Get offer' | 'Directions' | 'Book';

export interface AdCreative {
  id: string;
  campaignId: string;
  kind: 'image' | 'video';
  mediaUrl: string;
  posterUrl?: string;
  headline: string;
  body: string;
  cta: AdCTA;
  durationS?: number;
  sort: number;
}

export interface AdVenue {
  vendorId: string;
  name: string;
  town?: string;
  offerNote?: string;
  optedOutAt?: string;
  placeId?: string;
  deal?: string;
}

export interface AdCampaign {
  id: string;
  advertiserVendorId: string;
  advertiserName?: string;
  name: string;
  objective: AdObjective;
  offerId?: string;
  status: AdStatus;
  rejectReason?: string;
  startsAt: string;
  endsAt: string;
  placements: AdPlacement[];
  keywords: string[];
  categoryIds: string[];
  regionIds: string[];
  totalImpressions: number;
  dailyImpressionCap: number;
  impressionsServed: number;
  clicks: number;
  adultsOnly: boolean;
  priceMinor: number;
  currency: string;
  paidAt?: string;
  paymentRef?: string;
  createdBy: 'vendor' | 'admin';
  createdAt: string;
  updatedAt: string;
  creatives: AdCreative[];
  venues: AdVenue[];
}

export interface AdDay {
  day: string;
  impressions: number;
  clicks: number;
  videoViews: number;
  hides: number;
}

export interface AdCampaignDetail {
  campaign: AdCampaign;
  days: AdDay[];
  venueClicks: { vendorId: string; name: string; clicks: number }[];
  quoteMinor: number;
}

export interface AdPricing {
  currency: string;
  cpmMinor: Record<AdPlacement, number>;
  videoSurchargeBps: number;
  minSpendMinor: number;
  minImpressions: number;
}

export interface AdVenueCandidate {
  vendorId: string;
  name: string;
  town: string;
  category: string;
}

export interface PurchaseCheckout {
  purchaseId: string;
  gateway: string;
  amountMinor: number;
  currency: string;
  url: string;
  returnUrlPrefix: string;
}

export const AD_PLACEMENT_LABELS: Record<AdPlacement, string> = {
  spots_feed: 'Spots feed',
  search: 'Search results',
  discover: 'Home "For you now"',
};

export const AD_STATUS_LABELS: Record<AdStatus, string> = {
  draft: 'Draft',
  pending_review: 'In review',
  pending_payment: 'Awaiting payment',
  scheduled: 'Scheduled',
  live: 'Live',
  paused: 'Paused',
  ended: 'Ended',
  rejected: 'Needs changes',
};

/** Same formula as domain.AdPricing.Quote on the server. */
export function quoteAdPrice(p: AdPricing, impressions: number, placements: AdPlacement[], hasVideo: boolean): number {
  let cpm = 0;
  for (const pl of placements) cpm = Math.max(cpm, p.cpmMinor[pl] ?? 0);
  let price = Math.ceil((impressions * cpm) / 1000);
  if (hasVideo) price += Math.floor((price * p.videoSurchargeBps) / 10000);
  return Math.max(price, p.minSpendMinor);
}

// ---- Investor metrics (GET /admin/metrics/*, permission metrics.view) ----

/** A headline number. format: count | decimal | percent | lkr (minor units). */
export interface MetricTile {
  id: string;
  label: string;
  value: number;
  previous: number | null;
  format: 'count' | 'decimal' | 'percent' | 'lkr';
  definition: string;
}

export interface MetricsPeriod {
  from: string;
  to: string;
  previousFrom: string;
  previousTo: string;
  days: number;
  filters: { platform: string; segment: string; area: string };
}

export interface MetricsDay {
  day: string;
  dau: number;
  wau: number;
  mau: number;
  newUsers: number;
}

export interface MetricsOverview {
  period: MetricsPeriod;
  rollup: { ready: boolean; updatedAt?: string; historyFrom?: string };
  areas: { area: string; users: number }[];
  tiles: MetricTile[];
  daily: MetricsDay[];
  note: string;
  activity: string;
}

export interface MetricsCohorts {
  period: MetricsPeriod;
  weeks: number;
  cohorts: { week: string; size: number; retained: number[] }[];
  average: number[];
  definition: string;
  note: string;
}

export interface MetricsFunnel {
  period: MetricsPeriod;
  steps: { id: string; label: string; count: number; definition: string }[];
  definition: string;
  note: string;
}

export interface MetricsMarketplace {
  period: MetricsPeriod;
  currency: string;
  tiles: MetricTile[];
  note: string;
}

/** GET /admin/vendor-tiers: a tier an admin can put a vendor into. */
export interface AdminVendorTier {
  slug: string;
  name: string;
  currency: string;
  monthlyPrice: number;
  yearlyPrice: number;
  sixMonthPrice: number;
  /** Vendors on this tier now. */
  vendors: number;
}

export interface AdminVendorTiers {
  tiers: AdminVendorTier[];
  /** The tier new vendors start on. */
  defaultTier: string;
}

/** GET /admin/vendors/{id}/tier-history: one tier change, newest first. */
export interface VendorTierChange {
  id: number;
  vendorId: string;
  fromTier: string;
  toTier: string;
  source: 'approval' | 'admin' | 'bulk' | 'backfill';
  reason?: string;
  changedBy?: string;
  changedByEmail?: string;
  changedByName?: string;
  createdAt: string;
}

/** POST /admin/vendors/tier: the result of a bulk move. */
export interface BulkTierMoveResult {
  tier: string;
  moved: number;
  unchanged: number;
  missing: string[];
}

/**
 * "People passing by" (GET /vendor/insights/passers-by): different
 * travellers with "Learn my taste" on who came near the business, and how
 * many stopped in. Any number under `minPeople` is null, so nothing here
 * points to one traveller.
 */
export interface PassersByTopType {
  label: string;
  sharePct: number;
}

export interface PassersByOffer {
  text: string;
  typeLabel: string;
}

export interface VendorPassersBy {
  enabled: boolean;
  from: string;
  to: string;
  windowDays: number;
  minPeople: number;
  passedBy: number | null;
  stoppedIn: number | null;
  topType: PassersByTopType | null;
  offer: PassersByOffer | null;
  /** The plan includes the counts but not the offer ideas. */
  offerLocked: boolean;
}

/** One offer idea: tag and segment/category ids, '' meaning any. */
export interface PassersByIdea {
  tag: string;
  for: string;
  text: string;
}

export type PassersByLevel = 'none' | 'basic' | 'full';

export interface PassersBySettings {
  enabled: boolean;
  countLevel: PassersByLevel;
  offerLevel: PassersByLevel;
  minPeople: number;
  windowDays: number;
  visitMinMinutes: number;
  ideas: PassersByIdea[];
}

export interface AdminPassersBySettingsResponse {
  settings: PassersBySettings;
  defaults: PassersBySettings;
  floorPeople: number;
  levels: PassersByLevel[];
}

export interface AdminPassersByRow {
  vendorId: string;
  vendorName: string;
  category: string;
  passedBy: number | null;
  stoppedIn: number | null;
  topType: PassersByTopType | null;
  offer: PassersByOffer | null;
}

export interface AdminPassersByResponse {
  enabled: boolean;
  from: string;
  to: string;
  windowDays: number;
  minPeople: number;
  vendors: AdminPassersByRow[];
}
