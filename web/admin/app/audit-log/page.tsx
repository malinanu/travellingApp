'use client';

// Cross-admin history of destructive actions (vendor approve/reject/
// suspend, feed moderation, subscription upgrades, vendor-grant admin
// overrides). Needs audit_log.view, since it names which specific admin did
// what; the details column (reasons, before/after) needs audit_log.inspect,
// and the API leaves metadata out otherwise. Port of the access-grants
// page's flat-table convention.

import { useQuery } from '@tanstack/react-query';
import { timeAgo, type AdminAuditLogEntry, StackTable } from '@spotto/shared';
import { InlineErrorBanner } from '../../components/route-status';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { api } from '../../lib/api';

function targetLabel(e: AdminAuditLogEntry) {
  return e.targetId ? `${e.targetType} · ${e.targetId}` : e.targetType;
}

function Details({ metadata }: { metadata: unknown }) {
  if (!metadata || typeof metadata !== 'object') return <span className="text-muted">—</span>;
  const reason = (metadata as { reason?: unknown }).reason;
  return (
    <div className="space-y-1">
      {typeof reason === 'string' && reason && <p className="text-[12.5px]">&ldquo;{reason}&rdquo;</p>}
      <details>
        <summary className="cursor-pointer text-[12px] text-muted font-semibold">Show all</summary>
        <pre className="mt-1 max-w-md overflow-x-auto whitespace-pre-wrap text-[11.5px]">{JSON.stringify(metadata, null, 2)}</pre>
      </details>
    </div>
  );
}

export default function AuditLogPage() {
  const { data: me } = useMe();
  const canView = hasAdminPerm(me, 'audit_log.view');
  const canInspect = hasAdminPerm(me, 'audit_log.inspect');
  // isPending stays true while the query waits for `me` (disabled) and
  // while it loads, so the empty line only shows for a real empty list.
  const { data: entries = [], isPending, isError, refetch } = useQuery<AdminAuditLogEntry[]>({
    queryKey: ['admin-audit-log'],
    queryFn: () => api.get<AdminAuditLogEntry[]>('/admin/audit-log'),
    enabled: canView,
  });

  if (me && !canView) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the audit trail permission to see this history. A super-admin can grant it in Access control.
        </div>
      </Shell>
    );
  }

  return (
    <Shell>
      {isError && <InlineErrorBanner message="Couldn't load the audit log." onRetry={() => refetch()} />}
      {!isError && <StackTable className="panel overflow-x-auto">
        <table className="w-full text-[13.5px]">
          <thead className="sticky top-0" style={{ background: 'var(--surface)' }}>
            <tr className="text-left border-b border-line">
              <Th>When</Th><Th>Admin</Th><Th>Action</Th><Th>Target</Th>{canInspect && <Th>Details</Th>}
            </tr>
          </thead>
          <tbody>
            {entries.map((e) => (
              <tr key={e.id} className="border-b border-line last:border-0">
                <td className="px-4 py-3 text-muted font-medium whitespace-nowrap">{timeAgo(e.createdAt)}</td>
                <td className="px-4 py-3 font-bold">{e.actorName || e.actorEmail || e.actorId}</td>
                <td className="px-4 py-3 font-mono text-[12.5px]">{e.action}</td>
                <td className="px-4 py-3 text-muted font-medium">{targetLabel(e)}</td>
                {canInspect && <td className="px-4 py-3"><Details metadata={e.metadata} /></td>}
              </tr>
            ))}
            {entries.length === 0 && (
              <tr><td colSpan={canInspect ? 5 : 4} className="px-4 py-8 text-center text-muted font-semibold">{isPending ? 'Loading…' : 'No admin actions recorded yet.'}</td></tr>
            )}
          </tbody>
        </table>
      </StackTable>}
    </Shell>
  );
}

function Th({ children }: { children?: React.ReactNode }) {
  return <th className="px-4 py-3 text-[11px] font-bold uppercase text-muted">{children}</th>;
}
