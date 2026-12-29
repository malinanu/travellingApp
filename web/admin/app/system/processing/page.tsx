'use client';

// Processing queues — one place to unstick uploads and checks: image
// thumbnails the worker gave up on, vendors waiting on or stuck at the
// business-registration certificate read and eROC check, and every audio
// guide transcript with its status. Reads GET /admin/system/processing;
// managers (jobs.manage) get a Retry on each failed row.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import Link from 'next/link';
import { useState } from 'react';
import { RotateCcw } from 'lucide-react';

import Shell, { hasAdminPerm, useMe } from '../../../components/shell';
import { InlineErrorBanner } from '../../../components/route-status';
import { api } from '../../../lib/api';
import { errorMessage } from '@spotto/shared';

type FailedThumbnail = {
  id: string; ownerType: string; ownerId: string; ownerName?: string; role: string;
  contentType: string; size: number; attempts: number; error: string; createdAt: string;
};
type BRCertItem = {
  vendorId: string; vendorName: string; vendorStatus: string; certNumber: string;
  ocrStatus: string; ocrError?: string; verifyStatus: string; message?: string; attempts: number; retryable: boolean;
};
type TranscriptItem = {
  contentId: string; title: string; contentStatus: string; status: string; attempts: number;
  error?: string; language?: string; durationSec?: number; lines: number; edited?: boolean; updatedAt?: string;
};
type ProcessingView = {
  thumbnails: { pending: number; oldestPendingSecs: number; failed: number; failedItems: FailedThumbnail[] };
  brCert: {
    ocrEnabled: boolean; ocrPending: number; ocrFailed: number; verifyPending: number; manualReview: number; invalid: number;
    items: BRCertItem[];
  };
  transcripts: { enabled: boolean; counts: { status: string; count: number }[]; items: TranscriptItem[] };
};

const TRANSCRIPT_LABEL: Record<string, string> = {
  failed: 'Failed', none: 'Never made', working: 'Working', queued: 'Queued', done: 'Done',
};
const TRANSCRIPT_ORDER = ['failed', 'none', 'working', 'queued', 'done'];

function ago(iso?: string) {
  if (!iso) return '—';
  const secs = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (secs < 90) return `${Math.round(secs)}s ago`;
  if (secs < 5400) return `${Math.round(secs / 60)}m ago`;
  if (secs < 172800) return `${Math.round(secs / 3600)}h ago`;
  return `${Math.round(secs / 86400)}d ago`;
}

function duration(secs: number) {
  if (secs < 90) return `${Math.round(secs)}s`;
  if (secs < 5400) return `${Math.round(secs / 60)}m`;
  return `${Math.round(secs / 3600)}h`;
}

function bytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

// certStep says, in words, where a vendor's certificate is.
function certStep(it: BRCertItem) {
  if (it.ocrStatus === 'error') return { text: 'Reading the certificate failed', tone: '#e11d48', detail: it.ocrError };
  if (it.verifyStatus === 'manual_review') return { text: 'eROC check gave up — review by hand', tone: '#e11d48', detail: it.message };
  if (it.verifyStatus === 'invalid') return { text: 'eROC says not registered', tone: '#d97706', detail: it.message };
  if (it.ocrStatus === 'pending') return { text: 'Waiting to read the certificate', tone: undefined, detail: '' };
  return {
    text: it.attempts > 0 ? `Checking with eROC (try ${it.attempts + 1})` : 'Waiting for the eROC check',
    tone: it.attempts > 0 ? '#d97706' : undefined, detail: it.message,
  };
}

const TONE: Record<string, string> = { failed: '#e11d48', none: '#d97706', working: '#2563eb', queued: '#d97706', done: '#16a34a' };

export default function ProcessingQueuesPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'jobs.manage');
  const [filter, setFilter] = useState('');
  const [err, setErr] = useState('');
  const { data, isError } = useQuery<ProcessingView>({
    queryKey: ['admin-processing', filter],
    queryFn: () => api.get<ProcessingView>(`/admin/system/processing${filter ? `?transcriptStatus=${filter}` : ''}`),
    refetchInterval: 30_000,
  });
  const onDone = {
    onSuccess: () => { setErr(''); qc.invalidateQueries({ queryKey: ['admin-processing'] }); },
    onError: (e: unknown) => setErr(errorMessage(e, 'Retry failed. Please try again.')),
  };
  const retryThumb = useMutation({ mutationFn: (id: string) => api.post(`/admin/system/processing/thumbnails/${encodeURIComponent(id)}/retry`, {}), ...onDone });
  const retryCert = useMutation({ mutationFn: (id: string) => api.post(`/admin/system/processing/br-cert/${encodeURIComponent(id)}/retry`, {}), ...onDone });
  const retryTranscript = useMutation({ mutationFn: (id: string) => api.post(`/admin/system/processing/transcripts/${encodeURIComponent(id)}/retry`, {}), ...onDone });

  const th = data?.thumbnails;
  const bc = data?.brCert;
  const tr = data?.transcripts;
  const trCount = (s: string) => tr?.counts.find((c) => c.status === s)?.count ?? 0;
  const busy = retryThumb.isPending || retryCert.isPending || retryTranscript.isPending;

  return (
    <Shell>
      {isError && <InlineErrorBanner message="Couldn't load the processing queues — try refreshing." />}
      {err && <InlineErrorBanner message={err} />}

      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4 mb-5">
        <Tile label="Thumbnails"
          value={th ? `${th.pending} waiting · ${th.failed} failed` : '—'}
          note={th && th.pending > 0 ? `oldest waiting ${duration(th.oldestPendingSecs)}` : undefined}
          tone={th?.failed ? '#e11d48' : undefined} />
        <Tile label="Certificate checks"
          value={bc ? `${bc.ocrPending + bc.verifyPending} waiting · ${bc.ocrFailed + bc.manualReview} stuck` : '—'}
          note={bc?.invalid ? `${bc.invalid} not registered at eROC` : undefined}
          tone={bc && bc.ocrFailed + bc.manualReview > 0 ? '#e11d48' : undefined} />
        <Tile label="Audio transcripts"
          value={tr ? `${trCount('done')} done · ${trCount('failed')} failed` : '—'}
          note={tr ? (tr.enabled ? `${trCount('queued') + trCount('working')} in progress · ${trCount('none')} never made` : 'Off: no Gemini key') : undefined}
          tone={trCount('failed') > 0 ? '#e11d48' : undefined} />
      </div>

      <Section title="Thumbnails that failed"
        hint="The worker tries each new photo up to 3 times. A failed one shows without a small preview until it's retried.">
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Image</Th><Th>Owner</Th><Th>Uploaded</Th><Th>Tries</Th><Th>Error</Th><Th /></tr></thead>
          <tbody>
            {th?.failedItems.map((f) => (
              <tr key={f.id} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-medium">{f.role || 'image'} · {f.contentType} · {bytes(f.size)}</td>
                <td className="px-4 py-2.5 text-muted">
                  {f.ownerType === 'vendor'
                    ? <Link className="font-bold text-accent hover:underline" href={`/vendors?id=${encodeURIComponent(f.ownerId)}`}>{f.ownerName || f.ownerId}</Link>
                    : `${f.ownerType} · ${f.ownerId}`}
                </td>
                <td className="px-4 py-2.5 text-muted">{ago(f.createdAt)}</td>
                <td className="px-4 py-2.5 text-muted">{f.attempts}</td>
                <td className="px-4 py-2.5 text-muted">{f.error || '—'}</td>
                <td className="px-4 py-2.5 text-right">
                  {canManage && <RetryButton disabled={busy} onClick={() => retryThumb.mutate(f.id)} />}
                </td>
              </tr>
            ))}
            {th && th.failedItems.length === 0 && <Empty cols={6} text="No failed thumbnails." />}
          </tbody>
        </table>
      </Section>

      <Section title="Business registration certificates"
        hint={`Uploaded certificates are read${bc && !bc.ocrEnabled ? ' (off: no Gemini key, vendors type the number)' : ''}, then checked with eROC up to 5 times. Retry sends a failed step round again.`}>
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Vendor</Th><Th>Number</Th><Th>Where it is</Th><Th>Last answer</Th><Th /></tr></thead>
          <tbody>
            {bc?.items.map((it) => {
              const step = certStep(it);
              return (
                <tr key={it.vendorId} className="border-b border-line last:border-0">
                  <td className="px-4 py-2.5">
                    <Link className="font-bold text-accent hover:underline" href={`/vendors?id=${encodeURIComponent(it.vendorId)}`}>{it.vendorName || it.vendorId}</Link>
                    <span className="ml-2 text-[11px] text-muted uppercase">{it.vendorStatus}</span>
                  </td>
                  <td className="px-4 py-2.5 text-muted">{it.certNumber || '—'}</td>
                  <td className="px-4 py-2.5 font-bold text-[12px]" style={step.tone ? { color: step.tone } : undefined}>{step.text}</td>
                  <td className="px-4 py-2.5 text-muted">{step.detail || '—'}</td>
                  <td className="px-4 py-2.5 text-right">
                    {canManage && it.retryable && <RetryButton disabled={busy} onClick={() => retryCert.mutate(it.vendorId)} />}
                  </td>
                </tr>
              );
            })}
            {bc && bc.items.length === 0 && <Empty cols={5} text="No certificates waiting or stuck." />}
          </tbody>
        </table>
      </Section>

      <Section title="Audio transcripts"
        hint="Every audio guide with audio. Retry makes a new transcript for a failed or missing one; redo a finished one from the post's editor."
        action={tr && (
          <div className="flex items-center gap-1 flex-wrap" role="group" aria-label="Filter transcripts by status">
            <Chip active={filter === ''} onClick={() => setFilter('')}>All</Chip>
            {TRANSCRIPT_ORDER.filter((s) => trCount(s) > 0 || filter === s).map((s) => (
              <Chip key={s} active={filter === s} onClick={() => setFilter(s)}>{TRANSCRIPT_LABEL[s]} {trCount(s)}</Chip>
            ))}
          </div>
        )}>
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Post</Th><Th>Status</Th><Th>Tries</Th><Th>Details</Th><Th>Changed</Th><Th /></tr></thead>
          <tbody>
            {tr?.items.map((it) => (
              <tr key={it.contentId} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5">
                  <Link className="font-bold text-accent hover:underline" href={`/content/edit?id=${encodeURIComponent(it.contentId)}`}>{it.title || it.contentId}</Link>
                  <span className="ml-2 text-[11px] text-muted uppercase">{it.contentStatus.replace('_', ' ')}</span>
                </td>
                <td className="px-4 py-2.5 font-bold text-[12px] uppercase" style={{ color: TONE[it.status] }}>{TRANSCRIPT_LABEL[it.status] ?? it.status}</td>
                <td className="px-4 py-2.5 text-muted">{it.attempts || '—'}</td>
                <td className="px-4 py-2.5 text-muted">
                  {it.status === 'done'
                    ? `${it.lines} lines${it.durationSec ? ` · ${duration(it.durationSec)}` : ''}${it.language ? ` · ${it.language}` : ''}${it.edited ? ' · corrected' : ''}`
                    : it.error || '—'}
                </td>
                <td className="px-4 py-2.5 text-muted">{ago(it.updatedAt)}</td>
                <td className="px-4 py-2.5 text-right">
                  {canManage && tr?.enabled && (it.status === 'failed' || it.status === 'none') && (
                    <RetryButton disabled={busy} onClick={() => retryTranscript.mutate(it.contentId)} />
                  )}
                </td>
              </tr>
            ))}
            {tr && tr.items.length === 0 && <Empty cols={6} text="No audio guides here." />}
          </tbody>
        </table>
      </Section>
    </Shell>
  );
}

function RetryButton({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) {
  return (
    <button className="btn !py-1 flex items-center gap-1 ml-auto" disabled={disabled} onClick={onClick}>
      <RotateCcw size={12} /> Retry
    </button>
  );
}

function Chip({ active, onClick, children }: { active: boolean; onClick: () => void; children: React.ReactNode }) {
  return (
    <button type="button" aria-pressed={active} onClick={onClick}
      className="px-2 py-0.5 rounded text-[12px] font-semibold border border-line"
      style={active ? { background: 'var(--accent)', color: '#fff', borderColor: 'var(--accent)' } : undefined}>
      {children}
    </button>
  );
}

function Section({ title, hint, action, children }: { title: string; hint?: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="panel overflow-x-auto mb-5">
      <div className="flex items-start justify-between gap-3 px-4 py-3 border-b border-line">
        <div>
          <p className="font-bold">{title}</p>
          {hint && <p className="text-[12px] text-muted mt-0.5">{hint}</p>}
        </div>
        {action}
      </div>
      {children}
    </div>
  );
}

function Tile({ label, value, note, tone }: { label: string; value: string; note?: string; tone?: string }) {
  return (
    <div className="panel p-4">
      <p className="text-[11.5px] font-bold text-muted">{label}</p>
      <p className="text-[20px] font-bold mt-1" style={tone ? { color: tone } : undefined}>{value}</p>
      {note && <p className="text-[11.5px] text-muted mt-0.5">{note}</p>}
    </div>
  );
}

function Th({ children }: { children?: React.ReactNode }) {
  return <th className="px-4 py-3 text-[11px] font-bold uppercase text-muted">{children}</th>;
}

function Empty({ cols, text }: { cols: number; text: string }) {
  return <tr><td colSpan={cols} className="px-4 py-6 text-center text-muted font-semibold">{text}</td></tr>;
}
