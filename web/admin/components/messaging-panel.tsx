'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Loader2 } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { AdminMessagingKind, AdminMessagingSettings, MessagingRoute } from '@spotto/shared';
import { useMe } from './shell';
import { api } from '../lib/api';

type Draft = Record<string, { route: MessagingRoute; template: string; templateLang: string }>;

const templateRe = /^[a-z0-9_]{1,512}$/;
const langRe = /^[a-z]{2,3}(_[A-Z]{2})?$/;

function draftFrom(data: AdminMessagingSettings): Draft {
  const d: Draft = {};
  for (const k of data.kinds) d[k.id] = { route: k.route, template: k.template, templateLang: k.templateLang };
  return d;
}

function kindError(k: Draft[string]): string | null {
  if (k.template && !templateRe.test(k.template)) return 'Template names use lower-case letters, digits and underscores.';
  if (k.templateLang && !langRe.test(k.templateLang)) return 'Language is a code like en or en_US.';
  if (k.templateLang && !k.template) return 'Add the template name too.';
  return null;
}

/**
 * WhatsApp beside SMS. SMS is the default and the fallback; WhatsApp only
 * goes out when it's switched on here, the server has the Meta keys, and the
 * message type is routed to it with an approved template. Super-admins
 * change it; other admins see it. Setup steps: docs/whatsapp-setup.md.
 */
export default function MessagingChannelsPanel() {
  const qc = useQueryClient();
  const { data: me } = useMe();
  const { data } = useQuery<AdminMessagingSettings>({
    queryKey: ['admin-messaging'],
    queryFn: () => api.get<AdminMessagingSettings>('/admin/settings/messaging'),
    refetchInterval: 60000,
  });
  const [enabled, setEnabled] = useState(false);
  const [draft, setDraft] = useState<Draft>({});
  useEffect(() => {
    if (data) {
      setEnabled(data.whatsappEnabled);
      setDraft(draftFrom(data));
    }
  }, [data]);

  const save = useMutation({
    mutationFn: () => api.put<AdminMessagingSettings>('/admin/settings/messaging', { whatsappEnabled: enabled, kinds: draft }),
    onSuccess: (saved) => qc.setQueryData(['admin-messaging'], saved),
  });

  if (!data) return (
    <div className="md:col-span-2 rounded-2xl panel p-6 flex items-center justify-center">
      <Loader2 className="h-6 w-6 animate-spin text-[var(--muted)]" />
    </div>
  );

  const canEdit = !!me?.isSuperAdmin;
  const changed = enabled !== data.whatsappEnabled || JSON.stringify(draft) !== JSON.stringify(draftFrom(data));
  const errors = Object.fromEntries(Object.entries(draft).map(([id, k]) => [id, kindError(k)]));
  const hasErrors = Object.values(errors).some(Boolean);
  const p = data.providers;
  const count = (ch: string, st: string) => data.last24h?.[ch]?.[st] ?? 0;

  return (
    <div className="md:col-span-2 rounded-2xl panel p-6">
      <h2 className="text-lg font-semibold text-[color:var(--ink)] mb-2">WhatsApp and SMS</h2>
      <p className="text-sm text-[var(--muted)] mb-4">
        SMS is the default and the backup. A message type goes by WhatsApp only when WhatsApp is on here, the server has
        its Meta keys, and the type is set to WhatsApp with an approved template. If WhatsApp can&apos;t send, SMS goes instead.
      </p>

      <div className="grid grid-cols-2 md:grid-cols-4 gap-3 mb-6 text-sm">
        <Status ok={p.whatsapp} label="WhatsApp keys" hint={p.whatsapp ? 'Set' : 'Not set'} />
        <Status ok={p.whatsappWebhook} label="WhatsApp webhook" hint={p.whatsappWebhook ? 'Set' : 'Not set'} />
        <Status ok={p.textlk} label="text.lk SMS" hint={p.textlk ? 'Set' : 'Not set'} />
        <Status ok={p.twilio} label="Twilio SMS" hint={p.twilio ? 'Set' : 'Not set'} />
      </div>

      <form noValidate onSubmit={(e) => {
        e.preventDefault();
        if (canEdit && changed && !hasErrors && !save.isPending) save.mutate();
      }}>
        <label className="flex items-center gap-3 mb-5">
          <input type="checkbox" className="h-4 w-4" checked={enabled} disabled={!canEdit}
            onChange={(e) => setEnabled(e.target.checked)} />
          <span className="text-sm font-medium text-[color:var(--ink)]">Send by WhatsApp where a message type is set to it</span>
        </label>
        {enabled && !p.whatsapp && (
          <p className="text-sm text-amber-500 mb-4">
            WhatsApp is on, but the server has no Meta keys yet, so everything still goes by SMS.
          </p>
        )}

        <div className="space-y-4">
          {data.kinds.map((k) => (
            <KindRow key={k.id} kind={k} value={draft[k.id]} error={errors[k.id]} canEdit={canEdit}
              envTemplate={p.whatsappDefaultTemplate}
              onChange={(v) => setDraft((d) => ({ ...d, [k.id]: v }))} />
          ))}
        </div>

        <p className="text-xs text-[var(--muted)] mt-5">
          Last 24 hours: WhatsApp {count('whatsapp', 'sent') + count('whatsapp', 'delivered') + count('whatsapp', 'read')} sent,
          {' '}{count('whatsapp', 'read')} read, {count('whatsapp', 'failed')} failed · SMS {count('sms', 'sent')} sent,
          {' '}{count('sms', 'failed')} failed.
        </p>

        <div className="flex items-center justify-end gap-3 mt-4">
          {save.isError && <span className="text-sm font-medium text-rose-400 mr-auto">{(save.error as Error).message}</span>}
          {save.isSuccess && !changed && <span className="text-sm font-medium text-emerald-400 mr-auto">Saved.</span>}
          {canEdit ? (
            <button type="submit" disabled={!changed || hasErrors || save.isPending}
              className="rounded-xl px-5 py-2.5 text-sm font-semibold text-white bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 disabled:cursor-not-allowed">
              {save.isPending ? 'Saving…' : 'Save channels'}
            </button>
          ) : (
            <span className="text-xs text-[var(--muted)] font-medium">Only super-admins can change these settings.</span>
          )}
        </div>
      </form>
    </div>
  );
}

function Status({ ok, label, hint }: { ok: boolean; label: string; hint: string }) {
  return (
    <div className="rounded-xl bg-black/[0.04] px-3 py-2">
      <div className="text-[var(--muted)] text-xs">{label}</div>
      <div className={ok ? 'font-semibold text-emerald-500' : 'font-semibold text-[var(--muted)]'}>{hint}</div>
    </div>
  );
}

function KindRow({ kind, value, error, canEdit, envTemplate, onChange }: {
  kind: AdminMessagingKind;
  value?: Draft[string];
  error: string | null;
  canEdit: boolean;
  envTemplate: boolean;
  onChange: (v: Draft[string]) => void;
}) {
  const v = value ?? { route: 'sms' as MessagingRoute, template: '', templateLang: '' };
  const id = `msg-${kind.id}`;
  const usesEnvDefault = kind.id === 'phone_verification' && !v.template;
  return (
    <div className="rounded-xl border border-black/10 p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="text-sm font-semibold text-[color:var(--ink)]">{kind.label}</div>
          <div className="text-xs text-[var(--muted)]">{kind.description}</div>
        </div>
        <select aria-label={`${kind.label}: channel`} className="input w-auto" disabled={!canEdit} value={v.route}
          onChange={(e) => onChange({ ...v, route: e.target.value as MessagingRoute })}>
          <option value="sms">SMS only</option>
          <option value="whatsapp">WhatsApp, SMS as backup</option>
        </select>
      </div>
      {v.route === 'whatsapp' && (
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 mt-3">
          <label className="md:col-span-2 text-xs text-[var(--muted)]" htmlFor={`${id}-tpl`}>
            Approved WhatsApp template ({kind.templateCategory.toLowerCase()})
            <input id={`${id}-tpl`} className="input mt-1" disabled={!canEdit} value={v.template}
              placeholder={usesEnvDefault ? (envTemplate ? 'Using WHATSAPP_OTP_TEMPLATE' : 'e.g. spotto_verification_code') : 'e.g. spotto_booking_update'}
              onChange={(e) => onChange({ ...v, template: e.target.value.trim() })}
              aria-invalid={!!error} aria-describedby={error ? `${id}-err` : undefined} />
          </label>
          <label className="text-xs text-[var(--muted)]" htmlFor={`${id}-lang`}>
            Language
            <input id={`${id}-lang`} className="input mt-1" disabled={!canEdit} value={v.templateLang} placeholder="en_US"
              onChange={(e) => onChange({ ...v, templateLang: e.target.value.trim() })} />
          </label>
          {error && <p id={`${id}-err`} className="md:col-span-3 text-xs font-medium text-rose-400">{error}</p>}
          {!v.template && !(usesEnvDefault && envTemplate) && (
            <p className="md:col-span-3 text-xs text-amber-500">No template yet, so this still goes by SMS.</p>
          )}
        </div>
      )}
    </div>
  );
}
