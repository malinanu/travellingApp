'use client';

// Internal alerts on the Background jobs page (BG15). Reads
// GET /admin/system/alerts: each alert (failing jobs, outbox, webhook
// spikes, payout runs, stale FX, SMS/WhatsApp failures, reel cookies) with
// whether it's on and what it last found and sent, and the two channels
// (email to the ops recipients, Telegram to the ops chat). Admins with
// jobs.alerts switch each alert or channel on or off (PUT
// /admin/system/alerts/{key}) and send a test alert (POST .../test).
// Recipients, the Telegram bot and thresholds are OPS_ALERT_* env vars.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Send } from 'lucide-react';

import { api } from '../../../lib/api';
import { errorMessage } from '@spotto/shared';

type AlertView = {
  key: string; label: string; about: string; enabled: boolean; active: boolean;
  detail?: string; since?: string; lastSentAt?: string; lastError?: string;
};
type ChannelView = { key: string; label: string; enabled: boolean; configured: boolean; detail: string; recipients?: string[] };
type AlertsView = { alerts: AlertView[]; channels: ChannelView[]; repeat: string };
type TestResult = { ok: boolean; error?: string; results: { channel: string; ok: boolean; detail: string }[] };

function ago(iso?: string) {
  if (!iso) return '';
  const a = Math.abs((Date.now() - new Date(iso).getTime()) / 1000);
  const t = a < 90 ? `${Math.round(a)}s` : a < 5400 ? `${Math.round(a / 60)}m` : a < 172800 ? `${Math.round(a / 3600)}h` : `${Math.round(a / 86400)}d`;
  return `${t} ago`;
}

export default function AlertsSection({ canManage }: { canManage: boolean }) {
  const qc = useQueryClient();
  const [note, setNote] = useState('');
  const { data } = useQuery<AlertsView>({
    queryKey: ['admin-ops-alerts'],
    queryFn: () => api.get<AlertsView>('/admin/system/alerts'),
    refetchInterval: 60_000,
  });
  const toggle = useMutation({
    mutationFn: ({ key, enabled }: { key: string; enabled: boolean }) =>
      api.put<AlertsView>(`/admin/system/alerts/${encodeURIComponent(key)}`, { enabled }),
    onSuccess: (v) => { setNote(''); qc.setQueryData(['admin-ops-alerts'], v); },
    onError: (e) => setNote(errorMessage(e, 'Could not save. Please try again.')),
  });
  const test = useMutation({
    mutationFn: () => api.post<TestResult>('/admin/system/alerts/test', {}),
    onSuccess: (r) => setNote(r.ok
      ? `Test sent: ${r.results.map((x) => `${x.channel.replace('channel.', '')} ${x.ok ? x.detail : `failed (${x.detail})`}`).join('; ')}.`
      : `Test not sent: ${r.error ?? 'no channel took it'}.`),
    onError: (e) => setNote(errorMessage(e, 'Could not send the test. Please try again.')),
  });

  const anyChannel = data?.channels.some((c) => c.enabled && c.configured) ?? false;

  return (
    <div className="panel overflow-x-auto mb-5">
      <div className="flex items-center justify-between px-4 py-3 border-b border-line">
        <p className="font-bold">Alerts</p>
        {canManage && (
          <button className="btn !py-1 flex items-center gap-1" disabled={test.isPending || !anyChannel}
            title={anyChannel ? 'Send a test alert on every channel that is on' : 'Turn on a channel that is set up first'}
            onClick={() => test.mutate()}>
            <Send size={12} /> Send test
          </button>
        )}
      </div>
      <div className="px-4 py-3 border-b border-line text-[13px] space-y-1.5">
        {data?.channels.map((c) => (
          <label key={c.key} className="flex items-start gap-2">
            <input type="checkbox" className="mt-0.5" checked={c.enabled} disabled={!canManage || toggle.isPending}
              aria-label={`Send alerts by ${c.label}`}
              onChange={(e) => toggle.mutate({ key: c.key, enabled: e.target.checked })} />
            <span>
              <span className="font-bold">{c.label}</span>
              <span className="text-muted" style={!c.configured ? { color: '#d97706' } : undefined}> · {c.detail}</span>
              {c.recipients && c.recipients.length > 0 && <span className="text-muted"> ({c.recipients.join(', ')})</span>}
            </span>
          </label>
        ))}
        {data && !anyChannel && (
          <p style={{ color: '#e11d48' }}>No channel is on and set up, so alerts reach nobody.</p>
        )}
        {data && <p className="text-[11.5px] text-muted">A lasting problem is sent again every {data.repeat}; a cleared one sends nothing.</p>}
        {note && <p className="text-[12.5px]">{note}</p>}
      </div>
      <table className="w-full text-[13px]">
        <tbody>
          {data?.alerts.map((a) => (
            <tr key={a.key} className="border-b border-line last:border-0 align-top">
              <td className="px-4 py-2.5 w-[36px]">
                <input type="checkbox" checked={a.enabled} disabled={!canManage || toggle.isPending}
                  aria-label={`${a.label} alert`}
                  onChange={(e) => toggle.mutate({ key: a.key, enabled: e.target.checked })} />
              </td>
              <td className="px-4 py-2.5">
                <p className="font-bold">{a.label}</p>
                <p className="text-[12px] text-muted">{a.about}</p>
              </td>
              <td className="px-4 py-2.5 max-w-[420px]">
                {a.active ? (
                  <>
                    <p className="font-bold text-[12px] uppercase" style={{ color: '#e11d48' }}>Firing{a.since ? ` since ${ago(a.since)}` : ''}</p>
                    {a.detail && <p className="text-[12px] text-muted whitespace-pre-line">{a.detail}</p>}
                  </>
                ) : <p className="text-muted">{a.enabled ? 'All clear' : 'Off'}</p>}
                {a.lastSentAt && <p className="text-[11.5px] text-muted">Last sent {ago(a.lastSentAt)}</p>}
                {a.lastError && <p className="text-[11.5px]" style={{ color: '#e11d48' }}>{a.lastError}</p>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
