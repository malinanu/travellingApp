'use client';

// System health: is the API up, is Postgres/Redis answering, how many
// requests are failing, what failed most recently, and which outside
// services are configured. Numbers come from the API instance that answers
// (named on the page), refreshed every 30 seconds.

import { useQuery } from '@tanstack/react-query';
import { timeAgo, errorMessage } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

type Status = 'ok' | 'degraded' | 'down' | 'off';
type Check = { name: string; status: Status; latencyMs: number; detail?: string };
type MinutePoint = { minute: string; requests: number; errors: number };
type RecentError = { at: string; method: string; route: string; status: number; requestId?: string; ms: number };
type Integration = { name: string; configured: boolean; note?: string };
type SystemHealth = {
  status: Status;
  checkedAt: string;
  instance: string;
  startedAt: string;
  uptimeSeconds: number;
  build: { revision: string; builtAt?: string; goVersion: string };
  checks: Check[];
  database?: {
    serverVersion: string; sizeBytes: number; connections: number; maxConnections: number;
    poolTotal: number; poolIdle: number; poolInUse: number; poolMax: number;
    latestMigration: string; migrationsApplied: number;
  };
  http: {
    windowMinutes: number; requests: number; clientErrors: number; serverErrors: number;
    errorRate: number; p50Ms: number; p95Ms: number; perMinute: MinutePoint[]; recentErrors: RecentError[];
  };
  runtime: { goroutines: number; heapMB: number; sysMB: number; gcRuns: number; cpus: number };
  integrations: Integration[];
  backups?: Backups;
};
type BackupCheck = { name: string; status: Status; detail: string; lastPing?: string; nextPing?: string };
type Backups = { connected: boolean; checks: BackupCheck[]; checkedAt: string; monitorNote?: string };

const STATUS_LABEL: Record<Status, string> = { ok: 'Healthy', degraded: 'Needs a look', down: 'Down', off: 'Off' };
const STATUS_COLOR: Record<Status, string> = { ok: '#16a34a', degraded: '#d97706', down: 'var(--danger)', off: 'var(--muted)' };

function Dot({ status }: { status: Status }) {
  return <span className="inline-block w-2.5 h-2.5 rounded-full shrink-0" style={{ background: STATUS_COLOR[status] }} aria-hidden />;
}

function uptime(secs: number) {
  const d = Math.floor(secs / 86400), h = Math.floor((secs % 86400) / 3600), m = Math.floor((secs % 3600) / 60);
  return d > 0 ? `${d}d ${h}h` : h > 0 ? `${h}h ${m}m` : `${m}m`;
}

function bytes(n: number) {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(0)} MB`;
  return `${Math.max(1, Math.round(n / 1024))} KB`;
}

function Stat({ label, value, hint, tone }: { label: string; value: string; hint?: string; tone?: Status }) {
  return (
    <div className="panel p-4">
      <div className="text-[12px] font-bold uppercase tracking-wide text-muted">{label}</div>
      <div className="text-[22px] font-extrabold mt-1" style={tone && tone !== 'ok' ? { color: STATUS_COLOR[tone] } : undefined}>{value}</div>
      {hint && <div className="text-[12px] text-muted font-medium mt-0.5">{hint}</div>}
    </div>
  );
}

/** Nightly backup and weekly restore test, as the heartbeat monitor that
 * infra/pg-backup pings reports them (read every 5 minutes at most). */
function BackupsPanel({ b }: { b: Backups }) {
  return (
    <div className="panel overflow-hidden">
      <div className="px-4 py-3 font-bold border-b border-line flex items-baseline justify-between">
        <span>Database backups</span>
        {b.checks.length > 0 && <span className="text-[12px] text-muted font-medium">From the backup monitor, checked {timeAgo(b.checkedAt)}</span>}
      </div>
      {b.checks.length === 0 ? (
        <div className="px-4 py-4 text-[13px] text-muted font-medium">{b.monitorNote ?? "The backup monitor isn't connected."}</div>
      ) : (
        <ul className="text-[13px]">
          {b.checks.map((c) => (
            <li key={c.name} className="px-4 py-2.5 border-b border-line last:border-0 flex flex-wrap items-center gap-x-3 gap-y-1">
              <Dot status={c.status} />
              <span className="font-semibold">{c.name}</span>
              <span className="text-[12px] font-bold" style={{ color: STATUS_COLOR[c.status] }}>{STATUS_LABEL[c.status]}</span>
              <span className="text-muted font-medium flex-1 min-w-[200px]">{c.detail}</span>
              <span className="text-[12px] text-muted font-medium whitespace-nowrap">
                {c.lastPing ? `Last ran ${timeAgo(c.lastPing)}` : 'Never ran'}
                {c.nextPing ? ` · next due ${new Date(c.nextPing).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}` : ''}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function Traffic({ points }: { points: MinutePoint[] }) {
  const max = Math.max(1, ...points.map((p) => p.requests));
  const w = 600, h = 80, bw = w / Math.max(1, points.length);
  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="w-full h-20" role="img" aria-label="Requests per minute over the last hour, failed requests in red">
      {points.map((p, i) => {
        const rh = (p.requests / max) * (h - 4);
        const eh = (p.errors / max) * (h - 4);
        return (
          <g key={p.minute}>
            <rect x={i * bw + 1} y={h - rh} width={bw - 2} height={rh} fill="var(--accent)" opacity={0.35}>
              <title>{`${new Date(p.minute).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}: ${p.requests} requests, ${p.errors} failed`}</title>
            </rect>
            {p.errors > 0 && <rect x={i * bw + 1} y={h - eh} width={bw - 2} height={Math.max(2, eh)} fill="var(--danger)" />}
          </g>
        );
      })}
    </svg>
  );
}

export default function SystemHealthPage() {
  const { data: me } = useMe();
  const allowed = hasAdminPerm(me, 'system.health');
  const { data, error, isLoading, dataUpdatedAt, refetch, isFetching } = useQuery<SystemHealth>({
    queryKey: ['admin-system-health'],
    queryFn: () => api.get<SystemHealth>('/admin/system/health'),
    enabled: allowed,
    refetchInterval: 30_000,
  });

  if (me && !allowed) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the System health permission to see this page. A super-admin can grant it under Admin access.
        </div>
      </Shell>
    );
  }

  const h = data?.http;
  const errTone: Status = h && h.requests >= 20 && h.errorRate > 0.05 ? 'degraded' : 'ok';
  const db = data?.database;
  const connTone: Status = db && db.maxConnections > 0 && db.connections > 0.8 * db.maxConnections ? 'degraded' : 'ok';

  return (
    <Shell>
      {error && <InlineErrorBanner message={`Couldn't load system health: ${errorMessage(error)} If the API is down, this page can't reach it either; your uptime monitor will have the outage.`} />}
      {isLoading && <div className="panel p-8 text-center text-muted font-semibold">Checking the API…</div>}
      {data && h && (
        <div className="space-y-4">
          <div className="panel p-5 flex flex-wrap items-center gap-4">
            <Dot status={data.status} />
            <div className="flex-1 min-w-[220px]">
              <div className="text-[18px] font-extrabold">{STATUS_LABEL[data.status]}</div>
              <div className="text-[12.5px] text-muted font-medium">
                Instance {data.instance || 'unknown'} · build {data.build.revision} · up {uptime(data.uptimeSeconds)} · checked {timeAgo(new Date(dataUpdatedAt).toISOString())}
              </div>
            </div>
            <button className="btn" onClick={() => refetch()} disabled={isFetching}>{isFetching ? 'Checking…' : 'Check now'}</button>
          </div>

          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {data.checks.map((c) => (
              <div key={c.name} className="panel p-4">
                <div className="flex items-center gap-2">
                  <Dot status={c.status} />
                  <span className="font-bold">{c.name}</span>
                  <span className="ml-auto text-[12px] font-bold" style={{ color: STATUS_COLOR[c.status] }}>{STATUS_LABEL[c.status]}</span>
                </div>
                <div className="text-[12.5px] text-muted font-medium mt-1.5">
                  {c.detail || (c.latencyMs ? `Answered in ${c.latencyMs.toFixed(1)} ms` : 'Working')}
                </div>
              </div>
            ))}
          </div>

          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Stat label={`Requests, last ${h.windowMinutes} min`} value={h.requests.toLocaleString()} hint={`${h.clientErrors} client errors (4xx)`} />
            <Stat label="Failed (5xx)" value={`${(h.errorRate * 100).toFixed(h.errorRate > 0 && h.errorRate < 0.01 ? 2 : 1)}%`} hint={`${h.serverErrors} requests`} tone={errTone} />
            <Stat label="Response time" value={h.requests ? `${h.p50Ms} ms` : '–'} hint={h.requests ? `95% under ${h.p95Ms >= 1000 ? `${h.p95Ms / 1000} s` : `${h.p95Ms} ms`}` : 'No traffic yet'} />
            {db ? (
              <Stat label="Postgres connections" value={`${db.connections} / ${db.maxConnections}`} hint={`Pool ${db.poolInUse} in use, ${db.poolIdle} idle of ${db.poolMax}`} tone={connTone} />
            ) : (
              <Stat label="Postgres" value="Unreachable" tone="down" />
            )}
          </div>

          {data.backups && <BackupsPanel b={data.backups} />}

          <div className="panel p-4">
            <div className="flex items-baseline justify-between mb-2">
              <span className="font-bold">Requests per minute, last hour</span>
              <span className="text-[12px] text-muted font-medium">Failed requests in red</span>
            </div>
            <Traffic points={h.perMinute} />
          </div>

          <div className="grid gap-3 lg:grid-cols-3">
            <div className="panel overflow-x-auto lg:col-span-2">
              <div className="px-4 py-3 font-bold border-b border-line">Recent failed requests</div>
              <table className="w-full text-[13px]">
                <tbody>
                  {h.recentErrors.map((e, i) => (
                    <tr key={`${e.at}-${i}`} className="border-b border-line last:border-0">
                      <td className="px-4 py-2 text-muted font-medium whitespace-nowrap">{timeAgo(e.at)}</td>
                      <td className="px-4 py-2 font-bold" style={{ color: 'var(--danger)' }}>{e.status}</td>
                      <td className="px-4 py-2 font-mono text-[12px] break-all">{e.method} {e.route}</td>
                      <td className="px-4 py-2 text-muted font-medium whitespace-nowrap">{e.ms} ms</td>
                      <td className="px-4 py-2 font-mono text-[11px] text-muted hidden md:table-cell" title="Request id, also in the server log and Sentry">{e.requestId}</td>
                    </tr>
                  ))}
                  {h.recentErrors.length === 0 && (
                    <tr><td className="px-4 py-6 text-center text-muted font-semibold">No failed requests since this instance started.</td></tr>
                  )}
                </tbody>
              </table>
            </div>

            <div className="panel overflow-hidden">
              <div className="px-4 py-3 font-bold border-b border-line">Services</div>
              <ul className="text-[13px]">
                {data.integrations.map((it) => (
                  <li key={it.name} className="px-4 py-2 border-b border-line last:border-0 flex items-center gap-2">
                    <Dot status={it.configured ? 'ok' : 'off'} />
                    <span className="font-semibold flex-1">{it.name}</span>
                    <span className="text-muted font-medium">{it.configured ? (it.note || 'Set up') : 'Not set up'}</span>
                  </li>
                ))}
              </ul>
            </div>
          </div>

          {db && (
            <div className="panel p-4 text-[12.5px] text-muted font-medium">
              Postgres {db.serverVersion} · database {bytes(db.sizeBytes)} · {db.migrationsApplied} migrations, latest {db.latestMigration} ·
              Go {data.build.goVersion} · {data.runtime.goroutines} goroutines · heap {data.runtime.heapMB.toFixed(0)} MB.
              {' '}These numbers cover this API instance since it started. Your uptime monitor watches the API from outside.
            </div>
          )}
        </div>
      )}
    </Shell>
  );
}
