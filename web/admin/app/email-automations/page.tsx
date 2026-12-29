'use client';

// Email automations: turn each automatic email on or off, change when the
// scheduled ones go out, and set quiet hours that hold non-urgent email
// until the morning. Security emails (reset and setup links, PINs) are
// always on. Needs email_automation.view; changes need
// email_automation.manage. Every change is in the audit log, and reaches
// the email worker within about a minute.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';
import { PageHeader } from '../../lib/money-ui';
import { errorMessage } from '@spotto/shared';

type Timing = {
  name: string;
  label: string;
  help: string;
  unit: 'hours' | 'hour' | 'weekday';
  default: number;
  min: number;
  max: number;
  value: number;
};
type EmailAutomation = {
  key: string;
  category: 'security' | 'transactional' | 'notification';
  audience: string;
  about: string;
  enabled: boolean;
  canTurnOff: boolean;
  quietHoursApply: boolean;
  timings: Timing[];
  changed: boolean;
  updatedBy?: string;
  updatedAt?: string;
};
type QuietHours = { enabled: boolean; startHour: number; endHour: number; timings: Timing[]; updatedBy?: string; updatedAt?: string };
type AutomationsResponse = { emails: EmailAutomation[]; quietHours: QuietHours };

const QUERY_KEY = ['admin-email-automations'];

const AUDIENCES: { id: string; label: string }[] = [
  { id: 'traveller', label: 'Travellers' },
  { id: 'vendor', label: 'Vendors' },
  { id: 'everyone', label: 'Everyone' },
  { id: 'admin', label: 'Admins & ops' },
];

const CATEGORY: Record<string, { label: string; color: string }> = {
  security: { label: 'Security', color: '#64748b' },
  transactional: { label: 'Transactional', color: '#0e8c8a' },
  notification: { label: 'Notification', color: '#d97706' },
};

const WEEKDAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];
const hourLabel = (h: number) => `${String(h).padStart(2, '0')}:00`;

function errText(e: unknown): string {
  return errorMessage(e, 'Something went wrong. Try again.');
}

export default function EmailAutomationsPage() {
  const { data: me } = useMe();
  const canView = hasAdminPerm(me, 'email_automation.view') || hasAdminPerm(me, 'email_automation.manage');
  const canManage = hasAdminPerm(me, 'email_automation.manage');
  const { data, isLoading, isError } = useQuery<AutomationsResponse>({
    queryKey: QUERY_KEY,
    queryFn: () => api.get<AutomationsResponse>('/admin/email-automations'),
    enabled: canView,
  });

  if (me && !canView) {
    return (
      <Shell>
        <div className="panel p-8 text-center text-muted font-semibold">
          You need the email_automation.view permission to see email automations. Ask a super-admin for access.
        </div>
      </Shell>
    );
  }

  return (
    <Shell>
      <PageHeader
        title="Email automations"
        sub="Turn automatic emails on or off and choose when scheduled ones go out. Times are Sri Lankan time. Security emails (reset links, setup links, PINs) are always on. Changes apply within about a minute."
      />
      {isError && <InlineErrorBanner message="Couldn't load email automations. Try refreshing." />}
      {isLoading && <p className="text-[13px] text-muted font-semibold">Loading…</p>}
      {data && (
        <>
          <QuietHoursPanel quiet={data.quietHours} canManage={canManage} />
          {AUDIENCES.map((a) => {
            const rows = data.emails.filter((e) => e.audience === a.id);
            if (rows.length === 0) return null;
            return (
              <section key={a.id} className="panel p-4 mb-4">
                <h3 className="text-[14px] font-bold mb-2">{a.label}</h3>
                <ul>
                  {rows.map((e) => <EmailRow key={e.key} email={e} canManage={canManage} />)}
                </ul>
              </section>
            );
          })}
          {!canManage && (
            <p className="text-xs text-[var(--muted)] font-medium">You can view these settings; changing them needs email_automation.manage.</p>
          )}
        </>
      )}
    </Shell>
  );
}

/** Replaces one email in the cached list with the saved version. */
function useSaveEmail() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ key, body }: { key: string; body: { enabled?: boolean; timings?: Record<string, number> } }) =>
      api.put<EmailAutomation>(`/admin/email-automations/${encodeURIComponent(key)}`, body),
    onSuccess: (saved) =>
      qc.setQueryData<AutomationsResponse>(QUERY_KEY, (old) =>
        old ? { ...old, emails: old.emails.map((e) => (e.key === saved.key ? saved : e)) } : old),
  });
}

function EmailRow({ email, canManage }: { email: EmailAutomation; canManage: boolean }) {
  const save = useSaveEmail();
  const values = () => Object.fromEntries(email.timings.map((t) => [t.name, String(t.value)]));
  const [draft, setDraft] = useState<Record<string, string>>(values);
  useEffect(() => setDraft(values()), [email]); // eslint-disable-line react-hooks/exhaustive-deps

  const cat = CATEGORY[email.category] ?? { label: email.category, color: '#64748b' };
  const changed = email.timings.some((t) => draft[t.name] !== String(t.value));
  const invalid = email.timings.find((t) => {
    const v = Number(draft[t.name]);
    return !Number.isInteger(v) || v < t.min || v > t.max;
  });
  const switchId = `email-on-${email.key}`;

  return (
    <li className="border-t border-black/[0.06] py-3 first:border-t-0">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex-1 min-w-[240px]">
          <div className="text-[13px] font-semibold text-ink">{email.about}</div>
          <div className="text-[11.5px] text-[var(--muted)] font-medium flex flex-wrap items-center gap-2 mt-0.5">
            <span className="font-mono">{email.key}</span>
            <span className="rounded px-1.5 py-0.5 font-bold" style={{ background: `${cat.color}1a`, color: cat.color }}>{cat.label}</span>
            {email.quietHoursApply && <span>Waits for quiet hours</span>}
            {email.changed && email.updatedAt && (
              <span>Changed {new Date(email.updatedAt).toLocaleString()}{email.updatedBy ? ` by ${email.updatedBy}` : ''}</span>
            )}
          </div>
        </div>
        {email.canTurnOff ? (
          <label htmlFor={switchId} className="flex items-center gap-2 text-[13px] font-semibold">
            <input id={switchId} type="checkbox" className="h-4 w-4" checked={email.enabled}
              disabled={!canManage || save.isPending}
              onChange={(e) => save.mutate({ key: email.key, body: { enabled: e.target.checked } })} />
            {email.enabled ? 'On' : 'Off'}
          </label>
        ) : (
          <span className="text-[12px] text-[var(--muted)] font-semibold">Always on</span>
        )}
      </div>

      {email.timings.length > 0 && (
        <form noValidate className="mt-2 flex flex-wrap items-end gap-3" onSubmit={(ev) => {
          ev.preventDefault();
          if (!canManage || !changed || invalid || save.isPending) return;
          save.mutate({ key: email.key, body: { timings: Object.fromEntries(email.timings.map((t) => [t.name, Number(draft[t.name])])) } });
        }}>
          {email.timings.map((t) => (
            <TimingInput key={t.name} id={`${email.key}-${t.name}`} timing={t} value={draft[t.name] ?? ''}
              disabled={!canManage} onChange={(v) => setDraft({ ...draft, [t.name]: v })} />
          ))}
          {canManage && changed && (
            <button type="submit" className="btn-primary" disabled={!!invalid || save.isPending}>
              {save.isPending ? 'Saving…' : 'Save'}
            </button>
          )}
        </form>
      )}
      {invalid && changed && (
        <p className="text-[12px] font-medium text-rose-500 mt-1" role="alert">{invalid.label} must be between {invalid.min} and {invalid.max}.</p>
      )}
      {save.isError && <p className="text-[12px] font-medium text-rose-500 mt-1" role="alert">{errText(save.error)}</p>}
    </li>
  );
}

function TimingInput({ id, timing, value, disabled, onChange }: {
  id: string; timing: Timing; value: string; disabled: boolean; onChange: (v: string) => void;
}) {
  let control;
  if (timing.unit === 'weekday') {
    control = (
      <select id={id} className="input mt-1 py-1.5" value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
        {WEEKDAYS.map((d, i) => <option key={d} value={String(i + 1)}>{d}</option>)}
      </select>
    );
  } else if (timing.unit === 'hour') {
    control = (
      <select id={id} className="input mt-1 py-1.5" value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
        {Array.from({ length: 24 }, (_, h) => <option key={h} value={String(h)}>{hourLabel(h)}</option>)}
      </select>
    );
  } else {
    control = (
      <input id={id} className="input mt-1 py-1.5 w-24" inputMode="numeric" value={value} disabled={disabled}
        onChange={(e) => onChange(e.target.value.replace(/[^0-9]/g, ''))} />
    );
  }
  return (
    <label htmlFor={id} className="text-xs text-[var(--muted)] font-medium" title={timing.help}>
      {timing.label}{timing.unit === 'hours' ? ` (${timing.min}-${timing.max})` : ''}
      <span className="block">{control}</span>
    </label>
  );
}

function QuietHoursPanel({ quiet, canManage }: { quiet: QuietHours; canManage: boolean }) {
  const qc = useQueryClient();
  const initial = () => ({ enabled: quiet.enabled, startHour: quiet.startHour, endHour: quiet.endHour });
  const [draft, setDraft] = useState(initial);
  useEffect(() => setDraft(initial()), [quiet]); // eslint-disable-line react-hooks/exhaustive-deps

  const save = useMutation({
    mutationFn: (body: { enabled: boolean; startHour: number; endHour: number }) =>
      api.put<QuietHours>('/admin/email-automations/quiet-hours', body),
    onSuccess: (saved) => qc.setQueryData<AutomationsResponse>(QUERY_KEY, (old) => (old ? { ...old, quietHours: saved } : old)),
  });
  const changed = draft.enabled !== quiet.enabled || draft.startHour !== quiet.startHour || draft.endHour !== quiet.endHour;
  const empty = draft.enabled && draft.startHour === draft.endHour;

  return (
    <section className="panel p-4 mb-4">
      <h3 className="text-[14px] font-bold mb-1">Quiet hours</h3>
      <p className="text-[12px] text-muted font-semibold mb-3">
        Notification emails (reports, new-booking and payout notices) that would go out in this window wait until it ends.
        Security and transactional emails always go straight away.
      </p>
      <form noValidate className="flex flex-wrap items-end gap-4" onSubmit={(e) => {
        e.preventDefault();
        if (canManage && changed && !empty && !save.isPending) save.mutate(draft);
      }}>
        <label htmlFor="quiet-on" className="flex items-center gap-2 text-[13px] font-semibold pb-2">
          <input id="quiet-on" type="checkbox" className="h-4 w-4" checked={draft.enabled} disabled={!canManage}
            onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })} />
          Hold notification emails
        </label>
        {(['startHour', 'endHour'] as const).map((field) => (
          <label key={field} htmlFor={`quiet-${field}`} className="text-xs text-[var(--muted)] font-medium">
            {field === 'startHour' ? 'From' : 'Until'}
            <select id={`quiet-${field}`} className="input mt-1 py-1.5 block" value={draft[field]} disabled={!canManage || !draft.enabled}
              onChange={(e) => setDraft({ ...draft, [field]: Number(e.target.value) })}>
              {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{hourLabel(h)}</option>)}
            </select>
          </label>
        ))}
        {canManage && changed && (
          <button type="submit" className="btn-primary" disabled={empty || save.isPending}>
            {save.isPending ? 'Saving…' : 'Save'}
          </button>
        )}
      </form>
      {empty && <p className="text-[12px] font-medium text-rose-500 mt-2" role="alert">Pick different start and end hours.</p>}
      {save.isError && <p className="text-[12px] font-medium text-rose-500 mt-2" role="alert">{errText(save.error)}</p>}
      {quiet.updatedAt && (
        <p className="text-[11.5px] text-[var(--muted)] font-medium mt-2">
          Changed {new Date(quiet.updatedAt).toLocaleString()}{quiet.updatedBy ? ` by ${quiet.updatedBy}` : ''}
        </p>
      )}
    </section>
  );
}
