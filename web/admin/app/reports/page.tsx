'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Flag, CheckCircle2, XCircle, Trash2, UserX } from 'lucide-react';
import Link from 'next/link';
import { useState } from 'react';
import { useConfirm, type ContentReport } from '@spotto/shared';
import { InlineErrorBanner } from '../../components/route-status';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

const STATUSES = ['open', 'resolved', 'dismissed'] as const;

// Who wrote the reported review or uploaded the reported photo, so a
// moderator can suspend or ban them from the user's page.
type ReportWithAuthor = ContentReport & { authorId?: string; authorName?: string; authorStatus?: 'active' | 'suspended' | 'banned' };

export default function ReportsQueuePage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  // Same permissions as POST /admin/reports/{id}/action.
  const canAct = hasAdminPerm(me, ['vendors.moderate_reviews', 'content.unpublish']);
  const [status, setStatus] = useState<string>('open');
  const [notes, setNotes] = useState<Record<string, string>>({});
  const [confirm, dialog] = useConfirm();

  const { data: reports = [], isLoading, isError, refetch } = useQuery<ReportWithAuthor[]>({
    queryKey: ['admin-reports', status],
    queryFn: () => api.get<ReportWithAuthor[]>(`/admin/reports?status=${status}`),
  });

  const act = useMutation({
    mutationFn: ({ id, action, note }: { id: string; action: 'resolve' | 'dismiss' | 'takedown'; note: string }) =>
      api.post(`/admin/reports/${id}/action`, { action, note }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['admin-reports'] }),
  });

  return (
    <Shell>
      {dialog}
      <div className="md:p-8 max-w-6xl mx-auto w-full space-y-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h1 className="text-2xl font-bold text-[color:var(--ink)] flex items-center gap-2">
              <Flag className="h-6 w-6 text-[var(--accent)]" /> User reports queue
            </h1>
            <p className="text-sm text-[var(--muted)] mt-1">
              Traveller-submitted reports for places, reviews, and photos.
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            {STATUSES.map((s) => (
              <button
                key={s}
                onClick={() => setStatus(s)}
                className={`px-3.5 py-1.5 rounded-lg text-xs font-bold capitalize border transition-colors ${
                  status === s
                    ? 'bg-[var(--accent)] text-white border-[var(--accent)]'
                    : 'border-[var(--line)] text-[var(--muted)] hover:text-[color:var(--ink)]'
                }`}
              >
                {s}
              </button>
            ))}
          </div>
        </div>

        {act.isError && (
          <InlineErrorBanner className="" message={`Couldn't save that action: ${act.error instanceof Error ? act.error.message : 'please try again.'}`} />
        )}

        {isError ? <InlineErrorBanner className="" message="Couldn't load reports." onRetry={() => refetch()} /> : (
        <div className="panel divide-y divide-[var(--line)]">
          {isLoading && <p className="p-6 text-sm text-[var(--muted)]">Loading reports…</p>}
          {!isLoading && reports.length === 0 && (
            <p className="p-6 text-sm text-[var(--muted)]">No {status} reports right now.</p>
          )}
          {reports.map((rep) => (
            <div key={rep.id} className="p-5 flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="px-2 py-0.5 rounded bg-black/10 text-xs font-bold uppercase">{rep.targetType}</span>
                  <span className="text-sm font-bold text-[color:var(--ink)]">{rep.reason.replace(/_/g, ' ')}</span>
                  <span className="text-xs text-[var(--muted)]">· target {rep.targetId}</span>
                </div>
                <span className="text-xs text-[var(--muted)]">
                  {rep.reporterName || rep.reporterId} · {new Date(rep.createdAt).toLocaleString()}
                </span>
              </div>
              {rep.details && <p className="text-sm text-[color:var(--ink)]">{rep.details}</p>}
              {rep.authorId && (
                <p className="text-xs text-[var(--muted)] flex flex-wrap items-center gap-2">
                  {rep.targetType === 'photo' ? 'Uploaded by' : 'Written by'} {rep.authorName || rep.authorId}
                  {rep.authorStatus && rep.authorStatus !== 'active' && (
                    <span className="px-1.5 py-0.5 rounded bg-rose-600/10 text-rose-600 font-bold uppercase text-[10px]">{rep.authorStatus}</span>
                  )}
                  <Link href={`/users?user=${encodeURIComponent(rep.authorId)}`}
                    className="font-bold text-[var(--accent)] flex items-center gap-1 hover:underline">
                    <UserX className="h-3.5 w-3.5" /> Suspend or ban author
                  </Link>
                </p>
              )}
              {rep.status === 'open' && canAct ? (
                <div className="flex flex-wrap items-center gap-2 pt-1">
                  <input
                    className="input flex-1 min-w-[200px] text-xs"
                    placeholder="Resolution note (optional)…"
                    value={notes[rep.id] ?? ''}
                    onChange={(e) => setNotes({ ...notes, [rep.id]: e.target.value })}
                  />
                  <button
                    disabled={act.isPending}
                    onClick={() => act.mutate({ id: rep.id, action: 'resolve', note: notes[rep.id] ?? '' })}
                    className="btn px-3 py-1.5 text-xs font-bold bg-emerald-600 text-white rounded-lg flex items-center gap-1"
                  >
                    <CheckCircle2 className="h-3.5 w-3.5" /> Resolve
                  </button>
                  <button
                    disabled={act.isPending}
                    onClick={() => act.mutate({ id: rep.id, action: 'dismiss', note: notes[rep.id] ?? '' })}
                    className="btn px-3 py-1.5 text-xs font-bold border border-[var(--line)] rounded-lg flex items-center gap-1"
                  >
                    <XCircle className="h-3.5 w-3.5" /> Dismiss
                  </button>
                  <button
                    disabled={act.isPending}
                    onClick={async () => {
                      const ok = await confirm({
                        title: `Take down this ${rep.targetType}?`,
                        body: rep.targetType === 'place'
                          ? 'The vendor who runs this place is rejected and drops out of discovery.'
                          : `The ${rep.targetType} is deleted. This can't be undone.`,
                        confirmLabel: 'Take down',
                        tone: 'danger',
                      });
                      if (ok) act.mutate({ id: rep.id, action: 'takedown', note: notes[rep.id] ?? '' });
                    }}
                    className="btn px-3 py-1.5 text-xs font-bold bg-rose-600 text-white rounded-lg flex items-center gap-1"
                  >
                    <Trash2 className="h-3.5 w-3.5" /> Take down
                  </button>
                </div>
              ) : (
                rep.resolutionNote && (
                  <p className="text-xs text-[var(--muted)]">Note: {rep.resolutionNote}</p>
                )
              )}
            </div>
          ))}
        </div>
        )}
      </div>
    </Shell>
  );
}
