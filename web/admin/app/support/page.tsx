'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { MessageSquare, Send } from 'lucide-react';
import { useState } from 'react';
import type { SupportTicket } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

const STATUSES = ['open', 'answered', 'closed'] as const;

export default function AdminSupportInboxPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canReply = hasAdminPerm(me, 'users.support_reply');
  const [status, setStatus] = useState<string>('open');
  const [replies, setReplies] = useState<Record<string, string>>({});

  const { data: tickets = [], isLoading } = useQuery<SupportTicket[]>({
    queryKey: ['admin-support', status],
    queryFn: () => api.get<SupportTicket[]>(`/admin/support?status=${status}`),
  });

  const sendReply = useMutation({
    mutationFn: ({ id, reply }: { id: string; reply: string }) =>
      api.post(`/admin/support/${id}/reply`, { reply }),
    onSuccess: (_d, vars) => {
      setReplies((prev) => ({ ...prev, [vars.id]: '' }));
      qc.invalidateQueries({ queryKey: ['admin-support'] });
    },
  });

  return (
    <Shell>
      <div className="p-6 md:p-8 max-w-6xl mx-auto w-full space-y-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h1 className="text-2xl font-bold text-[color:var(--ink)] flex items-center gap-2">
              <MessageSquare className="h-6 w-6 text-[var(--accent)]" /> Support inbox
            </h1>
            <p className="text-sm text-[var(--muted)] mt-1">
              Vendor questions and help requests. Replies email the vendor automatically.
            </p>
          </div>
          <div className="flex gap-2">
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

        {me && !canReply && (
          <p className="text-xs text-[var(--muted)]">
            You can read tickets but not answer them. A super-admin can grant &ldquo;Answer support tickets&rdquo; in Access control.
          </p>
        )}

        <div className="panel divide-y divide-[var(--line)]">
          {isLoading && <p className="p-6 text-sm text-[var(--muted)]">Loading tickets…</p>}
          {!isLoading && tickets.length === 0 && (
            <p className="p-6 text-sm text-[var(--muted)]">No {status} tickets right now.</p>
          )}
          {tickets.map((t) => (
            <div key={t.id} className="p-5 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h3 className="font-bold text-[15px] text-[color:var(--ink)]">{t.subject}</h3>
                  <p className="text-xs text-[var(--muted)]">
                    {t.vendorName || 'Vendor'} {t.userEmail ? `(${t.userEmail})` : ''} · {new Date(t.createdAt).toLocaleString()}
                  </p>
                </div>
                <span className="px-2.5 py-0.5 rounded-full text-xs font-bold uppercase bg-black/10">{t.status}</span>
              </div>
              <p className="text-sm text-[color:var(--ink)] whitespace-pre-wrap">{t.message}</p>
              {t.adminReply && (
                <div className="rounded-lg bg-black/[0.04] p-3 text-sm">
                  <span className="text-xs font-bold text-[var(--muted)] block mb-1">Admin reply</span>
                  {t.adminReply}
                </div>
              )}
              {canReply && (
              <div className="flex gap-2 pt-1">
                <input
                  className="input flex-1 text-sm"
                  placeholder="Write a reply to email the vendor…"
                  value={replies[t.id] ?? ''}
                  onChange={(e) => setReplies({ ...replies, [t.id]: e.target.value })}
                />
                <button
                  disabled={sendReply.isPending || !(replies[t.id] ?? '').trim()}
                  onClick={() => sendReply.mutate({ id: t.id, reply: replies[t.id] ?? '' })}
                  className="btn px-4 py-2 text-xs font-bold bg-[var(--accent)] text-white rounded-lg flex items-center gap-1.5 disabled:opacity-50"
                >
                  <Send className="h-3.5 w-3.5" /> Reply
                </button>
              </div>
              )}
              {canReply && sendReply.isError && sendReply.variables?.id === t.id && (
                <p className="text-xs font-semibold text-red-600">
                  {sendReply.error instanceof Error ? sendReply.error.message : "Couldn't send the reply. Please try again."}
                </p>
              )}
            </div>
          ))}
        </div>
      </div>
    </Shell>
  );
}
