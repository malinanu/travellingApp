'use client';

import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import type { AdminMessageProviderStat, AdminMessageSend, AdminMessagingHealth } from '@spotto/shared';
import { api } from '../lib/api';

const providerNames: Record<string, string> = { textlk: 'text.lk', twilio: 'Twilio', meta: 'WhatsApp (Meta)', log: 'Logged only' };
const providerName = (p: string) => providerNames[p] ?? (p || 'Unknown');
const channelName = (c: string) => (c === 'whatsapp' ? 'WhatsApp' : 'SMS');

function rate(s?: AdminMessageProviderStat) {
  if (!s || s.total === 0) return '–';
  return `${Math.round((s.failed / s.total) * 100)}% (${s.failed}/${s.total})`;
}

/**
 * Code and message delivery health (BG16): the text.lk balance, the failure
 * rate per provider, and the latest sends. Codes themselves are never
 * stored; numbers show their last four digits.
 */
export default function MessagingHealth({ health }: { health: AdminMessagingHealth }) {
  const b = health.textlkBalance;
  const key = (s: AdminMessageProviderStat) => `${s.provider}|${s.channel}`;
  const week = new Map(health.last7d.map((s) => [key(s), s]));
  const day = new Map(health.last24h.map((s) => [key(s), s]));
  const rows = health.last7d.map(key).concat(health.last24h.map(key).filter((k) => !week.has(k)));

  return (
    <div className="mt-6 border-t border-black/10 pt-5">
      <h3 className="text-sm font-semibold text-[color:var(--ink)] mb-3">Delivery health</h3>
      <div className="rounded-xl bg-black/[0.04] px-3 py-2 text-sm mb-4">
        <div className="text-[var(--muted)] text-xs">text.lk balance</div>
        {!b ? (
          <div className="text-[var(--muted)]">Not checked yet (scheduled task textlk_balance).</div>
        ) : (
          <div className={b.state === 'ok' ? 'font-semibold text-emerald-500' : b.state === 'not_configured' ? 'font-semibold text-[var(--muted)]' : 'font-semibold text-amber-500'}>
            {b.state === 'ok' || b.state === 'low' ? b.balanceText : b.state === 'not_configured' ? 'Not set up' : 'Couldn’t read it'}
            {b.state === 'low' && ' (low)'}
            <span className="block text-xs font-normal text-[var(--muted)]">
              {b.detail} · checked {new Date(b.checkedAt).toLocaleString()}
            </span>
          </div>
        )}
      </div>

      {rows.length === 0 ? (
        <p className="text-xs text-[var(--muted)]">No sends in the last 7 days.</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-xs text-[var(--muted)]">
                <th className="py-1 pr-3 font-medium">Provider</th>
                <th className="py-1 pr-3 font-medium">Failed, 24 hours</th>
                <th className="py-1 pr-3 font-medium">Failed, 7 days</th>
                <th className="py-1 font-medium">Last error</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((k) => {
                const w = week.get(k) ?? day.get(k)!;
                return (
                  <tr key={k} className="border-t border-black/5 align-top">
                    <td className="py-1.5 pr-3 whitespace-nowrap">{providerName(w.provider)} · {channelName(w.channel)}</td>
                    <td className="py-1.5 pr-3 whitespace-nowrap">{rate(day.get(k))}</td>
                    <td className="py-1.5 pr-3 whitespace-nowrap">{rate(week.get(k))}</td>
                    <td className="py-1.5 text-xs text-[var(--muted)] break-words">{w.lastError || '–'}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <SendLog />
    </div>
  );
}

function SendLog() {
  const [status, setStatus] = useState<'' | 'failed'>('failed');
  const { data, isLoading } = useQuery<{ sends: AdminMessageSend[] }>({
    queryKey: ['admin-message-sends', status],
    queryFn: () => api.get(`/admin/settings/messaging/sends?limit=25${status ? `&status=${status}` : ''}`),
    refetchInterval: 60000,
  });
  const sends = data?.sends ?? [];
  return (
    <div className="mt-5">
      <div className="flex items-center justify-between gap-3 mb-2">
        <h3 className="text-sm font-semibold text-[color:var(--ink)]">Latest sends</h3>
        <select aria-label="Which sends to show" className="input w-auto" value={status}
          onChange={(e) => setStatus(e.target.value as '' | 'failed')}>
          <option value="failed">Failed only</option>
          <option value="">All</option>
        </select>
      </div>
      {isLoading ? (
        <p className="text-xs text-[var(--muted)]">Loading…</p>
      ) : sends.length === 0 ? (
        <p className="text-xs text-[var(--muted)]">{status === 'failed' ? 'No failed sends in the last 30 days.' : 'No sends in the last 30 days.'}</p>
      ) : (
        <ul className="divide-y divide-black/5 text-sm">
          {sends.map((s) => (
            <li key={s.id} className="py-1.5">
              <div className="flex flex-wrap gap-x-3">
                <span className="text-[var(--muted)] text-xs whitespace-nowrap">{new Date(s.createdAt).toLocaleString()}</span>
                <span>{providerName(s.provider)} · {channelName(s.channel)}</span>
                <span className="text-[var(--muted)]">{s.phone}</span>
                <span className={s.status === 'failed' ? 'font-semibold text-rose-400' : 'text-emerald-500'}>{s.status}</span>
                <span className="text-xs text-[var(--muted)]">{s.kind.replace(/_/g, ' ')}</span>
              </div>
              {s.error && <div className="text-xs text-[var(--muted)] break-words">{s.error}</div>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
