'use client';

// Field team check before go-live (spec section 6, V10): staff visit the
// business or call it on video, tick each fact the vendor claimed as
// verified or not, approve photos, and confirm spend per person against
// the menu. Going live still uses the Approve button on the vendor pane;
// this tab only records the check. Only verified facts are used as hard
// filters in matching.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, Circle, Loader2, RotateCcw, ShieldCheck, Video, Footprints, XCircle } from 'lucide-react';
import { useEffect, useState } from 'react';

import {
  formatCurrency, resolveMediaUrl, timeAgo, type FieldCheckMethod, type VendorFieldCheck,
  type VendorFieldCheckFact, type VendorFieldCheckUpdate,
} from '@spotto/shared';
import { api } from '../lib/api';

export const FIELD_VERIFY_PERM = 'queue.verify_facts';

const fieldCheckKey = (vendorId: string) => ['admin-vendor-field-check', vendorId];

export function useFieldCheck(vendorId: string) {
  return useQuery<VendorFieldCheck>({
    queryKey: fieldCheckKey(vendorId),
    queryFn: () => api.get<VendorFieldCheck>(`/admin/vendors/${vendorId}/field-verification`),
  });
}

/** Small pill for the vendor header: is the field check complete? */
export function FieldCheckPill({ vendorId }: { vendorId: string }) {
  const { data } = useFieldCheck(vendorId);
  if (!data) return null;
  const done = data.complete;
  return (
    <span className="text-[10.5px] font-bold uppercase rounded-full px-2 py-0.5 flex items-center gap-1"
      title={done ? 'Field check complete' : 'Field check not complete'}
      style={done
        ? { background: 'rgba(22,163,74,0.14)', color: '#15803d' }
        : { background: 'rgba(246,184,30,0.16)', color: '#a97b00' }}>
      <ShieldCheck size={11} /> {done ? 'Field-checked' : 'Not field-checked'}
    </span>
  );
}

// Budget tiers from spend per person (spec section 3).
function spendTier(lkr: number): string {
  if (lkr < 1500) return 'Budget';
  if (lkr <= 4000) return 'Mid-range';
  if (lkr <= 9000) return 'Premium';
  return 'Luxury';
}

const GROUP_TITLES: Record<VendorFieldCheckFact['group'], string> = {
  facts: 'Facts',
  amenities: 'Amenities',
  checklist: 'Vendor self-check',
};

export function FieldVerificationTab({ vendorId, canEdit }: { vendorId: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const { data, isLoading, isError } = useFieldCheck(vendorId);
  const [notes, setNotes] = useState('');
  const [spend, setSpend] = useState('');
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!data) return;
    setNotes(data.check.notes ?? '');
    setSpend(data.check.confirmedSpendLkr ? String(data.check.confirmedSpendLkr) : '');
    // Only reset the inputs when another vendor or a fresh save loads.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [vendorId, data?.check.updatedAt]);

  const onDone = (next: VendorFieldCheck) => {
    setError(null);
    qc.setQueryData(fieldCheckKey(vendorId), next);
    qc.invalidateQueries({ queryKey: ['admin-vendors'] });
  };
  const onFail = (e: unknown) => setError(e instanceof Error ? e.message : 'Could not save. Try again.');

  const update = useMutation({
    mutationFn: (body: VendorFieldCheckUpdate) =>
      api.patch<VendorFieldCheck>(`/admin/vendors/${vendorId}/field-verification`, body),
    onSuccess: onDone,
    onError: onFail,
  });
  const complete = useMutation({
    mutationFn: () => api.post<VendorFieldCheck>(`/admin/vendors/${vendorId}/field-verification/complete`),
    onSuccess: onDone,
    onError: onFail,
  });
  const reopen = useMutation({
    mutationFn: () => api.post<VendorFieldCheck>(`/admin/vendors/${vendorId}/field-verification/reopen`),
    onSuccess: onDone,
    onError: onFail,
  });

  if (isLoading) return <p className="px-4 py-8 text-center text-muted font-semibold text-[13px]">Loading field check…</p>;
  if (isError || !data) return <p className="px-4 py-8 text-center text-coral font-semibold text-[13px]">Could not load the field check.</p>;

  const busy = update.isPending || complete.isPending || reopen.isPending;
  const disabled = !canEdit || busy;
  const { check } = data;
  const spendNum = Number(spend);
  const spendValid = spend !== '' && Number.isInteger(spendNum) && spendNum > 0;
  const groups = (['facts', 'amenities', 'checklist'] as const)
    .map((g) => ({ g, facts: data.facts.filter((f) => f.group === g) }))
    .filter((x) => x.facts.length > 0);
  const verifiedCount = data.facts.filter((f) => f.status === 'verified').length;

  const setMethod = (m: FieldCheckMethod) => update.mutate({ method: m });

  return (
    <div className="space-y-4">
      {data.complete ? (
        <div className="rounded-xl p-4 flex items-start gap-3" style={{ background: 'rgba(22,163,74,0.08)', border: '1px solid rgba(22,163,74,0.3)' }}>
          <CheckCircle2 size={18} style={{ color: '#15803d' }} className="shrink-0 mt-0.5" />
          <div className="mr-auto">
            <p className="font-bold text-[13.5px]" style={{ color: '#15803d' }}>Field check complete</p>
            <p className="text-[12.5px] text-muted font-semibold">
              {check.completedBy ? `By ${check.completedBy}` : ''}{check.completedAt ? ` · ${timeAgo(check.completedAt)}` : ''}
              {' · '}{verifiedCount} of {data.facts.length} facts verified.
              {' '}To put the business live, use Approve below.
            </p>
          </div>
          {canEdit && (
            <button className="btn !py-1.5 flex items-center gap-1.5 text-[12.5px] shrink-0" disabled={busy}
              onClick={() => reopen.mutate()}>
              <RotateCcw size={13} /> Reopen check
            </button>
          )}
        </div>
      ) : (
        <div className="rounded-xl p-4" style={{ background: 'rgba(246,184,30,0.08)', border: '1px solid rgba(246,184,30,0.35)' }}>
          <p className="font-bold text-[13.5px]" style={{ color: '#a97b00' }}>Field check not complete</p>
          {data.missing.length > 0 && (
            <ul className="mt-1.5 space-y-0.5 list-disc pl-5">
              {data.missing.map((m) => <li key={m} className="text-[12.5px] font-semibold">{m}</li>)}
            </ul>
          )}
        </div>
      )}

      {!canEdit && (
        <p className="text-[12px] text-muted font-semibold">
          You can see this check but not change it. Recording a field check needs the &quot;Field-verify vendor facts&quot; permission.
        </p>
      )}
      {error && <p className="text-[12.5px] font-bold text-coral" role="alert">{error}</p>}

      <Section title="How was it checked?">
        <div className="flex gap-2">
          {([['visit', 'Visit', Footprints], ['video_call', 'Video call', Video]] as const).map(([m, label, Icon]) => (
            <button key={m} className={`btn !py-1.5 flex items-center gap-1.5 text-[12.5px] ${check.method === m ? 'btn-primary' : ''}`}
              aria-pressed={check.method === m} disabled={disabled} onClick={() => setMethod(m)}>
              <Icon size={13} /> {label}
            </button>
          ))}
        </div>
      </Section>

      <Section title={`Facts (${verifiedCount} of ${data.facts.length} verified)`}>
        {data.facts.length === 0 && (
          <p className="text-[12.5px] text-muted font-semibold">This business hasn&apos;t listed any facts yet.</p>
        )}
        <p className="text-[12px] text-muted font-semibold mb-2">
          Only verified facts are used to filter places. Facts that aren&apos;t verified still show on the business page.
        </p>
        {groups.map(({ g, facts }) => (
          <div key={g} className="mb-3">
            <p className="text-[11px] font-bold text-muted uppercase mb-1">{GROUP_TITLES[g]}</p>
            <ul className="divide-y" style={{ borderColor: 'var(--line)' }}>
              {facts.map((f) => (
                <li key={f.id} className="flex items-center gap-3 py-1.5">
                  {f.status === 'verified' ? <CheckCircle2 size={15} style={{ color: '#15803d' }} />
                    : f.status === 'not_verified' ? <XCircle size={15} style={{ color: '#e11d48' }} />
                      : <Circle size={15} className="text-muted" />}
                  <div className="mr-auto min-w-0">
                    <p className="text-[13px] font-semibold truncate">{f.label}</p>
                    {f.verifiedBy && (
                      <p className="text-[11px] text-muted font-semibold">
                        {f.status === 'verified' ? 'Verified' : 'Marked not true'} by {f.verifiedBy}{f.verifiedAt ? ` · ${timeAgo(f.verifiedAt)}` : ''}
                      </p>
                    )}
                  </div>
                  <button className={`btn !py-1 text-[12px] ${f.status === 'verified' ? 'btn-primary' : ''}`}
                    aria-pressed={f.status === 'verified'} disabled={disabled}
                    onClick={() => update.mutate({ facts: { [f.id]: true } })}>
                    Verified
                  </button>
                  <button className={`btn !py-1 text-[12px] ${f.status === 'not_verified' ? 'btn-danger' : ''}`}
                    aria-pressed={f.status === 'not_verified'} disabled={disabled}
                    onClick={() => update.mutate({ facts: { [f.id]: false } })}>
                    Not true
                  </button>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </Section>

      <Section title="Photos">
        {data.photos.length === 0 && (
          <p className="text-[12.5px] text-muted font-semibold">No cover or gallery photos uploaded yet.</p>
        )}
        <div className="flex flex-wrap gap-3">
          {data.photos.map((p) => (
            <div key={p.id} className="w-28">
              <div className="relative w-28 h-28 rounded-lg overflow-hidden"
                style={{ border: `2px solid ${p.status === 'approved' ? '#16a34a' : p.status === 'rejected' ? '#e11d48' : 'var(--line)'}` }}>
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img src={resolveMediaUrl(p.thumbUrl || p.url)} alt={p.role === 'cover' ? 'Cover photo' : 'Gallery photo'}
                  className="w-full h-full object-cover" />
                {p.role === 'cover' && <span className="absolute left-1 bottom-1 text-[9px] font-bold px-1 rounded bg-black/50 text-white">Cover</span>}
              </div>
              <div className="flex gap-1 mt-1">
                <button className={`btn !py-0.5 !px-1.5 text-[11px] flex-1 ${p.status === 'approved' ? 'btn-primary' : ''}`}
                  aria-pressed={p.status === 'approved'} disabled={disabled}
                  onClick={() => update.mutate({ photos: { [p.id]: true } })}>
                  Approve
                </button>
                <button className={`btn !py-0.5 !px-1.5 text-[11px] flex-1 ${p.status === 'rejected' ? 'btn-danger' : ''}`}
                  aria-pressed={p.status === 'rejected'} disabled={disabled}
                  onClick={() => update.mutate({ photos: { [p.id]: false } })}>
                  Reject
                </button>
              </div>
            </div>
          ))}
        </div>
      </Section>

      <Section title="Spend per person">
        <p className="text-[12.5px] text-muted font-semibold mb-2">
          Vendor says: {data.vendorSpend.spendPerPerson ? formatCurrency(data.vendorSpend.spendPerPerson) : data.vendorSpend.priceRange || 'nothing yet'}.
          {' '}Check it against the menu (food plus one drink).
        </p>
        <div className="flex items-end gap-2">
          <label className="block">
            <span className="text-[11px] font-bold text-muted uppercase block mb-1">Confirmed spend (LKR)</span>
            <input className="input w-40" inputMode="numeric" value={spend} disabled={!canEdit}
              onChange={(e) => setSpend(e.target.value.replace(/[^0-9]/g, ''))} placeholder="e.g. 2500" />
          </label>
          <button className="btn !py-1.5 text-[12.5px]" disabled={disabled || !spendValid || spendNum === check.confirmedSpendLkr}
            onClick={() => update.mutate({ confirmedSpendLkr: spendNum })}>
            Confirm spend
          </button>
          {spendValid && <span className="text-[12px] text-muted font-semibold pb-2">{spendTier(spendNum)}</span>}
        </div>
        {check.spendConfirmedBy && (
          <p className="text-[11px] text-muted font-semibold mt-1">
            Confirmed by {check.spendConfirmedBy}{check.spendConfirmedAt ? ` · ${timeAgo(check.spendConfirmedAt)}` : ''}
          </p>
        )}
      </Section>

      <Section title="Notes">
        <textarea className="input w-full min-h-[80px]" maxLength={2000} value={notes} disabled={!canEdit}
          onChange={(e) => setNotes(e.target.value)} placeholder="What you saw, who you spoke to, anything to follow up." />
        <button className="btn !py-1.5 text-[12.5px] mt-2" disabled={disabled || notes === (check.notes ?? '')}
          onClick={() => update.mutate({ notes })}>
          Save notes
        </button>
      </Section>

      {canEdit && !data.complete && (
        <div className="flex items-center gap-3">
          <button className="btn btn-primary py-2.5 flex items-center gap-2" disabled={busy || data.missing.length > 0}
            onClick={() => complete.mutate()}>
            {complete.isPending ? <Loader2 size={15} className="animate-spin" /> : <ShieldCheck size={15} />}
            Mark field check complete
          </button>
          <p className="text-[12px] text-muted font-semibold">This doesn&apos;t put the business live. Use Approve for that.</p>
        </div>
      )}
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="rounded-xl p-4" style={{ background: 'var(--bg)', border: '1px solid var(--line)' }}>
      <p className="text-[11.5px] font-bold text-muted uppercase mb-2">{title}</p>
      {children}
    </div>
  );
}
