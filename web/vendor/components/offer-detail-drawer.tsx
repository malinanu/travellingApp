'use client';

// Offer detail — full-screen view of a single offer's real performance,
// shown when a vendor clicks an offer card (Offers page or Dashboard's
// Active offers section). Every number here is genuine: Claimed/Redeemed
// are computed from real claims, Views from real traveller impressions
// (see server's syncVendorPlace / claims.offer_id), and the activity feed
// is that offer's actual claim/redemption history — not placeholders.

import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  ArrowLeft, Calendar, Check, Eye, Percent, PowerOff, RotateCcw, Ticket, Trash2, X, Zap, LucideIcon,
} from 'lucide-react';

import { Donut } from '@spotto/charts';
import { timeAgo, useConfirm, type Claim, type Offer, type OfferStatus, type VendorDealNumbers } from '@spotto/shared';
import { api } from '../lib/api';
import { LoadError } from './load-error';
import { StatusPill, TYPE_ICON, couponsLeftLabel } from '../lib/offer-ui';

const STYLE_DOT: Record<string, string> = {
  'Digital Nomad': '#0b6f86',
  'Surf Traveler': '#f0682f',
  Luxury: '#c98a00',
  Backpacker: '#5a5f9e',
};

const TONE: Record<'teal' | 'sun' | 'green', { bg: string; fg: string }> = {
  teal: { bg: '#d6efec', fg: '#0b6f86' },
  sun: { bg: '#fbeec4', fg: '#c98a00' },
  green: { bg: '#e7f6ec', fg: '#16a34a' },
};

function StatTile({ icon: Icon, tone, label, value }: {
  icon: LucideIcon; tone: 'teal' | 'sun' | 'green'; label: string; value: string | number;
}) {
  const t = TONE[tone];
  return (
    <div className="card p-4 flex items-center gap-3">
      <span className="w-10 h-10 rounded-xl flex items-center justify-center shrink-0" style={{ background: t.bg, color: t.fg }}>
        <Icon size={18} />
      </span>
      <div className="min-w-0">
        <p className="text-[22px] font-extrabold leading-tight" style={{ fontVariantNumeric: 'tabular-nums' }}>{value}</p>
        <p className="text-[12px] text-muted font-semibold leading-snug">{label}</p>
      </div>
    </div>
  );
}

/** "2026-12" -> "Dec 2026". */
function monthLabel(m: string) {
  const [y, mo] = m.split('-').map(Number);
  return new Date(y, mo - 1, 1).toLocaleDateString('en-US', { month: 'short', year: 'numeric' });
}

function initial(name: string) {
  return name.trim()[0]?.toUpperCase() ?? '?';
}

export default function OfferDetailDrawer({
  offer, onClose, onSetStatus, onDelete,
}: {
  offer: Offer | null;
  onClose: () => void;
  onSetStatus?: (status: OfferStatus) => void;
  onDelete?: () => void;
}) {
  const { data: claims = [], isLoading: claimsLoading, isError: claimsError, refetch: refetchClaims, isFetching: claimsFetching } = useQuery<Claim[]>({
    queryKey: ['offer-claims', offer?.id],
    queryFn: () => api.get<Claim[]>(`/vendor/offers/${offer!.id}/claims`),
    enabled: !!offer,
  });
  // Deals 5/8: this deal's numbers by month (one request for all deals).
  const { data: dealNumbers } = useQuery<VendorDealNumbers>({
    queryKey: ['deal-numbers'],
    queryFn: () => api.get<VendorDealNumbers>('/vendor/deal-numbers?months=6'),
    enabled: !!offer,
  });
  const [confirm, confirmDialog] = useConfirm();

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [onClose]);

  if (!offer) return null;
  const byMonth = [...(dealNumbers?.deals.find((d) => d.offerId === offer.id)?.months ?? [])].reverse();
  const Icon: LucideIcon = TYPE_ICON[offer.type] ?? Percent;
  const redemptionRate = offer.claimed > 0 ? Math.round((offer.redeemed / offer.claimed) * 100) : 0;
  const accent = offer.status === 'ending' ? '#f0682f' : '#0b6f86';

  return (
    <div className="fixed inset-0 z-50 bg-cream flex flex-col">
      {confirmDialog}
      <header className="bg-white border-b border-line shrink-0">
        <div className="max-w-5xl mx-auto px-4 sm:px-6 py-3 flex items-center justify-between gap-2">
          <button onClick={onClose}
            className="flex items-center gap-1.5 text-[13px] font-extrabold text-muted hover:text-ink transition-colors -ml-2 px-2 py-1.5 rounded-lg hover:bg-sand">
            <ArrowLeft size={16} /> Back
          </button>
          <div className="flex items-center gap-2">
            {(onSetStatus || onDelete) && (
              <>
                {onSetStatus && offer.status === 'draft' && (
                  <button onClick={() => onSetStatus('live')} aria-label="Publish"
                    className="btn btn-secondary px-3 py-1.5 text-[12.5px] font-extrabold">
                    <Zap size={13} /> <span className="hidden sm:inline">Publish</span>
                  </button>
                )}
                {onSetStatus && (offer.status === 'live' || offer.status === 'ending') && (
                  <button onClick={() => onSetStatus('ended')} aria-label="Close offer"
                    className="btn btn-secondary px-3 py-1.5 text-[12.5px] font-extrabold text-[#d9534f] hover:text-[#c9302c]">
                    <PowerOff size={13} /> <span className="hidden sm:inline">Close offer</span>
                  </button>
                )}
                {onSetStatus && offer.status === 'ended' && (
                  <button onClick={() => onSetStatus('live')} aria-label="Reopen offer"
                    className="btn btn-secondary px-3 py-1.5 text-[12.5px] font-extrabold text-accent">
                    <RotateCcw size={13} /> <span className="hidden sm:inline">Reopen offer</span>
                  </button>
                )}
                {onDelete && (
                  <button
                    onClick={async () => {
                      const ok = await confirm({
                        title: `Delete “${offer.title}”?`,
                        body: 'Travellers stop seeing it and its stats are removed. This can’t be undone.',
                        confirmLabel: 'Delete offer',
                        tone: 'danger',
                      });
                      if (ok) onDelete();
                    }}
                    aria-label="Delete"
                    className="btn btn-danger-outline px-3 py-1.5 text-[12.5px] font-extrabold">
                    <Trash2 size={13} /> <span className="hidden sm:inline">Delete</span>
                  </button>
                )}
              </>
            )}
            <button
              onClick={onClose}
              title="Close (Esc)"
              className="p-1.5 rounded-lg text-muted hover:text-ink hover:bg-sand transition-colors ml-1"
              aria-label="Close drawer"
            >
              <X size={20} />
            </button>
          </div>
        </div>
      </header>

      <div className="flex-1 overflow-y-auto">
        <div className="max-w-5xl mx-auto px-4 sm:px-6 py-6 sm:py-8">
          <div className="flex items-start gap-4 mb-8">
            <span className="w-12 h-12 rounded-2xl bg-accent-tint text-accent flex items-center justify-center shrink-0">
              <Icon size={22} />
            </span>
            <div className="min-w-0">
              <h1 className="font-display font-extrabold text-[26px] leading-tight">{offer.title}</h1>
              <div className="flex items-center gap-2 mt-1.5 flex-wrap">
                <span className="text-[12px] font-extrabold rounded-full px-2.5 py-1 bg-sand">{offer.value}</span>
                <StatusPill status={offer.status} />
              </div>
            </div>
          </div>

          <div className="grid lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)] gap-5 mb-8">
            <div className="card p-6 flex items-center gap-6">
              <div className="relative shrink-0">
                <Donut value={offer.claimed} max={offer.limit || 1} accent={accent} size={128} stroke={12} />
                <div className="absolute inset-0 flex flex-col items-center justify-center">
                  <span className="text-[26px] font-extrabold leading-none" style={{ fontVariantNumeric: 'tabular-nums' }}>{offer.claimed}</span>
                  <span className="text-[11px] text-muted font-bold mt-0.5">claimed</span>
                </div>
              </div>
              <div className="min-w-0">
                <p className="font-extrabold text-[15px]">
                  {couponsLeftLabel(offer)}
                </p>
                <p className="text-[12.5px] text-muted font-semibold mt-1 leading-relaxed">
                  {offer.limit > 0
                    ? `${offer.limitPer === 'day' ? `${offer.limit} free coupons a day` : `${offer.limit} free coupons in total`}. Unused coupons expire at the end of the deal's hours and go back to the deal.`
                    : 'This offer has no coupon cap — every eligible traveler can claim it.'}
                </p>
                <p className="text-[12.5px] text-muted font-semibold mt-3 flex items-center gap-1.5">
                  <Calendar size={12} />
                  {offer.status === 'draft' ? 'Schedule set on publish' : `${offer.start} → ${offer.end}`}
                </p>
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
              <StatTile icon={Ticket} tone="teal" label="Total redemptions" value={offer.redeemed} />
              <StatTile icon={Eye} tone="sun" label="Views" value={offer.views} />
              <StatTile icon={Check} tone="green" label="Redemption rate" value={`${redemptionRate}%`} />
            </div>
          </div>

          {byMonth.length > 0 && (
            <div className="card p-6 mb-5">
              <h2 className="font-extrabold text-[15px]">By month</h2>
              <p className="text-[12px] text-muted font-semibold mt-0.5 mb-3">
                Kept apart: a claim isn&rsquo;t a visit, and only staff scans count as visits.
              </p>
              <div className="overflow-x-auto">
                <table className="w-full text-[13px]" style={{ fontVariantNumeric: 'tabular-nums' }}>
                  <thead>
                    <tr className="text-left text-[11.5px] text-muted font-bold">
                      <th className="py-1.5 pr-3 font-bold">Month</th>
                      <th className="py-1.5 px-3 font-bold text-right">Claimed</th>
                      <th className="py-1.5 px-3 font-bold text-right">Customer says used</th>
                      <th className="py-1.5 pl-3 font-bold text-right">Scanned by staff</th>
                    </tr>
                  </thead>
                  <tbody>
                    {byMonth.map((m) => (
                      <tr key={m.month} className="border-t border-line">
                        <td className="py-2 pr-3 font-semibold">{monthLabel(m.month)}</td>
                        <td className="py-2 px-3 text-right">{m.claimed}</td>
                        <td className="py-2 px-3 text-right">{m.customerConfirmed}</td>
                        <td className="py-2 pl-3 text-right font-extrabold">{m.staffScanned}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          <div className="card p-6">
            <div className="flex items-center justify-between mb-4">
              <h2 className="font-extrabold text-[15px]">Recent activity</h2>
              {claims.length > 0 && <span className="text-[12px] text-muted font-semibold">{claims.length} total</span>}
            </div>

            {claimsLoading ? (
              <p className="text-[13px] text-muted font-semibold py-12 text-center">Loading activity…</p>
            ) : claimsError && claims.length === 0 ? (
              <LoadError what="this offer’s activity" onRetry={() => refetchClaims()} retrying={claimsFetching} />
            ) : claims.length === 0 ? (
              <div className="flex flex-col items-center text-center py-12">
                <span className="w-11 h-11 rounded-full bg-sand text-muted flex items-center justify-center mb-3">
                  <Ticket size={19} />
                </span>
                <p className="font-bold text-[14px]">No claims yet</p>
                <p className="text-[12.5px] text-muted font-semibold mt-1 max-w-xs">
                  Activity shows up here the moment a traveler claims or redeems this offer.
                </p>
              </div>
            ) : (
              <div>
                {claims.map((c, i) => {
                  const dotColor = c.travellerStyle ? STYLE_DOT[c.travellerStyle] ?? '#6c8582' : null;
                  const redeemed = c.status === 'redeemed';
                  const expired = c.status === 'expired';
                  return (
                    <div key={c.id} className={`flex items-center gap-3 py-3 ${i ? 'border-t border-line' : ''}`}>
                      <span className="w-9 h-9 rounded-full bg-sand text-ink flex items-center justify-center text-[12px] font-extrabold shrink-0">
                        {initial(c.travellerName || 'T')}
                      </span>
                      <div className="min-w-0 flex-1">
                        <p className="font-bold text-[13.5px] truncate">
                          {c.travellerName || 'Traveller'}{c.travellerCountry ? ` (${c.travellerCountry})` : ''}
                        </p>
                        {dotColor && (
                          <p className="text-[11px] font-bold mt-0.5 flex items-center gap-1" style={{ color: dotColor }}>
                            <span className="w-1.5 h-1.5 rounded-full" style={{ background: dotColor }} /> {c.travellerStyle}
                          </p>
                        )}
                      </div>
                      <div className="text-right shrink-0">
                        <span className={`text-[11px] font-extrabold uppercase rounded-full px-2 py-0.5 ${
                          redeemed ? 'bg-[#e7f6ec] text-[#16803c]' : 'bg-sand text-muted'
                        }`}>
                          {redeemed ? 'Redeemed' : expired ? 'Expired' : 'Claimed'}
                        </span>
                        <p className="text-[11px] text-muted font-semibold mt-1">
                          {timeAgo(redeemed ? c.redeemedAt : c.claimedAt)}
                        </p>
                        {c.confirmedByCustomer != null && (
                          <p className="text-[11px] text-muted font-semibold mt-0.5">
                            {c.confirmedByCustomer ? 'Customer says used' : 'Customer says not used'}
                          </p>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
