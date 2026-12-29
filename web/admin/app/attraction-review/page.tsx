'use client';

// Attraction review: visit details Gemini proposed for attractions, parks,
// museums and other visitor spots (best time, visit length, entry price,
// what they're good for, best months). Nothing reaches the app until a
// proposal is approved here; approving writes it into the spot, where it
// can still be edited on the Spots page. Reads GET
// /admin/attraction-proposals; "Ask Gemini" queues one import run
// (POST /admin/attraction-import, at most 25 spots).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Sparkles, X } from 'lucide-react';
import Link from 'next/link';
import { useState } from 'react';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { visitSummary, type PlaceVisit } from '../../components/visit-details';
import { api } from '../../lib/api';
import { StackTable, errorMessage } from '@spotto/shared';

interface Proposal {
  id: number;
  placeId: string;
  placeName: string;
  categoryId?: string;
  town?: string;
  region?: string;
  proposal: PlaceVisit;
  current?: PlaceVisit;
  createdAt: string;
}

export default function AttractionReviewPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canReview = hasAdminPerm(me, 'spots.edit');
  const canImport = hasAdminPerm(me, 'settings.edit');
  const [note, setNote] = useState('');

  const { data, isLoading, isError } = useQuery<{ proposals: Proposal[]; total: number }>({
    queryKey: ['admin-visit-proposals'],
    queryFn: () => api.get('/admin/attraction-proposals?status=pending&limit=100'),
  });
  const rows = data?.proposals ?? [];
  const refresh = () => qc.invalidateQueries({ queryKey: ['admin-visit-proposals'] });

  const review = useMutation({
    mutationFn: ({ ids, approve }: { ids: number[]; approve: boolean }) =>
      api.post<{ approved?: number; rejected?: number }>(`/admin/attraction-proposals/${approve ? 'approve' : 'reject'}`, { ids }),
    onSuccess: (r) => {
      setNote(r.approved != null ? `Approved ${r.approved}.` : `Rejected ${r.rejected ?? 0}.`);
      refresh();
      qc.invalidateQueries({ queryKey: ['admin-places'] });
    },
  });
  const runImport = useMutation({
    mutationFn: () => api.post<{ queued: boolean; alreadyRunning?: boolean; limit?: number }>('/admin/attraction-import', {}),
    onSuccess: (r) => setNote(r.queued
      ? `Asking Gemini about up to ${r.limit} spots. New proposals show up here in a few minutes.`
      : 'An import is already running.'),
  });

  return (
    <Shell>
      <div className="flex items-center justify-between gap-3 mb-3">
        <p className="text-muted font-semibold text-[13.5px]">
          {data ? `${data.total} ${data.total === 1 ? 'proposal' : 'proposals'} waiting for review` : ' '}
        </p>
        <div className="flex gap-2">
          {canReview && rows.length > 1 && (
            <button className="btn py-1.5 px-3 text-[12px] flex items-center gap-1.5" disabled={review.isPending}
              onClick={() => review.mutate({ ids: rows.map((r) => r.id), approve: true })}>
              <Check size={13} /> Approve all {rows.length} shown
            </button>
          )}
          {canImport && (
            <button className="btn btn-primary py-1.5 px-3 text-[12px] flex items-center gap-1.5" disabled={runImport.isPending}
              onClick={() => runImport.mutate()}>
              <Sparkles size={13} /> Ask Gemini about more spots
            </button>
          )}
        </div>
      </div>
      {note && <p className="text-[12.5px] font-semibold mb-3">{note}</p>}
      {(review.isError || runImport.isError) && (
        <InlineErrorBanner message={errorMessage(review.error ?? runImport.error, 'That didn’t work. Please try again.')} />
      )}
      {isError && <InlineErrorBanner message="Couldn't load proposals. Try again." />}

      <StackTable className="panel overflow-x-auto">
        <table className="w-full text-[13px]">
          <thead>
            <tr className="text-left border-b border-line">
              <th className="px-4 py-2.5 font-bold text-muted">Spot</th>
              <th className="px-4 py-2.5 font-bold text-muted">Proposed visit details</th>
              <th className="px-4 py-2.5" />
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} className="border-b border-line last:border-0 align-top">
                <td className="px-4 py-3">
                  <Link href={`/spots?spot=${encodeURIComponent(r.placeId)}`} className="font-bold underline">{r.placeName}</Link>
                  <p className="text-[12px] text-muted font-semibold">{[r.categoryId, r.town || r.region].filter(Boolean).join(' · ')}</p>
                </td>
                <td className="px-4 py-3">
                  {visitSummary(r.proposal) || '—'}
                  {r.current && <p className="text-[11.5px] text-muted font-semibold mt-1">Replaces: {visitSummary(r.current)}</p>}
                </td>
                <td className="px-4 py-3 text-right whitespace-nowrap">
                  {canReview && (
                    <div className="flex gap-1.5 justify-end">
                      <button className="btn !py-1 flex items-center gap-1" disabled={review.isPending} onClick={() => review.mutate({ ids: [r.id], approve: true })}>
                        <Check size={12} /> Approve
                      </button>
                      <button className="btn !py-1 flex items-center gap-1" disabled={review.isPending} onClick={() => review.mutate({ ids: [r.id], approve: false })}>
                        <X size={12} /> Reject
                      </button>
                    </div>
                  )}
                </td>
              </tr>
            ))}
            {isLoading && <tr><td colSpan={3} className="px-4 py-8 text-center text-muted font-semibold">Loading…</td></tr>}
            {!isLoading && rows.length === 0 && (
              <tr><td colSpan={3} className="px-4 py-8 text-center text-muted font-semibold">Nothing to review.</td></tr>
            )}
          </tbody>
        </table>
      </StackTable>
    </Shell>
  );
}
