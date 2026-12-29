'use client';

// Background jobs — health of the River worker: problems found, scheduled
// task runs, jobs that gave up, the saved-link (reel) queue (reel-queue.tsx)
// and the event outbox. Reads GET /admin/system/jobs and /admin/system/outbox.
// Managers can pause/resume a scheduled task and edit its interval inline
// (within the task's safe range; empty or the default clears the override).
// Data retention lists how long each table keeps rows (GET
// /admin/system/retention) and the weekly storage orphan report; both are
// read-only here (periods are RETENTION_<NAME>_DAYS on the server).

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { AlertTriangle, CheckCircle2, Pause, Play, RotateCcw } from 'lucide-react';

import Shell, { hasAdminPerm, useMe } from '../../../components/shell';
import { InlineErrorBanner } from '../../../components/route-status';
import { api } from '../../../lib/api';
import ReelQueueSection from './reel-queue';
import AlertsSection from './alerts';
import { errorMessage } from '@spotto/shared';

type Problem = { code: string; detail: string };
type JobProblem = {
  id: number; kind: string; task?: string; state: string; attempt: number; maxAttempts: number;
  at: string; nextTry?: string; lastError: string;
};
type ScheduledTask = {
  task: string; everySecs?: number; off?: boolean; lastStartedAt?: string; lastOkAt?: string;
  lastErrorAt?: string; lastError?: string; lastDurationMs?: number; failuresInRow?: number;
  paused?: boolean; overridden?: boolean; defaultEverySecs?: number; minEverySecs?: number; maxEverySecs?: number;
};
type ExtractionFailure = { url: string; platform: string; status: string; attempts: number; error: string; updatedAt: string; savers: number };
type JobHealth = {
  ok: boolean;
  problems: Problem[];
  queue: {
    workerAlive: boolean; leaderSince?: string;
    counts: { kind: string; state: string; count: number }[];
    oldestWaiting: { queue: string; waiting: number; oldestSecs: number }[];
    problems: JobProblem[];
  };
  scheduled: ScheduledTask[];
  extraction: { byStatus24h: { status: string; count: number }[]; pending: number; oldestDueSecs: number; stuck: number; recentFailed: ExtractionFailure[] };
  outbox: { status: string; count: number; oldest?: string }[];
  checkedAt: string;
};
type RetentionPolicy = {
  name: string; table: string; what: string; keepDays: number; forever: boolean; defaultDays: number;
  minDays: number; envVar: string; fromEnv: boolean; rollupTable?: string; rowsEstimate?: number;
  lastRunAt?: string; lastDeleted: number; totalDeleted: number; lastError?: string;
};
type OrphanReport = {
  startedAt: string; status: 'ok' | 'error' | 'skipped'; error?: string; objects: number; bytes: number;
  referenced: number; tooNew: number; orphans: number; orphanBytes: number;
  byPrefix: { prefix: string; count: number; bytes: number }[];
  sample: { key: string; bytes: number; modified: string }[];
};
type RetentionView = {
  nextRunAt: string;
  policies: RetentionPolicy[];
  elsewhere: { table: string; what: string; keep: string; job: string }[];
  storage: { configured: boolean; graceDays: number; nextRunAt: string; latest: OrphanReport | null };
};
type OutboxView = {
  relayEnabled: boolean;
  failed: { id: string; topic: string; attempts: number; createdAt: string; lastError?: string }[];
};

function ago(iso?: string) {
  if (!iso) return '—';
  const secs = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (secs < 90) return `${Math.round(secs)}s ago`;
  if (secs < 5400) return `${Math.round(secs / 60)}m ago`;
  if (secs < 172800) return `${Math.round(secs / 3600)}h ago`;
  return `${Math.round(secs / 86400)}d ago`;
}

function bytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`;
  return `${(n / 1024 ** 3).toFixed(2)} GB`;
}

function keep(p: RetentionPolicy) {
  if (p.forever) return 'forever';
  return `${p.keepDays} day${p.keepDays === 1 ? '' : 's'}`;
}

function every(secs?: number, off?: boolean) {
  if (off) return 'off';
  if (!secs) return 'calendar';
  if (secs < 60) return `${secs}s`;
  if (secs < 3600) return `${Math.round(secs / 60)}m`;
  if (secs < 86400 || secs % 86400 !== 0) return `${Math.round(secs / 3600)}h`;
  return `${secs / 86400}d`;
}

// exactEvery writes an interval without rounding, for editing.
function exactEvery(secs?: number) {
  if (!secs) return '';
  if (secs % 86400 === 0) return `${secs / 86400}d`;
  if (secs % 3600 === 0) return `${secs / 3600}h`;
  if (secs % 60 === 0) return `${secs / 60}m`;
  return `${secs}s`;
}

// parseEvery reads "90s", "15m", "2h", "1d" (a bare number is minutes).
function parseEvery(text: string): number | null {
  const m = text.trim().toLowerCase().match(/^(\d+(?:\.\d+)?)\s*([smhd]?)$/);
  if (!m) return null;
  const mult = { s: 1, m: 60, h: 3600, d: 86400, '': 60 }[m[2] as 's' | 'm' | 'h' | 'd' | ''];
  return Math.round(parseFloat(m[1]) * mult);
}

// IntervalField edits a task's interval in place; it saves on Enter or
// when focus leaves. Empty, or the default, clears the admin override.
function IntervalField({ t, onSaved }: { t: ScheduledTask; onSaved: () => void }) {
  const [text, setText] = useState<string | null>(null);
  const [err, setErr] = useState('');
  const save = useMutation({
    mutationFn: (secs: number | null) => secs === null
      ? api.del(`/admin/system/scheduled/${t.task}/interval`)
      : api.put(`/admin/system/scheduled/${t.task}/interval`, { everySecs: secs }),
    onSuccess: () => { setText(null); setErr(''); onSaved(); },
    onError: (e) => setErr(errorMessage(e, 'Could not save. Please try again.')),
  });
  const commit = () => {
    if (text === null) return;
    const trimmed = text.trim();
    const secs = trimmed === '' ? t.defaultEverySecs ?? null : parseEvery(trimmed);
    if (secs === null) { setErr('Use e.g. 30s, 15m, 2h or 1d'); return; }
    if (secs === t.everySecs) { setText(null); setErr(''); return; }
    if ((t.minEverySecs && secs < t.minEverySecs) || (t.maxEverySecs && secs > t.maxEverySecs)) {
      setErr(`Between ${every(t.minEverySecs)} and ${every(t.maxEverySecs)}`);
      return;
    }
    save.mutate(secs === t.defaultEverySecs ? null : secs);
  };
  return (
    <div>
      <input
        aria-label={`Interval for ${t.task}`}
        className="input !py-0.5 !px-2 w-[72px] text-[12px] font-semibold border-line rounded"
        value={text ?? exactEvery(t.everySecs)}
        disabled={save.isPending}
        title={`Allowed ${every(t.minEverySecs)} to ${every(t.maxEverySecs)}; default ${every(t.defaultEverySecs)}. Clear it to go back to the default.`}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') commit();
          if (e.key === 'Escape') { setText(null); setErr(''); }
        }}
      />
      {t.overridden && !err && <p className="text-[11px] text-muted mt-0.5">default {every(t.defaultEverySecs)}</p>}
      {err && <p className="text-[11px] mt-0.5" style={{ color: '#e11d48' }}>{err}</p>}
    </div>
  );
}

export default function SystemJobsPage() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'jobs.manage');
  const { data, isError, refetch } = useQuery<JobHealth>({
    queryKey: ['admin-jobs'],
    queryFn: () => api.get<JobHealth>('/admin/system/jobs'),
    refetchInterval: 30_000,
  });
  const { data: outbox, isError: outboxFailed, refetch: refetchOutbox } = useQuery<OutboxView>({
    queryKey: ['admin-outbox'],
    queryFn: () => api.get<OutboxView>('/admin/system/outbox'),
  });
  const { data: retention, isError: retentionFailed, refetch: refetchRetention } = useQuery<RetentionView>({
    queryKey: ['admin-retention'],
    queryFn: () => api.get<RetentionView>('/admin/system/retention'),
  });
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['admin-jobs'] });
    qc.invalidateQueries({ queryKey: ['admin-outbox'] });
    qc.invalidateQueries({ queryKey: ['admin-retention'] });
  };
  // The last action that failed (retry, run, pause/resume, requeue), shown
  // above the page; cleared when the next action starts.
  const [actionError, setActionError] = useState('');
  const onAction = { onMutate: () => setActionError(''), onSuccess: refresh };
  const failed = (what: string) => (e: unknown) => setActionError(`Couldn't ${what}: ${errorMessage(e, 'please try again.')}`);
  const retry = useMutation({ mutationFn: (id: number) => api.post(`/admin/system/jobs/${id}/retry`, {}), ...onAction, onError: failed('retry the job') });
  const runTask = useMutation({ mutationFn: (task: string) => api.post(`/admin/system/scheduled/${task}/run`, {}), ...onAction, onError: failed('start the task') });
  const setPaused = useMutation({
    mutationFn: ({ task, paused }: { task: string; paused: boolean }) =>
      api.post(`/admin/system/scheduled/${task}/${paused ? 'pause' : 'resume'}`, {}),
    ...onAction,
    onError: failed('change the task'),
  });
  const requeue = useMutation({ mutationFn: () => api.post('/admin/system/outbox/requeue', {}), ...onAction, onError: failed('requeue the failed events') });

  const ex = data?.extraction;
  const ex24 = (s: string) => ex?.byStatus24h.find((c) => c.status === s)?.count ?? 0;
  const outboxCount = (s: string) => data?.outbox.find((c) => c.status === s)?.count ?? 0;

  return (
    <Shell>
      {isError && <InlineErrorBanner message="Couldn't load job health." onRetry={() => refetch()} />}
      {actionError && <InlineErrorBanner message={actionError} />}
      {data && (
        <div className="panel p-4 mb-5 flex items-start gap-3"
          style={{ borderColor: data.ok ? '#16a34a' : '#e11d48' }}>
          {data.ok ? <CheckCircle2 size={20} color="#16a34a" /> : <AlertTriangle size={20} color="#e11d48" />}
          <div>
            <p className="font-bold">{data.ok ? 'Background jobs are healthy' : `${data.problems.length} problem${data.problems.length === 1 ? '' : 's'} with background jobs`}</p>
            {data.problems.map((p, i) => (
              <p key={i} className="text-[13px] text-muted font-medium mt-1">{p.detail}</p>
            ))}
            <p className="text-[11.5px] text-muted mt-1">Checked {ago(data.checkedAt)}. Monitors can poll /readyz/jobs.</p>
          </div>
        </div>
      )}

      <div className="grid grid-cols-2 lg:grid-cols-4 gap-4 mb-5">
        <Tile label="Worker" value={data ? (data.queue.workerAlive ? 'Running' : 'Down') : '—'} tone={data ? (data.queue.workerAlive ? '#16a34a' : '#e11d48') : undefined} />
        <Tile label="Jobs waiting" value={data ? `${data.queue.oldestWaiting.reduce((n, q) => n + q.waiting, 0)}` : '—'} />
        <Tile label="Links extracted (24h)" value={ex ? `${ex24('done') + ex24('partial')} ok · ${ex24('failed')} failed` : '—'} tone={ex24('failed') > 0 ? '#d97706' : undefined} />
        <Tile label="Outbox" value={data ? `${outboxCount('pending')} pending · ${outboxCount('failed')} failed` : '—'} />
      </div>

      <Section title="Scheduled tasks">
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Task</Th><Th>Every</Th><Th>Last started</Th><Th>Last success</Th><Th>Last error</Th><Th /></tr></thead>
          <tbody>
            {data?.scheduled.map((t) => (
              <tr key={t.task} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-bold">
                  {t.task}
                  {t.paused && <span className="ml-2 text-[11px] font-bold uppercase" style={{ color: '#d97706' }}>paused</span>}
                </td>
                <td className="px-4 py-2.5 text-muted">
                  {canManage && !t.off && t.everySecs ? <IntervalField t={t} onSaved={refresh} /> : every(t.everySecs, t.off)}
                </td>
                <td className="px-4 py-2.5 text-muted">{ago(t.lastStartedAt)}</td>
                <td className="px-4 py-2.5 text-muted">{ago(t.lastOkAt)}</td>
                <td className="px-4 py-2.5" style={{ color: t.failuresInRow ? '#e11d48' : undefined }}>
                  {t.failuresInRow ? `${t.failuresInRow}× in a row: ${t.lastError}` : '—'}
                </td>
                <td className="px-4 py-2.5 text-right">
                  {canManage && !t.off && (
                    <div className="flex items-center gap-2 justify-end">
                      <button className="btn !py-1 flex items-center gap-1"
                        title={t.paused ? 'Resume scheduled runs' : 'Skip scheduled runs until resumed'}
                        disabled={setPaused.isPending}
                        onClick={() => setPaused.mutate({ task: t.task, paused: !t.paused })}>
                        {t.paused ? <><Play size={12} /> Resume</> : <><Pause size={12} /> Pause</>}
                      </button>
                      <button className="btn !py-1 flex items-center gap-1" title="Run once now (also while paused)" onClick={() => runTask.mutate(t.task)}>
                        <Play size={12} /> Run now
                      </button>
                    </div>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Section>

      <Section title="Jobs that gave up, stopped or are retrying">
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Job</Th><Th>State</Th><Th>Tries</Th><Th>When</Th><Th>Last error</Th><Th /></tr></thead>
          <tbody>
            {data?.queue.problems.map((j) => (
              <tr key={j.id} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-bold">{j.kind}{j.task ? ` · ${j.task}` : ''}</td>
                <td className="px-4 py-2.5 font-bold text-[12px] uppercase" style={{ color: j.state === 'retryable' ? '#d97706' : '#e11d48' }}>
                  {j.state === 'discarded' ? 'gave up' : j.state === 'cancelled' ? 'stopped' : 'retrying'}
                </td>
                <td className="px-4 py-2.5 text-muted">{j.attempt}/{j.maxAttempts}</td>
                <td className="px-4 py-2.5 text-muted">{ago(j.at)}</td>
                <td className="px-4 py-2.5 text-muted">{j.lastError}</td>
                <td className="px-4 py-2.5 text-right">
                  {canManage && (
                    <button className="btn !py-1 flex items-center gap-1 ml-auto" onClick={() => retry.mutate(j.id)}>
                      <RotateCcw size={12} /> Retry
                    </button>
                  )}
                </td>
              </tr>
            ))}
            {data && data.queue.problems.length === 0 && <Empty cols={6} text="No failed jobs." />}
          </tbody>
        </table>
      </Section>

      <AlertsSection canManage={hasAdminPerm(me, 'jobs.alerts')} />

      <ReelQueueSection canManage={canManage} />

      <Section title={`Event outbox${outbox ? ` · relay ${outbox.relayEnabled ? 'on' : 'off'}` : ''}`}
        action={canManage && outbox?.relayEnabled && outbox.failed.length > 0 ? (
          <button className="btn !py-1 flex items-center gap-1" onClick={() => requeue.mutate()}><RotateCcw size={12} /> Requeue all failed</button>
        ) : undefined}>
        {outboxFailed && !outbox && <div className="px-4 pt-3"><InlineErrorBanner className="" message="Couldn't load the event outbox." onRetry={() => refetchOutbox()} /></div>}
        {outbox && !outbox.relayEnabled && (
          <p className="px-4 py-3 text-[13px] text-muted">No relay runs (KAFKA_BROKERS unset), so events aren't published; pending ones are pruned after a week.</p>
        )}
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Event</Th><Th>Topic</Th><Th>Tries</Th><Th>Created</Th><Th>Last error</Th></tr></thead>
          <tbody>
            {outbox?.failed.map((e) => (
              <tr key={e.id} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-medium">{e.id}</td>
                <td className="px-4 py-2.5 text-muted">{e.topic}</td>
                <td className="px-4 py-2.5 text-muted">{e.attempts}</td>
                <td className="px-4 py-2.5 text-muted">{ago(e.createdAt)}</td>
                <td className="px-4 py-2.5 text-muted">{e.lastError ?? ''}</td>
              </tr>
            ))}
            {outbox && outbox.failed.length === 0 && <Empty cols={5} text="No failed events." />}
          </tbody>
        </table>
      </Section>

      <Section title={`Data retention${retention ? ` · next pass ${new Date(retention.nextRunAt).toLocaleString()}` : ''}`}>
        <p className="px-4 pt-3 text-[12.5px] text-muted">
          Pruned daily by data_retention (Run now is in Scheduled tasks). Change a period with the env var shown on the server.
        </p>
        {retentionFailed && !retention && <div className="px-4 pt-3"><InlineErrorBanner className="" message="Couldn't load data retention." onRetry={() => refetchRetention()} /></div>}
        <table className="w-full text-[13px]">
          <thead><tr className="text-left border-b border-line"><Th>Table</Th><Th>Deletes</Th><Th>Keeps</Th><Th>Rows</Th><Th>Last pass</Th></tr></thead>
          <tbody>
            {retention?.policies.map((p) => (
              <tr key={p.name} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-bold">{p.table}</td>
                <td className="px-4 py-2.5 text-muted">{p.what}{p.rollupTable ? ` (into ${p.rollupTable})` : ''}</td>
                <td className="px-4 py-2.5" title={`${p.envVar}; default ${p.defaultDays} days, at least ${p.minDays}`}>
                  <span className="font-semibold">{keep(p)}</span>
                  {p.fromEnv && <span className="text-[11px] text-muted ml-1">(env)</span>}
                </td>
                <td className="px-4 py-2.5 text-muted">{p.rowsEstimate !== undefined ? `~${p.rowsEstimate.toLocaleString()}` : '—'}</td>
                <td className="px-4 py-2.5" style={{ color: p.lastError ? '#e11d48' : undefined }}>
                  {p.lastRunAt ? `${ago(p.lastRunAt)} · ${p.lastDeleted.toLocaleString()} deleted` : 'not run yet'}
                  {p.lastError && <span className="block text-[11.5px]">{p.lastError}</span>}
                </td>
              </tr>
            ))}
            {retention?.elsewhere.map((e) => (
              <tr key={e.table} className="border-b border-line last:border-0">
                <td className="px-4 py-2.5 font-bold">{e.table}</td>
                <td className="px-4 py-2.5 text-muted">{e.what}</td>
                <td className="px-4 py-2.5 font-semibold">{e.keep}</td>
                <td className="px-4 py-2.5 text-muted">—</td>
                <td className="px-4 py-2.5 text-muted">by {e.job}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Section>

      <Section title="Storage objects nothing uses (report only)">
        {retention && <OrphanReportView storage={retention.storage} />}
      </Section>
    </Shell>
  );
}

function OrphanReportView({ storage }: { storage: RetentionView['storage'] }) {
  const r = storage.latest;
  const next = new Date(storage.nextRunAt).toLocaleString();
  if (!storage.configured) return <p className="px-4 py-3 text-[13px] text-muted">Storage (R2) isn't configured on the worker.</p>;
  if (!r) return <p className="px-4 py-3 text-[13px] text-muted">No report yet. The first runs {next} (or use Run now on r2_orphan_report).</p>;
  if (r.status !== 'ok') {
    return <p className="px-4 py-3 text-[13px]" style={{ color: r.status === 'error' ? '#e11d48' : undefined }}>
      Last report {ago(r.startedAt)}: {r.error || r.status}. Next {next}.
    </p>;
  }
  return (
    <>
      <p className="px-4 pt-3 text-[13px]">
        <span className="font-bold">{r.orphans.toLocaleString()} of {r.objects.toLocaleString()} objects</span>
        <span className="text-muted"> ({bytes(r.orphanBytes)} of {bytes(r.bytes)}) aren't referenced anywhere. </span>
        <span className="text-muted">{r.tooNew.toLocaleString()} newer than {storage.graceDays} days weren't judged. Checked {ago(r.startedAt)}; next {next}. Nothing is deleted.</span>
      </p>
      <table className="w-full text-[13px] mt-2">
        <thead><tr className="text-left border-b border-line"><Th>Folder</Th><Th>Objects</Th><Th>Size</Th></tr></thead>
        <tbody>
          {r.byPrefix.map((p) => (
            <tr key={p.prefix} className="border-b border-line last:border-0">
              <td className="px-4 py-2 font-bold">{p.prefix}</td>
              <td className="px-4 py-2 text-muted">{p.count.toLocaleString()}</td>
              <td className="px-4 py-2 text-muted">{bytes(p.bytes)}</td>
            </tr>
          ))}
          {r.byPrefix.length === 0 && <Empty cols={3} text="Every object is in use." />}
        </tbody>
      </table>
      {r.sample.length > 0 && (
        <details className="px-4 py-3">
          <summary className="text-[12.5px] font-semibold cursor-pointer">Largest {r.sample.length} unreferenced objects</summary>
          <ul className="mt-2 text-[12px] text-muted space-y-0.5">
            {r.sample.map((o) => <li key={o.key}>{o.key} · {bytes(o.bytes)} · {ago(o.modified)}</li>)}
          </ul>
        </details>
      )}
    </>
  );
}

function Section({ title, action, children }: { title: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="panel overflow-x-auto mb-5">
      <div className="flex items-center justify-between px-4 py-3 border-b border-line">
        <p className="font-bold">{title}</p>
        {action}
      </div>
      {children}
    </div>
  );
}

function Tile({ label, value, tone }: { label: string; value: string; tone?: string }) {
  return (
    <div className="panel p-4">
      <p className="text-[11.5px] font-bold text-muted">{label}</p>
      <p className="text-[20px] font-bold mt-1" style={tone ? { color: tone } : undefined}>{value}</p>
    </div>
  );
}

function Th({ children }: { children?: React.ReactNode }) {
  return <th className="px-4 py-3 text-[11px] font-bold uppercase text-muted">{children}</th>;
}

function Empty({ cols, text }: { cols: number; text: string }) {
  return <tr><td colSpan={cols} className="px-4 py-6 text-center text-muted font-semibold">{text}</td></tr>;
}
