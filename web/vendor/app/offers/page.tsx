'use client';

// Promotions Hub — vendor customer acquisition tools:
// 1. Store Deals (Always-on vouchers, discounts, bundles on profile & map)
// 2. Flash Beacon (Live push blast to travellers nearby for slow dead hours;
//    radius and cooldown come from the API)
// 3. Loyalty card (stamps collected with the same scanner as coupons;
//    components/loyalty-card.tsx)

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  BadgeDollarSign,
  Calendar,
  Check,
  Coffee,
  EyeOff,
  Flame,
  Gift,
  Infinity as InfinityIcon,
  Package,
  Pencil,
  Percent,
  PowerOff,
  Radio,
  Rocket,
  RotateCcw,
  Sparkles,
  Tag,
  Trash2,
  X,
  Zap,
  LucideIcon,
} from 'lucide-react';
import { useSearchParams } from 'next/navigation';
import { Suspense, useEffect, useRef, useState } from 'react';

import type { BookableService, GrowthBlob, Offer, OfferStatus } from '@spotto/shared';
import {
  EmptyState, FieldError, fieldErrorId, requiredRule, useAutoSave, useConfirm, useRequiredFields, type FieldRules, BRAND_NAME,
} from '@spotto/shared';
import { DealsFreePeriodNotice } from '../../components/deals-free-period';
import { LoadError } from '../../components/load-error';
import { LoyaltyCardPanel } from '../../components/loyalty-card';
import Shell, { useBusiness, useMe } from '../../components/shell';
import OfferDetailDrawer from '../../components/offer-detail-drawer';
import { api } from '../../lib/api';
import { StatusPill, TYPE_ICON, couponsLeftLabel } from '../../lib/offer-ui';

const DISCOUNT_TYPES: { id: string; apiType: string; label: string; icon: LucideIcon }[] = [
  { id: 'pct', apiType: 'Percentage', label: 'Percentage off', icon: Percent },
  { id: 'amount', apiType: 'Amount', label: 'Amount off', icon: BadgeDollarSign },
  { id: 'freebie', apiType: 'Freebie', label: 'Freebie', icon: Gift },
  { id: 'bundle', apiType: 'Bundle', label: 'Bundle', icon: Package },
  { id: 'event', apiType: 'Event', label: 'Event / Party', icon: Calendar },
];

const DURATIONS = [
  { id: 'next2h', label: 'Next 2 hours' },
  { id: 'today', label: 'Today' },
  { id: 'weekend', label: 'This weekend' },
  { id: 'custom', label: 'Custom' },
] as const;
type DurationId = (typeof DURATIONS)[number]['id'];

type FilterId = 'all' | 'live' | 'scheduled' | 'draft' | 'ended';
const FILTERS: { id: FilterId; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'live', label: 'Live' },
  { id: 'scheduled', label: 'Scheduled' },
  { id: 'draft', label: 'Draft' },
  { id: 'ended', label: 'Ended' },
];

const FLASH_DISCOUNTS = [20, 30, 50];

// "3 hours" / "1 hour" / "90 minutes" for the flash-sale cooldown the API sends.
function cooldownLabel(mins: number) {
  if (mins > 0 && mins % 60 === 0) return mins === 60 ? '1 hour' : `${mins / 60} hours`;
  return mins === 1 ? '1 minute' : `${mins} minutes`;
}

function nowHHMM(offsetMin = 0) {
  const d = new Date(Date.now() + offsetMin * 60_000);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function to12h(hhmm: string) {
  const [h, m] = hhmm.split(':').map(Number);
  const ap = h >= 12 ? 'PM' : 'AM';
  const h12 = h % 12 === 0 ? 12 : h % 12;
  return `${h12}:${String(m).padStart(2, '0')} ${ap}`;
}

// toLocalInput turns an ISO instant into a datetime-local value in the
// browser's time (slicing the UTC string would shift it on every save).
function toLocalInput(iso: string) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

// presetEnd is when a "Today" / "This weekend" deal stops: today's (or
// this Sunday's) end time, the next day's when the hours run past midnight.
// Local browser time, like the Scheduled start/end inputs.
function presetEnd(duration: 'today' | 'weekend', startHHMM: string, endHHMM: string): Date {
  const d = new Date();
  if (duration === 'weekend') d.setDate(d.getDate() + ((7 - d.getDay()) % 7));
  const [eh, em] = endHHMM.split(':').map(Number);
  d.setHours(eh || 0, em || 0, 0, 0);
  if (endHHMM <= startHHMM) d.setDate(d.getDate() + 1);
  return d;
}

function valueFor(typeId: string, percent: string, amount: string, freeText: string, bundleText: string) {
  switch (typeId) {
    case 'pct':
      return `${percent || 0}% off`;
    case 'amount':
      return `Rs ${amount || 0} off`;
    case 'bundle':
      return bundleText || 'Bundle deal';
    default:
      return freeText || 'Free item';
  }
}

function parseValue(typeId: string, value: string) {
  const num = value.match(/\d+/)?.[0] ?? '';
  if (typeId === 'pct' || typeId === 'amount') return num;
  return value;
}

export default function OffersPage() {
  return (
    <Suspense fallback={null}>
      <OffersPageInner />
    </Suspense>
  );
}

function OffersPageInner() {
  const qc = useQueryClient();
  const searchParams = useSearchParams();
  const q = (searchParams.get('q') ?? '').trim().toLowerCase();
  const initialTab = searchParams.get('tab');
  const [activeTab, setActiveTab] = useState<'deals' | 'flash' | 'loyalty'>(
    initialTab === 'flash' || initialTab === 'loyalty' ? initialTab : 'deals'
  );

  const { data: me } = useMe();
  const isStaff = me?.vendorRole === 'staff';
  const { data: business } = useBusiness();

  // Offers Query
  const {
    data: offers = [], isLoading: offersLoading, isError: offersError, refetch: refetchOffers, isFetching: offersFetching,
  } = useQuery<Offer[]>({
    queryKey: ['offers'],
    queryFn: () => api.get<Offer[]>('/vendor/offers'),
  });
  const [confirm, confirmDialog] = useConfirm();

  // Growth & Flash Tools Query
  const { data: growth } = useQuery<GrowthBlob>({
    queryKey: ['growth'],
    queryFn: () => api.get<GrowthBlob>('/vendor/growth'),
    enabled: !isStaff,
  });

  // Bookable services, for linking a reserve-to-unlock deal to the
  // reservation that unlocks it.
  const { data: services = [] } = useQuery<BookableService[]>({
    queryKey: ['services'],
    queryFn: () => api.get<BookableService[]>('/vendor/services'),
    enabled: !isStaff,
  });
  const activeServices = services.filter((s) => s.active !== false);

  const [detailOfferId, setDetailOfferId] = useState<string | null>(null);
  const detailOffer = offers.find((o) => o.id === detailOfferId) ?? null;

  const [filter, setFilter] = useState<FilterId>('all');
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editingStatus, setEditingStatus] = useState<'live' | 'draft' | null>(null);
  const [dirty, setDirty] = useState(false);
  const skipNextDirtyRef = useRef(false);

  // Form State
  const [typeId, setTypeId] = useState('pct');
  const [title, setTitle] = useState('');
  const [percent, setPercent] = useState('20');
  const [amount, setAmount] = useState('500');
  const [freeText, setFreeText] = useState('');
  const [bundleText, setBundleText] = useState('');
  const [duration, setDuration] = useState<DurationId>('next2h');
  const [startTime, setStartTime] = useState(nowHHMM());
  const [endTime, setEndTime] = useState(nowHHMM(120));
  const [startsAtLocal, setStartsAtLocal] = useState('');
  const [endsAtLocal, setEndsAtLocal] = useState('');
  const [offerCategory, setOfferCategory] = useState('general');
  const [terms, setTerms] = useState('');
  const [reservationRequired, setReservationRequired] = useState(false);
  const [serviceId, setServiceId] = useState('');
  const [limit, setLimit] = useState(50);
  const [unlimited, setUnlimited] = useState(false);
  // What the limit counts: all coupons, or each day's.
  const [limitPer, setLimitPer] = useState<'total' | 'day'>('total');
  // Start/End time are real daily hours (claimable and usable only then)
  // unless the vendor turns them off for an all-day deal.
  const [dailyOnly, setDailyOnly] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const { errors: fieldErrors, check, clear, fieldProps } = useRequiredFields();

  // The title, plus the value for whichever discount type is picked (only
  // that one input is on screen, so they share one key).
  const offerRules = (): FieldRules => {
    let discountValue: string | null = null;
    if (typeId === 'pct') {
      const n = Number(percent);
      discountValue = percent.trim() && n > 0 && n <= 100 ? null : 'Enter a percentage between 1 and 100';
    } else if (typeId === 'amount') {
      discountValue = amount.trim() && Number(amount) > 0 ? null : 'Enter the amount off';
    } else if (typeId === 'freebie') {
      discountValue = requiredRule(freeText, 'Describe the free item');
    } else if (typeId === 'bundle') {
      discountValue = requiredRule(bundleText, 'Describe the bundle deal');
    }
    return { discountValue, title: requiredRule(title, 'Enter an offer title') };
  };
  // Clear each glow as soon as its field is valid again.
  useEffect(() => {
    const rules = offerRules();
    for (const key of Object.keys(fieldErrors)) if (!rules[key]) clear(key);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typeId, title, percent, amount, freeText, bundleText]);

  // Flash Sale State
  const [flashDiscount, setFlashDiscount] = useState(20);

  const sendFlashSale = useMutation({
    mutationFn: () => api.post<{ sent: boolean; recipients: number }>('/vendor/growth/flash-sale', { discountPct: flashDiscount }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['growth'] }),
  });
  const flashCooldownMins = growth?.flash?.cooldownMins ?? 180;
  // Radius and cooldown come from the API (server config); until it loads,
  // the copy leaves the numbers out rather than guessing them.
  const flashRadiusKm = growth?.flash?.radiusKm;
  const apiCooldownMins = growth?.flash?.cooldownMins;
  const flashCooldownText = apiCooldownMins != null ? cooldownLabel(apiCooldownMins) : null;
  const flashLastSent = growth?.flash?.lastSentMins ?? null;
  const flashCoolingDown = flashLastSent != null && flashLastSent < flashCooldownMins;
  const flashMonthlyLimit = growth?.flash?.monthlyLimit;
  const flashSentThisMonth = growth?.flash?.sentThisMonth ?? 0;
  const flashOutOfAllowance = flashMonthlyLimit != null && flashMonthlyLimit >= 0 && flashSentThisMonth >= flashMonthlyLimit;
  const flashDisabled = sendFlashSale.isPending || flashCoolingDown || flashOutOfAllowance || !!growth?.flash?.locationMissing;

  const resetForm = () => {
    skipNextDirtyRef.current = true;
    setEditingId(null);
    setEditingStatus(null);
    setDirty(false);
    setTypeId('pct');
    setTitle('');
    setPercent('20');
    setAmount('500');
    setFreeText('');
    setBundleText('');
    setDuration('next2h');
    setStartTime(nowHHMM());
    setEndTime(nowHHMM(120));
    setStartsAtLocal('');
    setEndsAtLocal('');
    setOfferCategory('general');
    setTerms('');
    setReservationRequired(false);
    setServiceId('');
    setLimit(50);
    setUnlimited(false);
    setLimitPer('total');
    setDailyOnly(true);
    setError(null);
    check({});
  };

  const applyDuration = (id: DurationId) => {
    setDuration(id);
    if (id === 'next2h') {
      setStartTime(nowHHMM());
      setEndTime(nowHHMM(120));
    } else if (id === 'today' || id === 'weekend') {
      setStartTime('07:00');
      setEndTime('21:00');
    }
  };

  const startEdit = (o: Offer) => {
    skipNextDirtyRef.current = true;
    const found = DISCOUNT_TYPES.find((t) => t.apiType === o.type);
    const tId = found?.id ?? 'pct';
    setEditingId(o.id);
    setEditingStatus(o.status === 'live' || o.status === 'draft' ? o.status : null);
    setDirty(false);
    setTypeId(tId);
    setTitle(o.title);
    setPercent(tId === 'pct' ? parseValue(tId, o.value) : '20');
    setAmount(tId === 'amount' ? parseValue(tId, o.value) : '500');
    setFreeText(tId === 'freebie' ? o.value : '');
    setBundleText(tId === 'bundle' ? o.value : '');
    setDuration('custom');
    setStartTime(o.dailyStart || (o.start.match(/\d{1,2}:\d{2}/)?.[0] ?? '09:00'));
    setEndTime(o.dailyEnd || (o.end.match(/\d{1,2}:\d{2}/)?.[0] ?? '17:00'));
    setDailyOnly(!!(o.dailyStart && o.dailyEnd));
    setStartsAtLocal(o.startsAt ? toLocalInput(o.startsAt) : '');
    setEndsAtLocal(o.endsAt ? toLocalInput(o.endsAt) : '');
    setOfferCategory(o.category || 'general');
    setTerms(o.terms || '');
    setReservationRequired(!!o.reservationRequired);
    setServiceId(o.serviceId || '');
    setLimit(o.limit || 50);
    setUnlimited(o.limit === 0);
    setLimitPer(o.limitPer === 'day' ? 'day' : 'total');
    setError(null);
    check({});
    setActiveTab('deals');
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const dayLabel = duration === 'weekend' ? 'This weekend' : duration === 'custom' ? 'Custom' : 'Today';
  const computedValue = valueFor(typeId, percent, amount, freeText, bundleText);
  const computedLimit = unlimited ? 0 : limit;

  // "Next 2 hours" is one stretch from now; the other presets and Custom
  // run between Start and End time each day (Sri Lankan time on the
  // server), and Today / This weekend also stop at their last day's end.
  const hasDailyHours = duration !== 'next2h' && dailyOnly && startTime !== endTime;
  const schedule = (): { startsAt?: string; endsAt?: string } => {
    const out: { startsAt?: string; endsAt?: string } = {};
    if (startsAtLocal) out.startsAt = new Date(startsAtLocal).toISOString();
    if (endsAtLocal) out.endsAt = new Date(endsAtLocal).toISOString();
    else if (duration === 'next2h') out.endsAt = new Date(Date.now() + 120 * 60_000).toISOString();
    else if (duration === 'today' || duration === 'weekend') out.endsAt = presetEnd(duration, startTime, endTime).toISOString();
    return out;
  };

  const save = useMutation({
    mutationFn: ({ status }: { status: 'live' | 'draft'; resetAfter: boolean }) => {
      const body = {
        title,
        type: DISCOUNT_TYPES.find((t) => t.id === typeId)?.apiType ?? 'Percentage',
        value: computedValue,
        status,
        start: startsAtLocal ? new Date(startsAtLocal).toLocaleString() : `${dayLabel} ${to12h(startTime)}`,
        end: endsAtLocal ? new Date(endsAtLocal).toLocaleString() : `${dayLabel} ${to12h(endTime)}`,
        ...schedule(),
        dailyStart: hasDailyHours ? startTime : '',
        dailyEnd: hasDailyHours ? endTime : '',
        ...(terms.trim() ? { terms: terms.trim() } : {}),
        category: offerCategory,
        reservationRequired,
        ...(reservationRequired && serviceId ? { serviceId } : {}),
        limit: computedLimit,
        limitPer: computedLimit > 0 ? limitPer : 'total',
      };
      return editingId ? api.put(`/vendor/offers/${editingId}`, body) : api.post('/vendor/offers', body);
    },
    onSuccess: (_data, vars) => {
      qc.invalidateQueries({ queryKey: ['offers'] });
      if (vars.resetAfter) resetForm();
      else setDirty(false);
    },
    onError: (e) => setError(e instanceof Error ? e.message : 'Failed to save'),
  });

  const canAutoSaveOffer = editingId != null && editingStatus != null;
  useEffect(() => {
    if (skipNextDirtyRef.current) {
      skipNextDirtyRef.current = false;
      return;
    }
    setDirty(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typeId, title, percent, amount, freeText, bundleText, duration, startTime, endTime, limit, unlimited, limitPer, dailyOnly]);

  useAutoSave({
    deps: [typeId, title, percent, amount, freeText, bundleText, duration, startTime, endTime, limit, unlimited, limitPer, dailyOnly],
    dirty: dirty && canAutoSaveOffer,
    onSave: () => {
      // An emptied title or value glows instead of being auto-saved.
      if (editingStatus && check(offerRules())) save.mutate({ status: editingStatus, resetAfter: false });
    },
  });

  const setStatus = useMutation({
    mutationFn: ({ id, status }: { id: string; status: OfferStatus }) =>
      api.patch(`/vendor/offers/${id}/status`, { status }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['offers'] }),
    // e.g. putting a deal back out after the free period (402).
    onError: (e) => window.alert(e instanceof Error ? e.message : 'Could not change the offer.'),
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/vendor/offers/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['offers'] }),
  });
  const askDelete = async (o: Offer) => {
    const ok = await confirm({
      title: `Delete “${o.title}”?`,
      body: 'Travellers stop seeing it and its stats are removed. This can’t be undone.',
      confirmLabel: 'Delete offer',
      tone: 'danger',
    });
    if (ok) remove.mutate(o.id);
  };

  const counts = {
    all: offers.length,
    live: offers.filter((o) => o.status === 'live' || o.status === 'ending').length,
    scheduled: offers.filter((o) => o.status === 'scheduled').length,
    draft: offers.filter((o) => o.status === 'draft').length,
    ended: offers.filter((o) => o.status === 'ended').length,
  };
  const visible = offers
    .filter((o) => filter === 'all' || o.status === filter || (filter === 'live' && o.status === 'ending'))
    .filter((o) => !q || o.title.toLowerCase().includes(q) || o.value.toLowerCase().includes(q));

  const handleTabChange = (tab: 'deals' | 'flash' | 'loyalty') => {
    setActiveTab(tab);
    const url = new URL(window.location.href);
    if (tab === 'deals') url.searchParams.delete('tab');
    else url.searchParams.set('tab', tab);
    window.history.replaceState({}, '', url.toString());
  };

  return (
    <Shell>
      {confirmDialog}
      {/* Top Header & Tabs */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 mb-7">
        <div>
          <div className="flex items-center gap-2.5">
            <h1 className="text-2xl font-black font-display tracking-tight text-ink">Promotions Hub</h1>
            <span className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full text-[11px] font-extrabold bg-accent/10 text-accent border border-accent/20">
              <Sparkles size={11} /> Foot Traffic
            </span>
          </div>
          <p className="text-muted font-medium text-[13.5px] mt-1 max-w-2xl">
            Acquire new guests with always-on deals, and broadcast urgent flash beacons during dead hours.
          </p>
        </div>

        {/* Operational Tabs */}
        <div className="flex items-center p-1 rounded-2xl bg-sand/80 border border-line shrink-0 self-start md:self-auto max-w-full overflow-x-auto">
          <button
            type="button"
            onClick={() => handleTabChange('deals')}
            className={`flex items-center gap-1.5 px-3 sm:px-3.5 py-2 rounded-xl text-[13px] font-extrabold whitespace-nowrap shrink-0 transition-all ${
              activeTab === 'deals' ? 'bg-white text-ink shadow-xs' : 'text-muted hover:text-ink'
            }`}
          >
            <Tag size={14} className={activeTab === 'deals' ? 'text-accent' : ''} />
            <span><span className="hidden sm:inline">Store </span>Deals</span>
            <span className="text-[11px] font-bold px-1.5 py-0.2 rounded-full bg-sand text-muted">
              {offers.length}
            </span>
          </button>
          <button
            type="button"
            onClick={() => handleTabChange('flash')}
            className={`flex items-center gap-1.5 px-3 sm:px-3.5 py-2 rounded-xl text-[13px] font-extrabold whitespace-nowrap shrink-0 transition-all ${
              activeTab === 'flash' ? 'bg-accent text-white shadow-xs' : 'text-muted hover:text-ink'
            }`}
          >
            <Zap size={14} />
            <span>Flash<span className="hidden sm:inline"> Beacon</span></span>
          </button>
          <button
            type="button"
            onClick={() => handleTabChange('loyalty')}
            className={`flex items-center gap-1.5 px-3 sm:px-3.5 py-2 rounded-xl text-[13px] font-extrabold whitespace-nowrap shrink-0 transition-all ${
              activeTab === 'loyalty' ? 'bg-white text-ink shadow-xs' : 'text-muted hover:text-ink'
            }`}
          >
            <Gift size={14} className={activeTab === 'loyalty' ? 'text-accent' : ''} />
            <span>Loyalty<span className="hidden sm:inline"> card</span></span>
          </button>
        </div>
      </div>

      {/* ───────────────────────────────────────────────────────────── */}
      {/* TAB 1: STORE DEALS (Regular always-on offers & vouchers)       */}
      {/* ───────────────────────────────────────────────────────────── */}
      {activeTab === 'deals' && (
        <div>
          {!isStaff && (
            <div className="mb-5 empty:hidden">
              <DealsFreePeriodNotice enabled={!isStaff} />
            </div>
          )}
          {!isStaff && (
            <div className="grid lg:grid-cols-[1fr_320px] gap-5 items-start mb-8">
              <div className="card p-4 sm:p-6">
                {/* Cross-linking hint banner to Flash Beacon */}
                <div className="flex items-center justify-between p-3 mb-5 rounded-xl bg-amber-500/10 border border-amber-500/20">
                  <div className="flex items-center gap-2">
                    <Zap size={15} className="text-amber-600 shrink-0" />
                    <span className="text-[12.5px] font-semibold text-amber-900">
                      Empty seats right now? Broadcast an instant deal to travellers {flashRadiusKm != null ? `within ${flashRadiusKm} km` : 'nearby'}.
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => handleTabChange('flash')}
                    className="btn btn-secondary text-[11.5px] font-extrabold px-2.5 py-1 shrink-0 ml-2"
                  >
                    Flash Beacon →
                  </button>
                </div>

                {editingId && (
                  <div className="flex items-center justify-between p-3 mb-4 rounded-xl bg-accent-tint/60 border border-accent/20">
                    <div className="flex items-center gap-2">
                      <Pencil size={15} className="text-accent" />
                      <span className="text-[13px] font-extrabold text-accent">Editing offer: {title || 'Untitled'}</span>
                    </div>
                    <button
                      type="button"
                      onClick={resetForm}
                      className="text-[12px] font-bold px-2.5 py-1 rounded-md text-muted hover:text-ink hover:bg-sand transition-colors flex items-center gap-1"
                    >
                      <X size={13} /> Cancel edit
                    </button>
                  </div>
                )}

                <label className="block text-[13px] font-extrabold mb-2">Quick templates</label>
                <div className="flex flex-wrap gap-2 mb-5">
                  {[
                    {
                      label: 'Happy hour',
                      typeId: 'pct',
                      percent: '25',
                      title: 'Happy Hour 25% Off Drinks',
                      offerCategory: 'happy_hour',
                      terms: 'Valid 4 PM – 7 PM on selected drinks. Dine-in only.',
                      reservationRequired: false,
                    },
                    {
                      label: 'Off-peak',
                      typeId: 'pct',
                      percent: '20',
                      title: 'Midday Off-Peak 20% Off',
                      offerCategory: 'off_peak',
                      terms: 'Valid Tue–Thu between 12 PM and 4 PM.',
                      reservationRequired: false,
                    },
                    {
                      label: 'Empty slot',
                      typeId: 'pct',
                      percent: '30',
                      title: 'Last-Minute Empty Slot 30% Off',
                      offerCategory: 'empty_slot',
                      terms: 'Limited same-day slots. Reservation required.',
                      reservationRequired: true,
                    },
                    {
                      label: 'Group deal',
                      typeId: 'bundle',
                      bundleText: '4-for-3 Group Platter & Drinks',
                      title: 'Group Deal (4+ Guests)',
                      offerCategory: 'group',
                      terms: 'Minimum 4 guests per table. Cannot combine with other promos.',
                      reservationRequired: true,
                    },
                  ].map((tpl) => (
                    <button
                      key={tpl.label}
                      type="button"
                      onClick={() => {
                        setTypeId(tpl.typeId);
                        if (tpl.percent) setPercent(tpl.percent);
                        if (tpl.bundleText) setBundleText(tpl.bundleText);
                        setTitle(tpl.title);
                        setOfferCategory(tpl.offerCategory);
                        setTerms(tpl.terms);
                        setReservationRequired(tpl.reservationRequired);
                        clear('title');
                        clear('discountValue');
                      }}
                      className="rounded-full border border-line bg-sand px-3 py-1.5 text-[12px] font-bold hover:border-accent hover:text-accent transition-colors"
                    >
                      {tpl.label}
                    </button>
                  ))}
                </div>

                <label className="block text-[13px] font-extrabold mb-2">Discount type</label>
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 mb-5">
                  {DISCOUNT_TYPES.map((t) => {
                    const Icon = t.icon;
                    const on = typeId === t.id;
                    return (
                      <button
                        key={t.id}
                        type="button"
                        onClick={() => setTypeId(t.id)}
                        className={`rounded-xl border py-3 flex flex-col items-center gap-1.5 text-[12.5px] font-extrabold transition-colors ${
                          on ? 'border-accent bg-accent text-white' : 'border-line bg-white hover:border-accent'
                        }`}
                      >
                        <Icon size={18} />
                        <span>{t.label}</span>
                      </button>
                    );
                  })}
                </div>

                {typeId === 'pct' && (
                  <div className="mb-5">
                    <label className="block text-[13px] font-extrabold mb-1.5">Percentage off</label>
                    <div className="flex gap-2">
                      <input
                        className="input flex-1"
                        type="number"
                        min={5}
                        max={90}
                        value={percent}
                        {...fieldProps('discountValue')}
                        onChange={(e) => setPercent(e.target.value)}
                      />
                      <span className="rounded-xl border border-line bg-sand px-4 py-2.5 font-extrabold text-[13px] flex items-center">
                        % off
                      </span>
                    </div>
                    <FieldError id={fieldErrorId('discountValue')} message={fieldErrors.discountValue} />
                  </div>
                )}

                {typeId === 'amount' && (
                  <div className="mb-5">
                    <label className="block text-[13px] font-extrabold mb-1.5">Amount discount</label>
                    <div className="flex gap-2">
                      <input
                        className="input flex-1"
                        type="number"
                        min={50}
                        step={50}
                        value={amount}
                        {...fieldProps('discountValue')}
                        onChange={(e) => setAmount(e.target.value)}
                      />
                      <span className="rounded-xl border border-line bg-sand px-4 py-2.5 font-extrabold text-[13px] flex items-center">
                        Rs off
                      </span>
                    </div>
                    <FieldError id={fieldErrorId('discountValue')} message={fieldErrors.discountValue} />
                  </div>
                )}

                {typeId === 'freebie' && (
                  <div className="mb-5">
                    <label className="block text-[13px] font-extrabold mb-1.5">Free item description</label>
                    <input
                      className="input w-full"
                      placeholder="e.g. Free iced tea with lunch"
                      value={freeText}
                      {...fieldProps('discountValue')}
                      onChange={(e) => setFreeText(e.target.value)}
                    />
                    <FieldError id={fieldErrorId('discountValue')} message={fieldErrors.discountValue} />
                  </div>
                )}

                {typeId === 'bundle' && (
                  <div className="mb-5">
                    <label className="block text-[13px] font-extrabold mb-1.5">Bundle deal description</label>
                    <input
                      className="input w-full"
                      placeholder="e.g. Burger + Beer combo for Rs 1800"
                      value={bundleText}
                      {...fieldProps('discountValue')}
                      onChange={(e) => setBundleText(e.target.value)}
                    />
                    <FieldError id={fieldErrorId('discountValue')} message={fieldErrors.discountValue} />
                  </div>
                )}

                <div className="mb-5">
                  <label className="block text-[13px] font-extrabold mb-1.5">Offer title</label>
                  <input
                    className="input w-full"
                    placeholder="e.g. 20% off after 8 PM"
                    value={title}
                    {...fieldProps('title')}
                    onChange={(e) => setTitle(e.target.value)}
                  />
                  <FieldError id={fieldErrorId('title')} message={fieldErrors.title} />
                </div>

                <div className="mb-5">
                  <label className="block text-[13px] font-extrabold mb-1.5">Schedule / Validity</label>
                  <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
                    {DURATIONS.map((d) => (
                      <button
                        key={d.id}
                        type="button"
                        onClick={() => applyDuration(d.id)}
                        className={`rounded-xl border py-2.5 font-extrabold text-[12.5px] transition-colors ${
                          duration === d.id ? 'border-accent bg-accent text-white' : 'border-line bg-white hover:border-accent'
                        }`}
                      >
                        {d.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-3 mb-2">
                  <div>
                    <label className="block text-[13px] font-extrabold mb-1.5">Start time</label>
                    <input
                      className="input"
                      type="time"
                      value={startTime}
                      onChange={(e) => {
                        setStartTime(e.target.value);
                        setDuration('custom');
                      }}
                    />
                  </div>
                  <div>
                    <label className="block text-[13px] font-extrabold mb-1.5">End time</label>
                    <input
                      className="input"
                      type="time"
                      value={endTime}
                      onChange={(e) => {
                        setEndTime(e.target.value);
                        setDuration('custom');
                      }}
                    />
                  </div>
                </div>
                {duration !== 'next2h' ? (
                  <label className="flex items-center gap-2.5 cursor-pointer select-none mb-5">
                    <input
                      type="checkbox"
                      checked={dailyOnly}
                      onChange={(e) => setDailyOnly(e.target.checked)}
                      className="h-4 w-4 accent-accent rounded"
                    />
                    <span className="text-[12.5px] font-semibold text-muted">
                      Only between these times each day (Sri Lankan time). Coupons can&rsquo;t be claimed or used outside them, and unused ones expire at the end time.
                    </span>
                  </label>
                ) : (
                  <p className="text-[12.5px] font-semibold text-muted mb-5">Runs for the next 2 hours. Unused coupons expire when it ends.</p>
                )}

                <div className="grid grid-cols-1 md:grid-cols-2 gap-3 mb-5">
                  <div>
                    <label className="block text-[13px] font-extrabold mb-1.5">
                      Scheduled start <span className="text-[11px] font-semibold text-muted">(optional future go-live)</span>
                    </label>
                    <input
                      className="input"
                      type="datetime-local"
                      value={startsAtLocal}
                      onChange={(e) => setStartsAtLocal(e.target.value)}
                    />
                  </div>
                  <div>
                    <label className="block text-[13px] font-extrabold mb-1.5">
                      Scheduled end <span className="text-[11px] font-semibold text-muted">(optional auto-expiry)</span>
                    </label>
                    <input
                      className="input"
                      type="datetime-local"
                      value={endsAtLocal}
                      onChange={(e) => setEndsAtLocal(e.target.value)}
                    />
                  </div>
                </div>

                <div className="grid grid-cols-1 md:grid-cols-2 gap-3 mb-5">
                  <div>
                    <label className="block text-[13px] font-extrabold mb-1.5">Offer category</label>
                    <select
                      className="input"
                      value={offerCategory}
                      onChange={(e) => setOfferCategory(e.target.value)}
                    >
                      <option value="general">General deal</option>
                      <option value="happy_hour">Happy hour</option>
                      <option value="off_peak">Off-peak</option>
                      <option value="empty_slot">Empty slot</option>
                      <option value="group">Group</option>
                      <option value="event">Event</option>
                    </select>
                  </div>
                  <div className="flex items-end pb-2">
                    <label className="flex items-center gap-2.5 cursor-pointer select-none">
                      <input
                        type="checkbox"
                        checked={reservationRequired}
                        onChange={(e) => setReservationRequired(e.target.checked)}
                        className="h-4 w-4 accent-accent rounded"
                      />
                      <span className="text-[13px] font-extrabold">Reserve to unlock</span>
                    </label>
                  </div>
                </div>

                {reservationRequired && (
                  <div className="mb-5">
                    <label htmlFor="offer-service" className="block text-[13px] font-extrabold mb-1.5">
                      Unlocked by booking{' '}
                      <span className="text-[11px] font-semibold text-muted">(travellers get the code when this booking is confirmed)</span>
                    </label>
                    {activeServices.length > 0 ? (
                      <select
                        id="offer-service"
                        className="input"
                        value={serviceId}
                        onChange={(e) => setServiceId(e.target.value)}
                      >
                        <option value="">No online booking (check reservations in person)</option>
                        {activeServices.map((svc) => (
                          <option key={svc.id} value={svc.id}>
                            {svc.name}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <p className="text-[12.5px] text-muted font-semibold">
                        Add a bookable service on the Services page to let travellers reserve and unlock this deal in the app.
                      </p>
                    )}
                  </div>
                )}

                <div className="mb-5">
                  <label className="block text-[13px] font-extrabold mb-1.5">Terms &amp; conditions</label>
                  <textarea
                    className="input min-h-[72px]"
                    placeholder="e.g. Valid on dine-in orders over Rs 2,000. Cannot be combined with other promos."
                    value={terms}
                    onChange={(e) => setTerms(e.target.value)}
                  />
                </div>

                <div className="flex items-center justify-between mb-1.5">
                  <label className="text-[13px] font-extrabold">Coupon limit</label>
                  <span className="text-[11.5px] text-muted font-semibold">how many free coupons travelers can claim</span>
                </div>
                <div className="flex gap-2">
                  <input
                    className="input flex-1 min-w-0"
                    type="number"
                    min={1}
                    value={limit}
                    disabled={unlimited}
                    onChange={(e) => setLimit(Number(e.target.value))}
                  />
                  <select
                    className="input w-auto"
                    aria-label="Limit counts"
                    value={limitPer}
                    disabled={unlimited}
                    onChange={(e) => setLimitPer(e.target.value === 'day' ? 'day' : 'total')}
                  >
                    <option value="total">in total</option>
                    <option value="day">per day</option>
                  </select>
                  <button
                    type="button"
                    onClick={() => setUnlimited((v) => !v)}
                    className={`rounded-xl border px-4 py-2.5 font-extrabold text-[13px] flex items-center gap-1.5 whitespace-nowrap transition-colors ${
                      unlimited ? 'border-accent text-accent bg-accent-tint' : 'border-line bg-white hover:border-accent'
                    }`}
                  >
                    <InfinityIcon size={15} /> Unlimited
                  </button>
                </div>

                {editingId && (
                  <button
                    type="button"
                    onClick={resetForm}
                    className="mt-4 text-[13px] font-extrabold text-muted hover:text-ink block"
                  >
                    Cancel edit &amp; start a new offer
                  </button>
                )}
              </div>

              {/* Traveler Preview & CTA */}
              <div className="card p-5 lg:sticky lg:top-5">
                <p className="text-[11px] font-extrabold uppercase text-muted mb-3 flex items-center gap-1.5">
                  <Zap size={12} /> Traveler preview
                </p>
                <div
                  className="rounded-2xl overflow-hidden mb-4"
                  style={{ background: 'linear-gradient(135deg, #0e8c8a 0%, #0b4a54 100%)' }}
                >
                  <div className="relative h-20 flex items-start p-3">
                    <span className="rounded-full bg-sun text-ink text-[11px] font-extrabold px-2.5 py-1">
                      {computedValue}
                    </span>
                    <Coffee size={22} className="absolute right-4 top-1/2 -translate-y-1/2 text-white/70" />
                  </div>
                  <div className="bg-white p-3">
                    <p className="font-extrabold text-[14px] truncate">{business?.name ?? 'Your business'}</p>
                    <p className="text-[13px] font-semibold text-muted truncate">{title || 'Offer title'}</p>
                    <p className="text-[11.5px] text-muted font-semibold mt-1">
                      {hasDailyHours ? `${to12h(startTime)} – ${to12h(endTime)}` : DURATIONS.find((d) => d.id === duration)?.label} ·{' '}
                      {unlimited ? 'Unlimited coupons' : `${limit} coupons${limitPer === 'day' ? ' a day' : ''}`}
                    </p>
                  </div>
                </div>

                {error && <p className="text-[13px] font-bold text-coral mb-3">{error}</p>}

                <button
                  className="btn btn-accent w-full py-3 flex items-center justify-center gap-2 mb-2.5"
                  disabled={save.isPending}
                  onClick={() => { if (check(offerRules())) save.mutate({ status: 'live', resetAfter: true }); }}
                >
                  <Rocket size={16} /> {save.isPending ? 'Publishing…' : 'Publish offer'}
                </button>
                <button
                  className="btn btn-secondary w-full py-3 font-extrabold text-[14px] flex items-center justify-center gap-2"
                  disabled={save.isPending}
                  onClick={() => { if (check(offerRules())) save.mutate({ status: 'draft', resetAfter: true }); }}
                >
                  <Pencil size={15} /> Save as draft
                </button>
                <p className="text-[11.5px] text-muted font-semibold text-center mt-2.5">
                  Publish goes live instantly · drafts stay private
                </p>
              </div>
            </div>
          )}

          {/* Existing Offers Grid */}
          <div className="flex flex-wrap items-center justify-between gap-2 mb-1">
            <h2 className="text-lg font-extrabold flex items-center gap-2">
              Your active &amp; saved offers
              <span className="rounded-full bg-accent-tint text-accent text-[12.5px] font-extrabold w-6 h-6 flex items-center justify-center">
                {offers.length}
              </span>
            </h2>
            <div className="flex flex-wrap gap-1.5">
              {FILTERS.map((f) => (
                <button
                  key={f.id}
                  onClick={() => setFilter(f.id)}
                  className={`rounded-full border px-3.5 py-1.5 text-[12.5px] font-extrabold transition-colors ${
                    filter === f.id ? 'border-accent bg-accent text-white' : 'border-line bg-white hover:border-accent'
                  }`}
                >
                  {f.label} {counts[f.id]}
                </button>
              ))}
            </div>
          </div>
          <p className="text-[13px] text-muted font-semibold mb-4">
            Live offers show on every traveler&rsquo;s map and spots feed · drafts stay private · ended offers keep stats.
          </p>

          {offersLoading ? (
            <div className="card p-8 text-center text-muted font-semibold">Loading offers…</div>
          ) : offersError && offers.length === 0 ? (
            <LoadError what="your offers" onRetry={() => refetchOffers()} retrying={offersFetching} />
          ) : visible.length === 0 ? (
            <div className="card">
              {offers.length === 0 ? (
                <EmptyState
                  icon={<Tag size={30} />}
                  title="No offers yet"
                  body="Once you publish an offer, it shows on travellers’ maps nearby."
                />
              ) : (
                <EmptyState
                  title="Nothing matches"
                  body={q ? 'No offers match your search in this filter.' : 'No offers with this status.'}
                />
              )}
            </div>
          ) : (
          <div className="grid md:grid-cols-2 xl:grid-cols-3 gap-4">
            {visible.map((o) => (
              <OfferCard
                key={o.id}
                offer={o}
                onEdit={() => startEdit(o)}
                readOnly={isStaff}
                onSetStatus={(status) => setStatus.mutate({ id: o.id, status })}
                onDelete={() => askDelete(o)}
                onOpenDetail={() => setDetailOfferId(o.id)}
              />
            ))}
          </div>
          )}
        </div>
      )}

      {/* TAB 3: LOYALTY CARD (stamps via the coupon scanner)           */}
      {activeTab === 'loyalty' && <LoyaltyCardPanel canEdit={!isStaff} />}

      {/* ───────────────────────────────────────────────────────────── */}
      {/* TAB 2: FLASH BEACON (Real-time dead-hour push blast)          */}
      {/* ───────────────────────────────────────────────────────────── */}
      {activeTab === 'flash' && (
        <div className="space-y-6">
          <div className="card p-4 sm:p-6">
            <div className="flex items-center gap-3 mb-5">
              <span className="w-10 h-10 rounded-2xl bg-[#fdf0cd] text-[#a97b00] flex items-center justify-center shrink-0">
                <Zap size={20} />
              </span>
              <div>
                <h2 className="font-extrabold text-[18px]">Flash Sale Broadcast</h2>
                <p className="text-[13px] text-muted font-semibold">
                  Slow afternoon or unexpected empty tables? Blast an urgent deal to everyone nearby instantly.
                </p>
              </div>
            </div>

            <div className="grid md:grid-cols-[1fr_auto] gap-8 items-center bg-sand/30 p-4 sm:p-6 rounded-2xl border border-line">
              <div>
                <label className="block text-[13px] font-extrabold mb-2 text-ink">Choose Discount Percentage</label>
                <div className="flex flex-wrap gap-2 mb-6">
                  {FLASH_DISCOUNTS.map((pct) => (
                    <button
                      key={pct}
                      type="button"
                      onClick={() => setFlashDiscount(pct)}
                      className={`rounded-xl border px-5 py-2.5 text-[14px] font-extrabold transition-all ${
                        flashDiscount === pct
                          ? 'border-accent bg-accent text-white shadow-xs'
                          : 'border-line bg-white hover:border-accent text-ink'
                      }`}
                    >
                      {pct}% off
                    </button>
                  ))}
                </div>

                <div className="flex items-center gap-4">
                  <span className="w-16 h-16 rounded-2xl border-2 border-line bg-white flex flex-col items-center justify-center text-[13px] font-black text-ink shrink-0 shadow-xs">
                    {growth?.flash?.inRange ?? '—'}
                    <span className="text-[8.5px] text-muted font-extrabold tracking-wider">IN RANGE</span>
                  </span>
                  <div>
                    <p className="font-extrabold text-[15px] text-ink">
                      {growth?.flash?.inRange ?? '—'} active travelers {flashRadiusKm != null ? `within ${flashRadiusKm} km` : 'nearby'}
                    </p>
                    <p className="text-[13px] text-muted font-medium mt-0.5">
                      {growth?.flash?.nomads ?? 0} digital nomads · {growth?.flash?.surfers ?? 0} surfers ·{' '}
                      <span className="font-extrabold text-ink">{growth?.flash?.reachable ?? 0} get flash sale alerts</span>
                    </p>
                    <p className="text-[12px] text-muted font-medium mt-1">
                      Counts {BRAND_NAME} users seen around you today.{' '}
                      {flashCooldownText && `1 flash sale every ${flashCooldownText} · `}
                      {flashLastSent == null
                        ? 'never sent'
                        : flashCoolingDown
                          ? `next one in ${Math.ceil((flashCooldownMins - flashLastSent) / 60)}h`
                          : `last sent ${Math.round(flashLastSent / 60)}h ago`}
                    </p>
                    {growth?.flash?.locationMissing && (
                      <p className="text-[12px] text-coral font-bold mt-1">
                        Set your map pin on the Business Profile page so we can find travellers near you.
                      </p>
                    )}
                  </div>
                </div>
              </div>

              <div className="flex flex-col items-center justify-center shrink-0">
                <button
                  type="button"
                  onClick={() => !flashDisabled && sendFlashSale.mutate()}
                  disabled={flashDisabled}
                  className="w-36 h-36 rounded-full flex flex-col items-center justify-center text-white font-black gap-1 disabled:opacity-50 transition-all active:scale-95 shadow-md"
                  style={{ background: 'linear-gradient(135deg, #f0682f, #c94f1c)' }}
                >
                  <Radio size={24} className="animate-pulse" />
                  <span className="text-[14px] tracking-tight">
                    {sendFlashSale.isPending ? 'Broadcasting…' : 'Broadcast Now'}
                  </span>
                  <span className="text-[11px] font-bold opacity-90">
                    {flashDiscount}% OFF{flashRadiusKm != null ? ` · ${flashRadiusKm} km` : ''}
                  </span>
                </button>
                <p className="text-[11.5px] text-muted font-semibold mt-2.5">Push to opted-in travellers nearby</p>
                {flashMonthlyLimit != null && (
                  <p className="text-[11.5px] font-semibold mt-1 text-muted">
                    {flashMonthlyLimit < 0
                      ? 'Unlimited flash sales on your plan'
                      : flashMonthlyLimit === 0
                        ? 'Flash sales are not in your plan. Upgrade on the Subscription page to send them.'
                        : `${flashSentThisMonth} of ${flashMonthlyLimit} used this month`}
                  </p>
                )}
              </div>
            </div>

            {sendFlashSale.isError && (
              <p className="text-[13px] font-bold mt-4 text-center text-coral">
                {sendFlashSale.error instanceof Error ? sendFlashSale.error.message : 'Could not broadcast — please try again.'}
              </p>
            )}
            {sendFlashSale.isSuccess && (
              <p className="text-[13px] font-bold mt-4 text-center text-emerald-600 flex items-center justify-center gap-1.5">
                <Check size={16} />
                {sendFlashSale.data?.recipients
                  ? `Sent to ${sendFlashSale.data.recipients} traveller${sendFlashSale.data.recipients === 1 ? '' : 's'} nearby.`
                  : 'Flash sale recorded. No opted-in travellers are nearby right now, so no notifications went out.'}
              </p>
            )}
          </div>

          <div className="grid md:grid-cols-3 gap-4">
            <div className="card p-5">
              <span className="w-8 h-8 rounded-lg bg-accent/15 text-accent flex items-center justify-center mb-3">
                <Radio size={16} />
              </span>
              <h3 className="font-extrabold text-[14px]">{flashRadiusKm != null ? `${flashRadiusKm} km push` : 'Nearby push'}</h3>
              <p className="text-[12.5px] text-muted font-medium mt-1 leading-relaxed">
                Goes to travellers seen near you today who switched on offer alerts in the app, so it reaches people who are nearby and want deals.
              </p>
            </div>
            <div className="card p-5">
              <span className="w-8 h-8 rounded-lg bg-accent/15 text-accent flex items-center justify-center mb-3">
                <Flame size={16} />
              </span>
              <h3 className="font-extrabold text-[14px]">Honour it for 2 hours</h3>
              <p className="text-[12.5px] text-muted font-medium mt-1 leading-relaxed">
                The notification tells travellers the discount runs for the next 2 hours. Make sure your staff know before you send it.
              </p>
            </div>
            <div className="card p-5">
              <span className="w-8 h-8 rounded-lg bg-accent/15 text-accent flex items-center justify-center mb-3">
                <Calendar size={16} />
              </span>
              <h3 className="font-extrabold text-[14px]">Anti-Spam Cooldown</h3>
              <p className="text-[12.5px] text-muted font-medium mt-1 leading-relaxed">
                A built-in cooldown{flashCooldownText ? ` of ${flashCooldownText}` : ''} between flash sales maintains authenticity so travelers take flash beacons seriously when they pop up.
              </p>
            </div>
          </div>
        </div>
      )}

      {/* Offer Detail Drawer */}
      <OfferDetailDrawer
        offer={detailOffer}
        onClose={() => setDetailOfferId(null)}
        onSetStatus={
          isStaff
            ? undefined
            : (status) => detailOfferId && setStatus.mutate({ id: detailOfferId, status })
        }
        onDelete={
          isStaff
            ? undefined
            : () => {
                if (detailOfferId) remove.mutate(detailOfferId);
                setDetailOfferId(null);
              }
        }
      />
    </Shell>
  );
}

function OfferCard({
  offer,
  onEdit,
  onSetStatus,
  onDelete,
  onOpenDetail,
  readOnly,
}: {
  offer: Offer;
  onEdit: () => void;
  onSetStatus: (status: OfferStatus) => void;
  onDelete: () => void;
  onOpenDetail: () => void;
  readOnly?: boolean;
}) {
  const Icon = TYPE_ICON[offer.type] ?? Tag;
  // The bar fills as coupons go (today's, for a per-day limit).
  const used = offer.limit > 0 ? offer.limit - (offer.couponsLeft ?? offer.limit) : 0;
  const pct = offer.limit > 0 ? Math.min(100, Math.round((used / offer.limit) * 100)) : 0;
  const barColor = offer.status === 'ending' ? '#eaa200' : offer.status === 'live' ? undefined : '#cbd5d3';

  return (
    <div className="card p-4 cursor-pointer" onClick={onOpenDetail}>
      <div className="flex items-start gap-3 mb-2.5">
        <span className="w-9 h-9 rounded-xl bg-accent-tint text-accent flex items-center justify-center shrink-0">
          <Icon size={17} />
        </span>
        <div className="flex-1 min-w-0">
          <p className="font-extrabold text-[14.5px] truncate">{offer.title}</p>
          <div className="flex items-center gap-2 mt-1 flex-wrap">
            <span className="badge bg-sand text-ink border border-line/60">
              <Tag size={10} /> {offer.value}
            </span>
            <StatusPill status={offer.status} />
          </div>
        </div>
      </div>

      {offer.status === 'draft' ? (
        <div className="rounded-xl bg-sand px-3 py-2.5 mb-3 flex items-center gap-2 text-[12.5px] font-semibold text-muted">
          <EyeOff size={14} /> Not visible to travelers yet — publish when ready.
        </div>
      ) : (
        <>
          <div className="flex items-center justify-between text-[12.5px] font-bold mb-1">
            <span>{couponsLeftLabel(offer)}</span>
            <span className="text-accent">{offer.claimed} claimed · {offer.redeemed} redeemed</span>
          </div>
          {offer.limit > 0 && (
            <div className="h-2 rounded-full bg-line overflow-hidden mb-2.5">
              <div className="h-full rounded-full" style={{ width: `${pct}%`, background: barColor ?? 'var(--accent)' }} />
            </div>
          )}
        </>
      )}

      <p className="text-[12px] text-muted font-semibold flex items-center gap-1.5 mb-3">
        <Calendar size={12} /> {offer.status === 'draft' ? 'Schedule set on publish' : `${offer.start} → ${offer.end}`}
        {offer.dailyStart && offer.dailyEnd && ` · daily ${to12h(offer.dailyStart)} – ${to12h(offer.dailyEnd)}`}
      </p>

      {!readOnly && (
        <div className="grid grid-cols-3 gap-1.5" onClick={(e) => e.stopPropagation()}>
          <button className="btn btn-secondary py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold" onClick={onEdit}>
            <Pencil size={13} /> Edit
          </button>
          {offer.status === 'scheduled' && (
            <button className="btn btn-secondary py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold" onClick={() => onSetStatus('draft')}>
              <EyeOff size={13} /> Unschedule
            </button>
          )}
          {offer.status === 'draft' && (
            <button className="btn btn-secondary py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold" onClick={() => onSetStatus('live')}>
              <Zap size={13} /> Publish
            </button>
          )}
          {(offer.status === 'live' || offer.status === 'ending') && (
            <button
              className="btn btn-secondary py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold text-[#d9534f] hover:text-[#c9302c]"
              onClick={() => onSetStatus('ended')}
            >
              <PowerOff size={13} /> Close
            </button>
          )}
          {offer.status === 'ended' && (
            <button
              className="btn btn-secondary py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold text-accent"
              onClick={() => onSetStatus('live')}
            >
              <RotateCcw size={13} /> Reopen
            </button>
          )}
          <button className="btn btn-danger-outline py-1.5 px-2 sm:px-3.5 text-[12px] font-extrabold" onClick={onDelete}>
            <Trash2 size={13} /> Delete
          </button>
        </div>
      )}
    </div>
  );
}
