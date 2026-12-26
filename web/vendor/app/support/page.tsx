'use client';
import { BRAND_NAME } from '@spotto/shared';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { HelpCircle, Send } from 'lucide-react';
import { useState } from 'react';
import type { SupportTicket } from '@spotto/shared';
import { LoadError } from '../../components/load-error';
import Shell from '../../components/shell';
import VendorFaq from '../../components/vendor-faq';
import { api } from '../../lib/api';

export default function VendorSupportPage() {
  const qc = useQueryClient();
  const [subject, setSubject] = useState('');
  const [message, setMessage] = useState('');
  const [sent, setSent] = useState(false);

  const { data: tickets = [], isLoading, isError, refetch, isFetching } = useQuery<SupportTicket[]>({
    queryKey: ['vendor-support'],
    queryFn: () => api.get<SupportTicket[]>('/vendor/support'),
  });

  const submit = useMutation({
    mutationFn: () => api.post('/vendor/support', { subject, message }),
    onSuccess: () => {
      setSubject('');
      setMessage('');
      setSent(true);
      qc.invalidateQueries({ queryKey: ['vendor-support'] });
    },
  });

  return (
    <Shell>
      <div className="max-w-3xl space-y-6">
        <div>
          <h1 className="font-display font-extrabold text-[26px] flex items-center gap-2">
            <HelpCircle className="text-accent" size={24} /> Help &amp; Contact {BRAND_NAME}
          </h1>
          <p className="text-[14px] text-muted font-semibold mt-1">
            Ask a question about your listing, payouts, or offers. We&rsquo;ll reply here and by email.
          </p>
        </div>

        <VendorFaq />

        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (subject.trim() && message.trim()) submit.mutate();
          }}
          className="card p-6 space-y-4"
        >
          <label className="block">
            <span className="block text-[12.5px] font-extrabold mb-1 text-muted">Subject</span>
            <input
              className="input"
              maxLength={160}
              placeholder="e.g. Question about weekly payout schedule"
              value={subject}
              onChange={(e) => {
                setSubject(e.target.value);
                setSent(false);
              }}
              required
            />
          </label>
          <label className="block">
            <span className="block text-[12.5px] font-extrabold mb-1 text-muted">Message</span>
            <textarea
              className="input min-h-[110px]"
              maxLength={2000}
              placeholder="Share the details so our team can help quickly…"
              value={message}
              onChange={(e) => {
                setMessage(e.target.value);
                setSent(false);
              }}
              required
            />
          </label>
          {sent && <p className="text-[13px] font-bold text-[#16a34a]">Ticket sent! Our team will reply soon.</p>}
          {submit.isError && (
            <p className="text-[13px] font-bold text-rose-600" role="alert">
              Couldn&apos;t send your question: {submit.error instanceof Error ? submit.error.message : 'please try again.'}
            </p>
          )}
          <button
            type="submit"
            disabled={submit.isPending || !subject.trim() || !message.trim()}
            className="btn-accent px-5 py-2.5 rounded-xl font-extrabold text-[14px] inline-flex items-center gap-2 disabled:opacity-50"
          >
            <Send size={15} /> {submit.isPending ? 'Sending…' : 'Send question'}
          </button>
        </form>

        <div className="card p-6 space-y-3">
          <h2 className="font-extrabold text-[16px]">Your tickets</h2>
          {isLoading && <p className="text-[13px] text-muted">Loading…</p>}
          {isError && tickets.length === 0 && (
            <LoadError what="your tickets" onRetry={() => refetch()} retrying={isFetching} />
          )}
          {!isLoading && !isError && tickets.length === 0 && (
            <p className="text-[13px] text-muted font-semibold">No support tickets yet.</p>
          )}
          {tickets.map((t) => (
            <div key={t.id} className="border-t border-line pt-3 space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <span className="font-bold text-[14px]">{t.subject}</span>
                <span className="rounded-full px-2.5 py-0.5 text-[11px] font-extrabold uppercase bg-sand">{t.status}</span>
              </div>
              <p className="text-[13px] text-ink-soft whitespace-pre-wrap">{t.message}</p>
              {t.adminReply && (
                <div className="rounded-xl bg-accent-tint/60 p-3 text-[13px]">
                  <span className="font-extrabold text-accent block text-[11.5px] mb-0.5">{BRAND_NAME} reply</span>
                  {t.adminReply}
                </div>
              )}
            </div>
          ))}
        </div>
      </div>
    </Shell>
  );
}
