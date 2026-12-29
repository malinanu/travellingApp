'use client';

// Services & experiences: everything a bookable business or local host
// offers travellers — tables, sessions, stays, rentals, experiences and
// ticketed events. Prices are in LKR; travellers pay in the app and Spotto
// takes its commission before paying the rest out. Free table bookings
// cost the traveller nothing (Spotto charges a small fee per seated guest).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarCheck, CalendarPlus, Eye, Pause, Pencil, Play, Plus, Trash2, TriangleAlert, Users, X } from 'lucide-react';
import { useMemo, useState } from 'react';

import {
  DataTable, Drawer, EmptyState, StatusPill, allowedBookingTypes, formatLocalDateTime, formatMinor, parseMajorToMinor, useConfirm,
  type BookableService, type BookingServiceType, type CapacityUnit, type PricingMode, type Scheduling,
  type ServiceAvailabilityDoc, type ServiceAvailabilityWindow, type ServiceOccurrence, BRAND_NAME, errorMessage, UserError,
} from '@spotto/shared';
import { LoadError } from '../../components/load-error';
import Shell, { RoleLockedCard, useBusiness, useMe } from '../../components/shell';
import { api } from '../../lib/api';
import { BOOKING_TYPE_INFO, WEEKDAYS, colomboLocalToISO, colomboToday } from '../../lib/booking-ui';

type FormState = {
  id: string | null;
  type: BookingServiceType;
  name: string;
  description: string;
  pricingMode: PricingMode;
  price: string; // LKR as typed
  priceLabel: string;
  capacity: number;
  capacityUnit: CapacityUnit;
  durationMins: number;
  partySizeMin: number;
  partySizeMax: number;
  guestsPerRoom: number;
  scheduling: Scheduling;
  windows: Record<string, ServiceAvailabilityWindow[]>;
  blackoutDates: string[];
  meetingPoint: string;
  freeCancelHours: number;
  lateCancelRefundPct: number;
  active: boolean;
};

const DEFAULT_WINDOWS = () => Object.fromEntries(WEEKDAYS.map((d) => [d.id, [{ start: '09:00', end: '17:00' }]]));

function blankForm(type: BookingServiceType, isHost: boolean): FormState {
  const people = type === 'experience' || type === 'event';
  return {
    id: null, type, name: '', description: '',
    pricingMode: type === 'table' ? 'free' : type === 'stay' ? 'per_night' : people ? 'per_person' : 'per_booking',
    price: '', priceLabel: '', capacity: people ? 10 : 1, capacityUnit: people ? 'guests' : 'bookings',
    durationMins: type === 'table' ? 90 : people ? 180 : 60, partySizeMin: 1, partySizeMax: people ? 6 : 4, guestsPerRoom: 2,
    scheduling: type === 'event' || (people && isHost) ? 'occurrences' : 'weekly',
    windows: DEFAULT_WINDOWS(), blackoutDates: [], meetingPoint: '', freeCancelHours: 24, lateCancelRefundPct: 0, active: true,
  };
}

function formFromService(s: BookableService): FormState {
  return {
    id: s.id, type: s.type, name: s.name, description: s.description,
    pricingMode: s.pricingMode ?? 'free', price: s.priceMinor ? String(s.priceMinor / 100) : '', priceLabel: s.priceLabel ?? '',
    capacity: s.capacity || 1, capacityUnit: s.capacityUnit ?? 'bookings', durationMins: s.durationMins || 60,
    partySizeMin: s.partySizeMin || 1, partySizeMax: s.partySizeMax || 4, guestsPerRoom: s.guestsPerRoom || 2,
    scheduling: s.scheduling ?? 'weekly',
    windows: s.availability ? Object.fromEntries(WEEKDAYS.map((d) => [d.id, s.availability?.[d.id] ?? []])) : DEFAULT_WINDOWS(),
    blackoutDates: s.blackoutDates ?? [], meetingPoint: s.meetingPoint?.note ?? '',
    freeCancelHours: s.freeCancelHours ?? 24, lateCancelRefundPct: s.lateCancelRefundPct ?? 0, active: s.active,
  };
}

function priceSummary(s: BookableService): string {
  if (!s.priceMinor || s.pricingMode === 'free') return 'Free';
  const amount = formatMinor(s.priceMinor);
  return s.pricingMode === 'per_person' ? `${amount} / person` : s.pricingMode === 'per_night' ? `${amount} / night` : `${amount} / booking`;
}

export default function ServicesPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const isStaff = me?.vendorRole === 'staff';
  const { data: business } = useBusiness();
  const isHost = business?.kind === 'host';
  const types = allowedBookingTypes(business?.category) as BookingServiceType[];
  const { data: services = [], isLoading, isError, refetch, isFetching } = useQuery<BookableService[]>({
    queryKey: ['vendor-services'],
    queryFn: () => api.get<BookableService[]>('/vendor/services'),
    enabled: !isStaff,
  });
  const [form, setForm] = useState<FormState | null>(null);
  const [datesFor, setDatesFor] = useState<BookableService | null>(null);
  const [confirm, confirmDialog] = useConfirm();

  const toggleActive = useMutation({
    mutationFn: (s: BookableService) => api.put(`/vendor/services/${s.id}`, { ...s, active: !s.active }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['vendor-services'] }),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del<{ status: string }>(`/vendor/services/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['vendor-services'] }),
  });

  if (isStaff) return <Shell><RoleLockedCard what="Services" /></Shell>;

  const onDelete = async (s: BookableService) => {
    const ok = await confirm({
      title: `Delete “${s.name}”?`,
      body: 'Travellers can no longer book it. If it already has bookings, it’s archived instead so their history stays; those bookings aren’t cancelled.',
      confirmLabel: 'Delete', tone: 'danger',
    });
    if (ok) remove.mutate(s.id);
  };

  return (
    <Shell>
      {confirmDialog}
      <div className="flex flex-wrap items-end justify-between gap-3 mb-5">
        <div>
          <h2 className="font-display font-extrabold text-[24px]">{isHost ? 'Your experiences' : 'Services & experiences'}</h2>
          <p className="text-muted font-semibold text-[13.5px] max-w-2xl">
            What travellers can book with you. They pay in the {BRAND_NAME} app; you get paid out weekly after each booking takes place.
            {types.includes('table') && ` Free table bookings stay free for guests: ${BRAND_NAME} charges a small fee per guest you seat.`}
          </p>
        </div>
        {types.length > 0 && (
          <button className="btn btn-accent" onClick={() => setForm(blankForm(types[0], isHost))}>
            <Plus size={16} /> New {isHost ? 'experience' : 'service'}
          </button>
        )}
      </div>

      <div className="card">
        <DataTable
          loading={isLoading}
          rows={services}
          rowKey={(s) => s.id}
          onRowClick={(s) => setForm(formFromService(s))}
          empty={isError ? (
            <div className="p-4"><LoadError what="your services" onRetry={() => refetch()} retrying={isFetching} /></div>
          ) : (
            <EmptyState
              icon={<CalendarCheck size={34} />}
              title={types.length ? 'Nothing bookable yet' : 'Your category doesn’t take bookings'}
              body={types.length
                ? 'Add what travellers can book: a table, a class, a room, a tour or an event night.'
                : 'Change your business category in Profile if you’d like to take bookings.'}
              action={types.length ? (
                <button className="btn btn-accent" onClick={() => setForm(blankForm(types[0], isHost))}>
                  <Plus size={16} /> Add your first one
                </button>
              ) : undefined}
            />
          )}
          columns={[
            {
              key: 'name', header: 'Name', sortValue: (s) => s.name.toLowerCase(),
              render: (s) => {
                const Icon = BOOKING_TYPE_INFO[s.type]?.icon ?? CalendarCheck;
                return (
                  <span className="flex items-center gap-2.5">
                    <span className="w-8 h-8 rounded-lg bg-accent-tint text-accent flex items-center justify-center shrink-0"><Icon size={16} /></span>
                    <span>
                      <span className="block font-extrabold">{s.name}</span>
                      <span className="block text-[12px] text-muted font-semibold">{BOOKING_TYPE_INFO[s.type]?.label ?? s.type}</span>
                    </span>
                  </span>
                );
              },
            },
            { key: 'price', header: 'Price', render: (s) => <span className="font-bold">{priceSummary(s)}</span> },
            {
              key: 'capacity', header: 'Capacity',
              render: (s) => <span className="inline-flex items-center gap-1 font-semibold"><Users size={13} /> {s.capacity} {s.capacityUnit === 'guests' ? 'guests' : s.type === 'stay' ? 'rooms' : 'at once'}</span>,
            },
            {
              key: 'when', header: 'When',
              render: (s) => <span className="font-semibold text-muted">{s.scheduling === 'occurrences' ? 'Set dates' : 'Weekly times'}</span>,
            },
            {
              key: 'status', header: 'Status',
              // Taken down by an admin: off until they reinstate it; the note says why.
              render: (s) => s.takenDownAt
                ? <span className="block max-w-[220px] text-[12px] font-bold text-rose-600" title={s.takedownReason}>Taken down by {BRAND_NAME}{s.takedownReason ? `: ${s.takedownReason}` : ''}</span>
                : <StatusPill status={s.active ? 'confirmed' : 'cancelled'} className="!normal-case" />,
            },
            {
              key: 'actions', header: '', align: 'right',
              render: (s) => (
                <span className="inline-flex gap-1" onClick={(e) => e.stopPropagation()}>
                  {s.scheduling === 'occurrences' && (
                    <button className="btn btn-secondary !px-2.5 !py-1.5 text-[12.5px]" onClick={() => setDatesFor(s)} title="Dates">
                      <CalendarPlus size={14} /> Dates
                    </button>
                  )}
                  <button className="btn btn-secondary !px-2.5 !py-1.5" onClick={() => setForm(formFromService(s))} title="Edit"><Pencil size={14} /></button>
                  {!s.takenDownAt && (
                    <button className="btn btn-secondary !px-2.5 !py-1.5" onClick={() => toggleActive.mutate(s)} title={s.active ? 'Pause bookings' : 'Take bookings again'}>
                      {s.active ? <Pause size={14} /> : <Play size={14} />}
                    </button>
                  )}
                  <button className="btn btn-secondary !px-2.5 !py-1.5 text-rose-600" onClick={() => onDelete(s)} title="Delete"><Trash2 size={14} /></button>
                </span>
              ),
            },
          ]}
        />
      </div>

      {form && (
        <ServiceEditor
          form={form}
          types={types}
          isHost={isHost}
          onChange={setForm}
          onClose={() => setForm(null)}
          onSaved={(saved) => {
            qc.invalidateQueries({ queryKey: ['vendor-services'] });
            setForm(null);
            if (saved.scheduling === 'occurrences' && !form.id) setDatesFor(saved);
          }}
        />
      )}
      {datesFor && <OccurrencesDrawer service={datesFor} onClose={() => setDatesFor(null)} />}
    </Shell>
  );
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="block">
      <span className="block text-[12.5px] font-extrabold mb-1">{label}</span>
      {children}
      {hint && <span className="block text-[11.5px] text-muted font-semibold mt-1">{hint}</span>}
    </label>
  );
}

function Section({ title, intro, children }: { title: string; intro?: string; children: React.ReactNode }) {
  return (
    <section className="mb-6">
      <h4 className="text-[11.5px] font-extrabold uppercase tracking-wide text-muted mb-1">{title}</h4>
      {intro && <p className="text-[12px] text-muted font-semibold mb-2.5 leading-snug">{intro}</p>}
      {!intro && <div className="mb-1.5" />}
      <div className="space-y-3">{children}</div>
    </section>
  );
}

const PRICING_HINT: Record<PricingMode, string> = {
  free: 'Guests pay nothing to book.',
  per_person: 'The price × the number of people.',
  per_booking: 'One price, however many people come.',
  per_night: 'The price × the number of nights.',
};

/** "90 minutes" → "1 hour 30 minutes". */
function durationText(mins: number): string {
  if (!mins || mins < 1) return 'Not set';
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  const hs = h ? `${h} hour${h === 1 ? '' : 's'}` : '';
  const ms = m ? `${m} minute${m === 1 ? '' : 's'}` : '';
  return [hs, ms].filter(Boolean).join(' ');
}

const toMinutes = (t: string) => {
  const [h, m] = t.split(':').map(Number);
  return (h || 0) * 60 + (m || 0);
};
const clock = (mins: number) => {
  const h = Math.floor(mins / 60) % 24;
  const m = mins % 60;
  return `${h % 12 || 12}:${String(m).padStart(2, '0')} ${h < 12 ? 'am' : 'pm'}`;
};

/**
 * The start times travellers are offered on one day: back to back from the
 * start of each set of hours, each as long as the service, finishing by the
 * end. Mirrors the server (handleServiceAvailability in booking_traveller.go).
 */
function slotTimes(windows: ServiceAvailabilityWindow[], durationMins: number): string[] {
  const step = durationMins > 0 ? durationMins : 60;
  const out: string[] = [];
  for (const w of windows) {
    const end = toMinutes(w.end);
    for (let t = toMinutes(w.start); t + step <= end; t += step) out.push(clock(t));
  }
  return out;
}

/** A plain-language summary of what a traveller will see, updated as the vendor types. */
function TravellerPreview({ form }: { form: FormState }) {
  const isStay = form.type === 'stay';
  const label = BOOKING_TYPE_INFO[form.type]?.label ?? 'Booking';
  const price = parseMajorToMinor(form.price);
  const priceLine = form.pricingMode === 'free'
    ? form.type === 'table' ? 'Free for guests. You pay a small fee for each guest who turns up.' : 'Free for guests.'
    : price
      ? `${formatMinor(price)} ${form.pricingMode === 'per_person' ? 'per person' : form.pricingMode === 'per_night' ? 'per night' : 'per booking'}${form.priceLabel.trim() ? ` (${form.priceLabel.trim()})` : ''}.`
      : 'Price not set yet.';
  const group = form.partySizeMin === form.partySizeMax
    ? `exactly ${form.partySizeMin} ${form.partySizeMin === 1 ? 'person' : 'people'}`
    : `${form.partySizeMin} to ${form.partySizeMax} people`;
  const capacityLine = isStay
    ? `${form.capacity} room${form.capacity === 1 ? '' : 's'}, up to ${form.guestsPerRoom} guest${form.guestsPerRoom === 1 ? '' : 's'} each. Guests choose check-in and check-out dates.`
    : form.capacityUnit === 'guests'
      ? `Groups of ${group}. At most ${form.capacity} people in total at each time.`
      : `Groups of ${group}. At most ${form.capacity} booking${form.capacity === 1 ? '' : 's'} at each time${form.capacity === 1 ? ', so the next group has to pick another time' : ''}.`;

  // Days with the same times are shown together: "Mon–Fri: 9:00 am, 10:00 am …".
  const rows: { days: string[]; times: string[]; empty: boolean }[] = [];
  const problems: string[] = [];
  if (!isStay && form.scheduling === 'weekly') {
    for (const d of WEEKDAYS) {
      const w = form.windows[d.id] ?? [];
      if (!w.length) continue;
      const times = slotTimes(w, form.durationMins);
      if (!times.length) problems.push(d.label);
      const last = rows[rows.length - 1];
      if (last && last.times.join() === times.join()) last.days.push(d.label);
      else rows.push({ days: [d.label], times, empty: !times.length });
    }
  }
  const dayRange = (days: string[]) => (days.length > 2 ? `${days[0]}–${days[days.length - 1]}` : days.join(', '));
  const timeList = (t: string[]) => (t.length > 6 ? `${t.slice(0, 5).join(', ')} … ${t[t.length - 1]} (${t.length} times)` : t.join(', '));

  return (
    <div className="rounded-xl border border-accent/30 bg-accent-tint/60 p-3.5 mb-6">
      <p className="flex items-center gap-1.5 text-[11.5px] font-extrabold uppercase tracking-wide text-accent mb-1.5">
        <Eye size={14} /> What travellers will see
      </p>
      <p className="font-extrabold text-[14px]">{form.name.trim() || `Your ${label.toLowerCase()}`}</p>
      <ul className="mt-1 space-y-1 text-[12.5px] font-semibold leading-snug">
        <li>{priceLine}</li>
        <li>{capacityLine}</li>
        {!isStay && form.scheduling === 'weekly' && (
          rows.length === 0
            ? <li className="text-rose-700">No days ticked, so nobody can book yet.</li>
            : rows.map((r) => (
              <li key={r.days.join()}>
                <span className="font-extrabold">{dayRange(r.days)}:</span>{' '}
                {r.empty ? <span className="text-rose-700">no times fit</span> : `${timeList(r.times)}. Each booking lasts ${durationText(form.durationMins).toLowerCase()}.`}
              </li>
            ))
        )}
        {!isStay && form.scheduling === 'occurrences' && <li>Only on the dates and times you add.</li>}
        {(form.type === 'table' || form.type === 'session' || form.type === 'rental') && form.scheduling === 'weekly' && (
          <li className="text-muted">Times when your Business Profile says you’re closed are hidden.</li>
        )}
      </ul>
      {problems.length > 0 && (
        <p className="flex gap-1.5 mt-2 text-[12px] font-bold text-rose-700">
          <TriangleAlert size={14} className="shrink-0 mt-0.5" />
          The hours on {problems.join(', ')} are shorter than one booking ({durationText(form.durationMins).toLowerCase()}), so no times fit. Make the hours longer or the booking shorter.
        </p>
      )}
    </div>
  );
}

function ServiceEditor({ form, types, isHost, onChange, onClose, onSaved }: {
  form: FormState;
  types: BookingServiceType[];
  isHost: boolean;
  onChange: (f: FormState) => void;
  onClose: () => void;
  onSaved: (s: BookableService) => void;
}) {
  const [error, setError] = useState<string | null>(null);
  const [newBlackout, setNewBlackout] = useState('');
  const set = <K extends keyof FormState>(k: K, v: FormState[K]) => onChange({ ...form, [k]: v });
  const isStay = form.type === 'stay';
  const isEvent = form.type === 'event';
  const people = form.type === 'experience' || form.type === 'event';
  const priceMinor = form.pricingMode === 'free' ? 0 : parseMajorToMinor(form.price);

  const save = useMutation({
    mutationFn: () => {
      if (form.pricingMode !== 'free' && !priceMinor) throw new UserError('Enter a price in LKR, or make it free.');
      const availability: ServiceAvailabilityDoc | undefined = isStay || form.scheduling === 'occurrences' ? undefined
        : Object.fromEntries(Object.entries(form.windows).filter(([, w]) => w.length > 0));
      const body: Partial<BookableService> = {
        name: form.name.trim(), description: form.description.trim(), type: form.type,
        pricingMode: form.pricingMode, priceMinor: priceMinor ?? 0, currency: 'LKR', priceLabel: form.priceLabel.trim(),
        capacity: form.capacity, capacityUnit: form.capacityUnit,
        durationMins: isStay ? undefined : form.durationMins,
        partySizeMin: isStay ? undefined : form.partySizeMin, partySizeMax: isStay ? undefined : form.partySizeMax,
        guestsPerRoom: isStay ? form.guestsPerRoom : undefined,
        scheduling: form.scheduling, availability, blackoutDates: form.blackoutDates,
        meetingPoint: form.meetingPoint.trim() ? { note: form.meetingPoint.trim() } : undefined,
        freeCancelHours: form.freeCancelHours, lateCancelRefundPct: form.lateCancelRefundPct, active: form.active,
      };
      return form.id ? api.put<BookableService>(`/vendor/services/${form.id}`, body) : api.post<BookableService>('/vendor/services', body);
    },
    onSuccess: onSaved,
    onError: (e) => setError(errorMessage(e, 'Couldn’t save. Please try again.')),
  });

  const setWindow = (day: string, i: number, k: 'start' | 'end', v: string) =>
    set('windows', { ...form.windows, [day]: form.windows[day].map((w, j) => (j === i ? { ...w, [k]: v } : w)) });

  return (
    <Drawer
      open
      width={560}
      onClose={onClose}
      title={form.id ? `Edit ${form.name || 'service'}` : `New ${isHost ? 'experience' : 'service'}`}
      footer={<>
        {error && <span className="mr-auto text-[12.5px] font-bold text-rose-600 self-center">{error}</span>}
        <button className="btn btn-secondary" onClick={onClose}>Cancel</button>
        <button className="btn btn-accent" disabled={!form.name.trim() || save.isPending} onClick={() => { setError(null); save.mutate(); }}>
          {save.isPending ? 'Saving…' : form.id ? 'Save changes' : 'Create'}
        </button>
      </>}
    >
      <TravellerPreview form={form} />

      <Section title="What is it" intro="Pick the kind of booking, then name it the way travellers would search for it.">
        {!form.id && types.length > 1 && (
          <div className="grid grid-cols-2 gap-2">
            {types.map((t) => {
              const info = BOOKING_TYPE_INFO[t];
              const Icon = info.icon;
              const on = form.type === t;
              return (
                <button key={t} type="button" onClick={() => onChange({ ...blankForm(t, isHost), name: form.name, description: form.description })}
                  className={`rounded-xl border p-3 text-left transition-colors ${on ? 'border-accent bg-accent-tint' : 'border-line hover:border-accent'}`}>
                  <span className="flex items-center gap-2 font-extrabold text-[13.5px]"><Icon size={16} className="text-accent" /> {info.label}</span>
                  <span className="block text-[11.5px] text-muted font-semibold mt-1 leading-snug">{info.hint}</span>
                </button>
              );
            })}
          </div>
        )}
        <Field label="Name" hint="Shown to travellers in the app.">
          <input className="input" value={form.name} onChange={(e) => set('name', e.target.value)}
            placeholder={people ? 'e.g. Sunrise whale watching' : isStay ? 'e.g. Deluxe sea-view room' : 'e.g. Dinner table'} />
        </Field>
        <Field label="Description" hint="Optional. A sentence or two is enough.">
          <textarea className="input" rows={3} value={form.description} onChange={(e) => set('description', e.target.value)}
            placeholder="What’s included, what to bring, who it suits." />
        </Field>
        {(people || isHost) && (
          <Field label="Meeting point" hint="Where guests find you. Shown after they book.">
            <input className="input" value={form.meetingPoint} onChange={(e) => set('meetingPoint', e.target.value)} placeholder="e.g. Mirissa harbour, blue gate" />
          </Field>
        )}
      </Section>

      <Section title="Price" intro="What travellers pay in the app when they book. You get it, minus the commission, after the booking takes place.">
        <div className="grid grid-cols-2 gap-3">
          <Field label="How guests pay" hint={PRICING_HINT[form.pricingMode]}>
            <select className="input" value={form.pricingMode} onChange={(e) => set('pricingMode', e.target.value as PricingMode)}>
              <option value="free">Free for guests</option>
              <option value="per_person">Per person</option>
              <option value="per_booking">Per booking</option>
              {isStay && <option value="per_night">Per night</option>}
            </select>
          </Field>
          {form.pricingMode !== 'free' && (
            <Field label="Price (LKR)" hint={form.pricingMode === 'per_person' ? 'For one person.' : form.pricingMode === 'per_night' ? 'For one night.' : 'For the whole booking.'}>
              <input className="input" inputMode="decimal" value={form.price} onChange={(e) => set('price', e.target.value)} placeholder="4,500" />
            </Field>
          )}
        </div>
        <Field label="Price note (optional)" hint="A few words shown next to the price, e.g. “includes breakfast” or “kids under 5 free”.">
          <input className="input" value={form.priceLabel} onChange={(e) => set('priceLabel', e.target.value)} />
        </Field>
        {form.pricingMode !== 'free' && (
          <div className="grid grid-cols-2 gap-3">
            <Field label="Full refund if they cancel at least" hint={`${form.freeCancelHours} hours before it starts.`}>
              <input className="input" type="number" min={0} max={1440} value={form.freeCancelHours} onChange={(e) => set('freeCancelHours', Number(e.target.value))} />
            </Field>
            <Field label="Refund if they cancel later (%)" hint={form.lateCancelRefundPct === 0 ? 'Now: no refund for late cancellations.' : `Now: they get ${form.lateCancelRefundPct}% back.`}>
              <input className="input" type="number" min={0} max={100} value={form.lateCancelRefundPct} onChange={(e) => set('lateCancelRefundPct', Number(e.target.value))} />
            </Field>
          </div>
        )}
        {form.pricingMode === 'free' && form.type === 'table' && (
          <p className="text-[12px] text-muted font-semibold">Guests book for free. {BRAND_NAME} charges you a small fee for each guest you seat (scan or mark as seated); no-shows cost nothing.</p>
        )}
      </Section>

      <Section title={isStay ? 'Rooms' : 'How many people'} intro={isStay
        ? 'How many rooms like this you have, and how many guests fit in one.'
        : 'How many guests one booking can bring, and how many bookings you can take at the same time.'}>
        <div className="grid grid-cols-2 gap-3">
          {!isStay && (
            <Field label="Limit by" hint={form.capacityUnit === 'guests' ? 'Use this when space is shared, like a boat or a class.' : 'Use this when each group gets its own table, car or spot.'}>
              <select className="input" value={form.capacityUnit} onChange={(e) => set('capacityUnit', e.target.value as CapacityUnit)}>
                <option value="bookings">Number of bookings</option>
                <option value="guests">Number of people</option>
              </select>
            </Field>
          )}
          <Field
            label={isStay ? 'Rooms of this type' : form.capacityUnit === 'guests' ? 'People at the same time' : 'Bookings at the same time'}
            hint={isStay ? 'Each room can be booked once per night.'
              : form.capacityUnit === 'guests' ? `E.g. a boat with ${form.capacity} seats.` : `E.g. ${form.capacity} table${form.capacity === 1 ? '' : 's'} free at each time.`}>
            <input className="input" type="number" min={1} value={form.capacity} onChange={(e) => set('capacity', Number(e.target.value))} />
          </Field>
          {isStay ? (
            <Field label="Guests per room" hint="The most people one room sleeps.">
              <input className="input" type="number" min={1} value={form.guestsPerRoom} onChange={(e) => set('guestsPerRoom', Number(e.target.value))} />
            </Field>
          ) : (
            <>
              <Field label="Smallest group" hint="Fewest people in one booking.">
                <input className="input" type="number" min={1} value={form.partySizeMin} onChange={(e) => set('partySizeMin', Number(e.target.value))} />
              </Field>
              <Field label="Largest group" hint="Most people in one booking.">
                <input className="input" type="number" min={1} value={form.partySizeMax} onChange={(e) => set('partySizeMax', Number(e.target.value))} />
              </Field>
              <Field label="How long it lasts (minutes)" hint={`${durationText(form.durationMins)}. Booking times start this far apart.`}>
                <input className="input" type="number" min={5} step={5} value={form.durationMins} onChange={(e) => set('durationMins', Number(e.target.value))} />
              </Field>
            </>
          )}
        </div>
      </Section>

      {!isStay && (
        <Section title="When" intro={form.scheduling === 'occurrences'
          ? 'Guests can only book the dates and times you add.'
          : 'Tick the days you take bookings and the hours. Booking times are made inside these hours, one after another, each as long as the length above.'}>
          {!isEvent && (
            <div className="flex gap-2">
              {(['weekly', 'occurrences'] as Scheduling[]).map((sc) => (
                <button key={sc} type="button" onClick={() => set('scheduling', sc)}
                  className={`flex-1 rounded-xl border px-3 py-2 text-[13px] font-extrabold ${form.scheduling === sc ? 'border-accent bg-accent-tint text-accent' : 'border-line'}`}>
                  {sc === 'weekly' ? 'Same times every week' : 'Only on dates I choose'}
                </button>
              ))}
            </div>
          )}
          {form.scheduling === 'occurrences' ? (
            <p className="text-[12.5px] text-muted font-semibold">
              {form.id ? 'Add and manage dates with the “Dates” button in the list.' : 'After you create it, add the dates guests can book.'}
            </p>
          ) : (
            <>
              <div className="space-y-1.5">
                {WEEKDAYS.map((d) => {
                  const windows = form.windows[d.id] ?? [];
                  return (
                    <div key={d.id} className="flex items-start gap-2">
                      <label className="w-16 pt-2 flex items-center gap-1.5 text-[13px] font-extrabold">
                        <input type="checkbox" checked={windows.length > 0}
                          onChange={(e) => set('windows', { ...form.windows, [d.id]: e.target.checked ? [{ start: '09:00', end: '17:00' }] : [] })} />
                        {d.label}
                      </label>
                      <div className="flex-1 space-y-1">
                        {windows.length === 0 && <p className="pt-2 text-[12.5px] text-muted font-semibold">No bookings</p>}
                        {windows.map((w, i) => (
                          <div key={i} className="flex items-center gap-1.5">
                            <input className="input !py-1.5 w-28" type="time" value={w.start} onChange={(e) => setWindow(d.id, i, 'start', e.target.value)} />
                            <span className="text-muted">–</span>
                            <input className="input !py-1.5 w-28" type="time" value={w.end} onChange={(e) => setWindow(d.id, i, 'end', e.target.value)} />
                            {i > 0 && (
                              <button type="button" className="text-muted hover:text-rose-600" title="Remove"
                                onClick={() => set('windows', { ...form.windows, [d.id]: windows.filter((_, j) => j !== i) })}><X size={15} /></button>
                            )}
                            {i === windows.length - 1 && (
                              <button type="button" className="text-[12px] font-extrabold text-accent"
                                title="Add a second set of hours, e.g. lunch and dinner"
                                onClick={() => set('windows', { ...form.windows, [d.id]: [...windows, { start: '18:00', end: '22:00' }] })}>+ more hours</button>
                            )}
                          </div>
                        ))}
                      </div>
                    </div>
                  );
                })}
              </div>
              <Field label="Days off" hint="Holidays or one-off closures. Nobody can book these dates.">
                <div className="flex gap-2">
                  <input className="input" type="date" min={colomboToday()} value={newBlackout} onChange={(e) => setNewBlackout(e.target.value)} />
                  <button type="button" className="btn btn-secondary" disabled={!newBlackout}
                    onClick={() => { if (!form.blackoutDates.includes(newBlackout)) set('blackoutDates', [...form.blackoutDates, newBlackout].sort()); setNewBlackout(''); }}>
                    Add
                  </button>
                </div>
              </Field>
              {form.blackoutDates.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {form.blackoutDates.map((d) => (
                    <span key={d} className="inline-flex items-center gap-1 rounded-full bg-sand px-2.5 py-1 text-[12px] font-extrabold">
                      {d}
                      <button type="button" onClick={() => set('blackoutDates', form.blackoutDates.filter((x) => x !== d))} aria-label={`Remove ${d}`}><X size={12} /></button>
                    </span>
                  ))}
                </div>
              )}
            </>
          )}
        </Section>
      )}
    </Drawer>
  );
}

/** Dated occurrences of a service: add dates, change capacity, call a date off. */
function OccurrencesDrawer({ service, onClose }: { service: BookableService; onClose: () => void }) {
  const qc = useQueryClient();
  const [confirm, confirmDialog] = useConfirm();
  const [start, setStart] = useState('');
  const [capacity, setCapacity] = useState('');
  const [error, setError] = useState<string | null>(null);
  const key = ['vendor-occurrences', service.id];
  const { data: occurrences = [], isLoading } = useQuery<ServiceOccurrence[]>({
    queryKey: key,
    queryFn: () => api.get<ServiceOccurrence[]>(`/vendor/services/${service.id}/occurrences`),
  });
  const upcoming = useMemo(() => occurrences.filter((o) => new Date(o.endAt) > new Date()), [occurrences]);

  const add = useMutation({
    mutationFn: () => api.post(`/vendor/services/${service.id}/occurrences`, {
      startAt: colomboLocalToISO(start), capacity: capacity ? Number(capacity) : undefined,
    }),
    onSuccess: () => { setStart(''); setCapacity(''); qc.invalidateQueries({ queryKey: key }); },
    onError: (e) => setError(errorMessage(e, 'Couldn’t add the date. Please try again.')),
  });
  const cancel = useMutation({
    mutationFn: (id: string) => api.post<{ bookingsCancelled: number; bookingsFailed?: number }>(`/vendor/occurrences/${id}/cancel`),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  });

  const onCancel = async (o: ServiceOccurrence) => {
    const booked = (o.capacity ?? service.capacity) - (o.remaining ?? 0);
    const ok = await confirm({
      title: 'Call off this date?',
      body: booked > 0
        ? `Everyone booked on ${formatLocalDateTime(o.startAt)} is cancelled and gets a full refund, and we email them.`
        : `${formatLocalDateTime(o.startAt)} will no longer be bookable.`,
      confirmLabel: 'Call it off', tone: 'danger',
    });
    if (ok) cancel.mutate(o.id);
  };

  return (
    <Drawer open onClose={onClose} title={`Dates · ${service.name}`} subtitle="Times are Sri Lankan time." width={520}>
      {confirmDialog}
      <div className="rounded-xl border border-line p-3 mb-4">
        <div className="grid grid-cols-[1fr_110px_auto] gap-2 items-end">
          <Field label="Starts">
            <input className="input" type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} />
          </Field>
          <Field label="Places">
            <input className="input" type="number" min={1} placeholder={String(service.capacity)} value={capacity} onChange={(e) => setCapacity(e.target.value)} />
          </Field>
          <button className="btn btn-accent" disabled={!start || add.isPending} onClick={() => { setError(null); add.mutate(); }}>Add</button>
        </div>
        <p className="text-[11.5px] text-muted font-semibold mt-1.5">Lasts {service.durationMins ?? 120} minutes. Leave places empty to use the usual {service.capacity}.</p>
        {error && <p className="text-[12.5px] text-rose-600 font-bold mt-1">{error}</p>}
      </div>
      <DataTable
        loading={isLoading}
        rows={upcoming}
        rowKey={(o) => o.id}
        empty={<EmptyState title="No dates yet" body="Add the first date above." />}
        columns={[
          { key: 'when', header: 'When', render: (o) => <span className="font-bold">{formatLocalDateTime(o.startAt)}</span> },
          { key: 'left', header: 'Left', render: (o) => o.status === 'scheduled' ? `${o.remaining ?? 0} / ${o.capacity ?? service.capacity}` : '—' },
          { key: 'status', header: '', render: (o) => <StatusPill status={o.status} /> },
          {
            key: 'actions', header: '', align: 'right',
            render: (o) => o.status === 'scheduled' ? (
              <button className="btn btn-secondary !px-2.5 !py-1.5 text-[12.5px] text-rose-600" onClick={() => onCancel(o)}>Call off</button>
            ) : null,
          },
        ]}
      />
    </Drawer>
  );
}
