'use client';

// Vendor tiers on the admin vendor screens. Every vendor is in one tier (a
// package from the Package Builder: small cafe, mid-range, upper range by
// default), which sets what it pays and its plan limits. Admins pick it when
// approving and change it later; each change is kept with when and who.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { History } from 'lucide-react';

import {
  formatCurrency, timeAgo, useConfirm,
  type AdminVendorTier, type AdminVendorTiers, type Vendor, type VendorTierChange, errorMessage,
} from '@spotto/shared';
import { api } from '../lib/api';
import { InlineErrorBanner } from './route-status';

export function useVendorTiers() {
  return useQuery<AdminVendorTiers>({
    queryKey: ['admin-vendor-tiers'],
    queryFn: () => api.get<AdminVendorTiers>('/admin/vendor-tiers'),
  });
}

/** The tier's name, or its slug while the list loads (or for an old slug). */
export function tierName(tiers: AdminVendorTier[] | undefined, slug: string): string {
  return tiers?.find((t) => t.slug === slug)?.name ?? slug;
}

/** "Mid-range · Rs. 6,000/mo" for a select option. */
export function tierLabel(t: AdminVendorTier): string {
  return t.monthlyPrice > 0 ? `${t.name} · ${formatCurrency(t.monthlyPrice, t.currency)}/mo` : t.name;
}

const selectStyle = { background: 'var(--bg)', border: '1px solid var(--line)' } as const;

/** A plain select of the tiers. */
export function TierSelect({ value, onChange, tiers, disabled, label, allLabel }: {
  value: string;
  onChange: (slug: string) => void;
  tiers: AdminVendorTier[];
  disabled?: boolean;
  label: string;
  /** Adds an "all tiers" option (value '') for filters. */
  allLabel?: string;
}) {
  return (
    <select aria-label={label} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}
      className="rounded-lg px-2.5 py-1.5 text-[13px] font-semibold outline-none" style={selectStyle}>
      {allLabel !== undefined && <option value="">{allLabel}</option>}
      {tiers.map((t) => <option key={t.slug} value={t.slug}>{allLabel !== undefined ? t.name : tierLabel(t)}</option>)}
    </select>
  );
}

function invalidateTiers(qc: ReturnType<typeof useQueryClient>, vendorIds: string[]) {
  qc.invalidateQueries({ queryKey: ['admin-vendors'] });
  qc.invalidateQueries({ queryKey: ['admin-vendor-tiers'] });
  for (const id of vendorIds) {
    qc.invalidateQueries({ queryKey: ['admin-vendor-tier-history', id] });
    qc.invalidateQueries({ queryKey: ['admin-vendor-stats', id] });
    qc.invalidateQueries({ queryKey: ['admin-vendor-audit', id] });
  }
}

/** The vendor's tier on its detail pane: a select that saves on change
 *  (after asking why), or the tier's name for admins who can't edit. */
export function VendorTierControl({ vendor, canEdit }: { vendor: Vendor; canEdit: boolean }) {
  const qc = useQueryClient();
  const { data } = useVendorTiers();
  const [confirm, dialog] = useConfirm();
  const save = useMutation({
    mutationFn: ({ tier, reason }: { tier: string; reason: string }) =>
      api.put(`/admin/vendors/${vendor.id}/tier`, { tier, reason }),
    onSuccess: () => invalidateTiers(qc, [vendor.id]),
  });
  const tiers = data?.tiers ?? [];
  if (!canEdit || tiers.length === 0) {
    return (
      <span className="text-[10.5px] font-bold uppercase rounded-full px-2 py-0.5" style={selectStyle}>
        {tierName(tiers, vendor.tier)}
      </span>
    );
  }
  return (
    <>
      <TierSelect
        label="Tier"
        value={vendor.tier}
        tiers={tiers}
        disabled={save.isPending}
        onChange={async (tier) => {
          if (tier === vendor.tier) return;
          const reason = await confirm({
            title: `Move ${vendor.name} to ${tierName(tiers, tier)}?`,
            body: 'The tier sets what the business pays and its plan limits. The change is saved with your name and the date.',
            reasonLabel: 'Why? (kept in the tier history)',
            confirmLabel: 'Change tier',
          });
          if (typeof reason !== 'string') return;
          save.mutate({ tier, reason });
        }}
      />
      {save.isError && <span className="text-[11.5px] font-semibold" style={{ color: '#e11d48' }}>{errorMessage(save.error)}</span>}
      {dialog}
    </>
  );
}

/** Moves the selected vendors to one tier. */
export function BulkTierBar({ ids, onDone }: { ids: string[]; onDone: () => void }) {
  const qc = useQueryClient();
  const { data } = useVendorTiers();
  const [confirm, dialog] = useConfirm();
  const tiers = data?.tiers ?? [];
  const move = useMutation({
    mutationFn: ({ tier, reason }: { tier: string; reason: string }) =>
      api.post<{ moved: number; unchanged: number; missing: string[] }>('/admin/vendors/tier', { vendorIds: ids, tier, reason }),
    onSuccess: () => {
      invalidateTiers(qc, ids);
      onDone();
    },
  });
  if (ids.length === 0 || tiers.length === 0) return null;
  return (
    <div className="panel px-4 py-2.5 mb-4 flex items-center gap-3 flex-wrap">
      <p className="font-bold text-[13px]">{ids.length} selected</p>
      <TierSelect
        label="Move selected vendors to tier"
        value=""
        allLabel="Move to tier…"
        tiers={tiers}
        disabled={move.isPending}
        onChange={async (tier) => {
          if (!tier) return;
          const reason = await confirm({
            title: `Move ${ids.length} ${ids.length === 1 ? 'vendor' : 'vendors'} to ${tierName(tiers, tier)}?`,
            body: 'Each change is saved in that vendor’s tier history with your name and the date.',
            reasonLabel: 'Why? (kept in the tier history)',
            confirmLabel: 'Move',
          });
          if (typeof reason !== 'string') return;
          move.mutate({ tier, reason });
        }}
      />
      <button className="btn !py-1 text-[12.5px]" onClick={onDone} disabled={move.isPending}>Clear</button>
      {move.isError && <span className="text-[12px] font-semibold" style={{ color: '#e11d48' }}>{errorMessage(move.error)}</span>}
      {dialog}
    </div>
  );
}

const SOURCE_LABEL: Record<VendorTierChange['source'], string> = {
  approval: 'on approval',
  admin: 'changed',
  bulk: 'bulk move',
  backfill: 'set automatically',
};

/** The vendor's tier changes, newest first, for the History tab. */
export function TierHistory({ vendorId }: { vendorId: string }) {
  const { data: tiers } = useVendorTiers();
  const { data: changes = [], isError, isLoading } = useQuery<VendorTierChange[]>({
    queryKey: ['admin-vendor-tier-history', vendorId],
    queryFn: () => api.get<VendorTierChange[]>(`/admin/vendors/${vendorId}/tier-history`),
  });
  if (isError) return <InlineErrorBanner message="Couldn't load the tier history." />;
  if (isLoading) return null;
  return (
    <div className="mb-4">
      <p className="text-[11.5px] font-bold text-muted uppercase tracking-wide mb-2">Tier history</p>
      {changes.length === 0 ? (
        <p className="text-[12.5px] text-muted font-semibold">No tier changes yet.</p>
      ) : (
        <div className="space-y-2">
          {changes.map((c) => (
            <div key={c.id} className="flex items-start gap-3 rounded-xl px-3.5 py-2.5" style={selectStyle}>
              <History size={14} className="mt-0.5 shrink-0 text-muted" />
              <div className="min-w-0 flex-1">
                <p className="font-bold text-[13px]">
                  {c.fromTier ? `${tierName(tiers?.tiers, c.fromTier)} → ` : ''}{tierName(tiers?.tiers, c.toTier)}
                  <span className="text-muted font-semibold"> · {SOURCE_LABEL[c.source] ?? c.source}</span>
                </p>
                <p className="text-[11.5px] text-muted font-semibold">
                  {c.changedByName || c.changedByEmail || 'System'} · {new Date(c.createdAt).toLocaleString('en-GB')} ({timeAgo(c.createdAt)})
                  {c.reason ? ` · ${c.reason}` : ''}
                </p>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
