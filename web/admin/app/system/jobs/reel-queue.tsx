'use client';

// Saved-link (reel) extraction queue on the Background jobs page. Reads
// GET /admin/system/reels: links by status with the traveller-facing error,
// the technical reason, tries, video size and processing time; the
// Instagram cookie check (scheduled task reel_cookie_check); and the daily
// link limit. Managers can retry a link now, give up on a queued or running
// one (travellers who saved it get the "couldn't read" push), and change
// the daily limit (empty goes back to INSPIRATION_DAILY_LIMIT).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { RotateCcw, XCircle } from 'lucide-react';

import { useConfirm, errorMessage } from '@spotto/shared';
import { api } from '../../../lib/api';

type ReelItem = {
  url: string; platform: string; status: string; attempts: number; error: string; errorDetail: string;
  createdAt: string; updatedAt: string; nextAttemptAt: string;
  videoBytes: number; videoSecs: number; processingMs: number; places: number; savers: number;
};
type CookieHealth = { state: 'ok' | 'expiring' | 'dead' | 'not_configured'; detail: string; checkedAt: string; stateSince: string; sessionExpiresAt?: string };
type DailyLimit = { limit: number; default: number; max: number; overridden: boolean };
type ReelQueue = {
  status: string;
  counts: { status: string; count: number }[];
  items: ReelItem[];
  dailyLimit: DailyLimit;
  cookies: CookieHealth | null;
};

const STATUSES: { value: string; label: string }[] = [
  { value: 'failed', label: 'Failed' },
  { value: 'pending', label: 'Queued' },
  { value: 'processing', label: 'Working' },
  { value: 'partial', label: 'Caption only' },
  { value: 'done', label: 'Done' },
];

const COOKIE_TONE: Record<CookieHealth['state'], string> = {
  ok: '#16a34a', expiring: '#d97706', dead: '#e11d48', not_configured: '#64748b',
};
const COOKIE_LABEL: Record<CookieHealth['state'], string> = {
  ok: 'OK', expiring: 'Expiring', dead: 'Not working', not_configured: 'Not set up',
};

function ago(iso?: string) {
  if (!iso) return '—';
  const secs = (Date.now() - new Date(iso).getTime()) / 1000;
  const a = Math.abs(secs);
  const t = a < 90 ? `${Math.round(a)}s` : a < 5400 ? `${Math.round(a / 60)}m` : a < 172800 ? `${Math.round(a / 3600)}h` : `${Math.round(a / 86400)}d`;
  return secs >= 0 ? `${t} ago` : `in ${t}`;
}

function video(it: ReelItem) {
  if (!it.videoBytes && !it.videoSecs) return '—';
  const mb = it.videoBytes ? `${(it.videoBytes / 1048576).toFixed(1)} MB` : 'no download';
  return it.videoSecs ? `${mb} · ${Math.round(it.videoSecs)}s` : mb;
}

function took(ms: number) {
  if (!ms) return '—';
  return ms < 60000 ? `${(ms / 1000).toFixed(1)}s` : `${Math.round(ms / 60000)}m`;
}

function when(it: ReelItem) {
  if (it.status === 'pending') return new Date(it.nextAttemptAt).getTime() > Date.now() ? `retry ${ago(it.nextAttemptAt)}` : `queued ${ago(it.createdAt)}`;
  if (it.status === 'processing') return `started ${ago(it.updatedAt)}`;
  return ago(it.updatedAt);
}

// DailyLimitField edits the per-traveller daily link limit; saves on Enter
// or blur, empty clears the override.
function DailyLimitField({ d, onSaved }: { d: DailyLimit; onSaved: () => void }) {
  const [text, setText] = useState<string | null>(null);
  const [err, setErr] = useState('');
  const save = useMutation({
    mutationFn: (limit: number | null) => api.put('/admin/system/reels/daily-limit', { limit }),
    onSuccess: () => { setText(null); setErr(''); onSaved(); },
    onError: (e) => setErr(errorMessage(e, 'Could not save. Please try again.')),
  });
  const commit = () => {
    if (text === null) return;
    const t = text.trim();
    if (t === '') { save.mutate(null); return; }
    const n = Number(t);
    if (!Number.isInteger(n) || n < 1 || n > d.max) { setErr(`Use a whole number from 1 to ${d.max}`); return; }
    if (n === d.limit) { setText(null); setErr(''); return; }
    save.mutate(n === d.default ? null : n);
  };
  return (
    <span className="inline-flex items-center gap-2">
      <input
        aria-label="Daily link limit per traveller"
        className="input !py-0.5 !px-2 w-[64px] text-[12px] font-semibold border-line rounded"
        inputMode="numeric"
        value={text ?? String(d.limit)}
        disabled={save.isPending}
        title={`1 to ${d.max}; default ${d.default}. Clear it to go back to the default.`}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') commit();
          if (e.key === 'Escape') { setText(null); setErr(''); }
        }}
      />
      {d.overridden && !err && <span className="text-[11px] text-muted">default {d.default}</span>}
      {err && <span className="text-[11px]" style={{ color: '#e11d48' }}>{err}</span>}
    </span>
  );
}

export default function ReelQueueSection({ canManage }: { canManage: boolean }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [status, setStatus] = useState('failed');
  const [error, setError] = useState('');
  const { data } = useQuery<ReelQueue>({
    queryKey: ['admin-reels', status],
    queryFn: () => api.get<ReelQueue>(`/admin/system/reels?status=${status}`),
    refetchInterval: 30_000,
  });
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['admin-reels'] });
    qc.invalidateQueries({ queryKey: ['admin-jobs'] });
  };
  const act = useMutation({
    mutationFn: ({ url, action }: { url: string; action: 'retry' | 'fail' }) => api.post(`/admin/system/reels/${action}`, { url }),
    onSuccess: () => { setError(''); refresh(); },
    onError: (e) => setError(errorMessage(e, 'That didn’t work. Try again.')),
  });
  const count = (s: string) => data?.counts.find((c) => c.status === s)?.count ?? 0;
  const c = data?.cookies;

  return (
    <div className="panel overflow-x-auto mb-5">
      {dialog}
      <div className="flex items-center justify-between px-4 py-3 border-b border-line">
        <p className="font-bold">Saved-link (reel) queue</p>
        <select aria-label="Show links" className="input !py-1 !px-2 text-[12px] font-semibold border-line rounded w-auto"
          value={status} onChange={(e) => setStatus(e.target.value)}>
          {STATUSES.map((s) => <option key={s.value} value={s.value}>{s.label} ({count(s.value)})</option>)}
        </select>
      </div>
      <div className="px-4 py-3 border-b border-line text-[13px] space-y-1">
        <p>
          <span className="font-bold">Instagram cookies: </span>
          {c ? (
            <>
              <span className="font-bold" style={{ color: COOKIE_TONE[c.state] }}>{COOKIE_LABEL[c.state]}</span>
              <span className="text-muted"> · {c.detail} Checked {ago(c.checkedAt)}{c.state !== 'ok' ? `, since ${ago(c.stateSince)}` : ''}.</span>
            </>
          ) : <span className="text-muted">The cookie check hasn’t run yet (scheduled task reel_cookie_check).</span>}
        </p>
        <p className="flex items-center gap-2">
          <span className="font-bold">Links a traveller can add a day:</span>
          {data && (canManage ? <DailyLimitField d={data.dailyLimit} onSaved={refresh} /> : <span>{data.dailyLimit.limit}</span>)}
        </p>
        {error && <p style={{ color: '#e11d48' }}>{error}</p>}
      </div>
      <table className="w-full text-[13px]">
        <thead>
          <tr className="text-left border-b border-line">
            <Th>Link</Th><Th>Tries</Th><Th>Saved by</Th><Th>Video</Th><Th>Took</Th><Th>When</Th><Th>Error</Th><Th />
          </tr>
        </thead>
        <tbody>
          {data?.items.map((it) => (
            <tr key={it.url} className="border-b border-line last:border-0 align-top">
              <td className="px-4 py-2.5 font-medium max-w-[280px] truncate" title={it.url}>
                {it.url.startsWith('https://')
                  ? <a href={it.url} target="_blank" rel="noreferrer noopener" className="hover:underline">{it.platform} · {it.url}</a>
                  : <>{it.platform} · {it.url}</>}
                {(it.status === 'done' || it.status === 'partial') && <p className="text-[11.5px] text-muted">{it.places} place{it.places === 1 ? '' : 's'}</p>}
              </td>
              <td className="px-4 py-2.5 text-muted">{it.attempts}</td>
              <td className="px-4 py-2.5 text-muted">{it.savers}</td>
              <td className="px-4 py-2.5 text-muted whitespace-nowrap">{video(it)}</td>
              <td className="px-4 py-2.5 text-muted">{took(it.processingMs)}</td>
              <td className="px-4 py-2.5 text-muted whitespace-nowrap">{when(it)}</td>
              <td className="px-4 py-2.5 max-w-[360px]">
                {it.error && <p className="text-muted">{it.error}</p>}
                {it.errorDetail && <p className="text-[11.5px] font-mono break-words" style={{ color: '#94a3b8' }}>{it.errorDetail}</p>}
                {!it.error && !it.errorDetail && '—'}
              </td>
              <td className="px-4 py-2.5 text-right">
                {canManage && (
                  <div className="flex items-center gap-2 justify-end">
                    {['failed', 'partial', 'pending'].includes(it.status) && (
                      <button className="btn !py-1 flex items-center gap-1" disabled={act.isPending}
                        title="Read this link again now" onClick={() => act.mutate({ url: it.url, action: 'retry' })}>
                        <RotateCcw size={12} /> Retry
                      </button>
                    )}
                    {['pending', 'processing'].includes(it.status) && (
                      <button className="btn !py-1 flex items-center gap-1" disabled={act.isPending}
                        title="Stop trying this link"
                        onClick={async () => {
                          const ok = await confirm({
                            title: 'Mark this link failed?',
                            body: it.savers === 0
                              ? 'Nobody has it saved right now.'
                              : `The ${it.savers === 1 ? 'traveller' : `${it.savers} travellers`} who saved it will be told it couldn't be read. They can still tap Retry.`,
                            confirmLabel: 'Mark failed',
                            tone: 'danger',
                          });
                          if (ok) act.mutate({ url: it.url, action: 'fail' });
                        }}>
                        <XCircle size={12} /> Fail
                      </button>
                    )}
                  </div>
                )}
              </td>
            </tr>
          ))}
          {data && data.items.length === 0 && (
            <tr><td colSpan={8} className="px-4 py-6 text-center text-muted font-semibold">No links here.</td></tr>
          )}
        </tbody>
      </table>
    </div>
  );
}

function Th({ children }: { children?: React.ReactNode }) {
  return <th className="px-4 py-3 text-[11px] font-bold uppercase text-muted">{children}</th>;
}
