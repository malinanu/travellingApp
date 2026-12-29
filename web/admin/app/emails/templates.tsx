'use client';

// Email templates (email plan E8): change the wording of the emails the
// platform sends without a deploy. Each email's layout, links, codes and
// tables stay in code; admins edit the named text blocks around them
// (subject, heading, paragraphs, button label, small print, footer), see a
// live preview with made-up data, send a test to their own address, and
// reset or restore an older version. email.view (or email.templates) can
// look; email.templates can change and test-send. Every change is in the
// audit log.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FileText, History, RotateCcw, Save, Send } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';

import { DataTable, Drawer, EmptyState, formatLocalDateTime, useConfirm, errorMessage } from '@spotto/shared';
import { api } from '../../lib/api';
import { Tabs } from '../../lib/money-ui';

type TemplateRow = {
  key: string;
  about: string;
  category: string;
  audience: string;
  version: number;
  edited: boolean;
  editedSlots: number;
  updatedAt?: string;
  updatedByEmail?: string;
};
type Placeholder = { name: string; about: string; sample: string };
type Slot = { name: string; label: string; default: string; multiline: boolean; text: string; edited: boolean };
type Version = {
  version: number;
  blocks: Record<string, string>;
  action: 'edit' | 'reset' | 'restore';
  restoredFrom?: number;
  note?: string;
  createdByEmail?: string;
  createdAt: string;
};
type TemplateDetail = TemplateRow & { placeholders: Placeholder[]; slots: Slot[]; variants?: string[]; versions: Version[] };
type Preview = { label?: string; subject: string; html: string; text: string };

const AUDIENCES: Record<string, string> = { traveller: 'Travellers', vendor: 'Businesses', admin: 'Team', everyone: 'Everyone' };

export default function EmailTemplates({ canEdit }: { canEdit: boolean }) {
  const [selected, setSelected] = useState<string | null>(null);
  const { data = [], isLoading, isError } = useQuery<TemplateRow[]>({
    queryKey: ['admin-email-templates'],
    queryFn: () => api.get<TemplateRow[]>('/admin/email-templates'),
  });

  return (
    <>
      <p className="text-[13px] text-muted font-medium mb-3 max-w-3xl">
        Change the wording of the emails we send. Links, codes and booking details always come from the system, so only the text around them
        is editable. Changes reach new emails within about a minute. Every change is kept, so you can go back to an older version or the default.
      </p>
      {isError && <p className="text-rose-600 text-[13px] font-semibold mb-2">Couldn’t load the email templates.</p>}
      <div className="panel overflow-hidden">
        <DataTable
          loading={isLoading}
          rows={data}
          rowKey={(t) => t.key}
          onRowClick={(t) => setSelected(t.key)}
          empty={<EmptyState icon={<FileText size={30} />} title="No editable emails" body="Editable emails show up here." />}
          columns={[
            {
              key: 'email', header: 'Email', render: (t) => (
                <span>
                  <span className="block font-semibold">{t.about}</span>
                  <span className="block text-[12px] text-muted">{t.key}</span>
                </span>
              ),
            },
            { key: 'audience', header: 'Goes to', render: (t) => AUDIENCES[t.audience] ?? t.audience },
            {
              key: 'wording', header: 'Wording', render: (t) => t.edited
                ? <span className="font-semibold text-accent">Edited ({t.editedSlots} {t.editedSlots === 1 ? 'block' : 'blocks'})</span>
                : <span className="text-muted">Default</span>,
            },
            {
              key: 'changed', header: 'Last change', render: (t) => t.updatedAt
                ? <span className="text-[12px]"><span className="block whitespace-nowrap">{formatLocalDateTime(t.updatedAt)}</span><span className="block text-muted">{t.updatedByEmail}</span></span>
                : <span className="text-muted">—</span>,
            },
          ]}
        />
      </div>
      {selected && <TemplateEditor emailKey={selected} canEdit={canEdit} onClose={() => setSelected(null)} />}
    </>
  );
}

/** Waits for value to stop changing for ms. */
function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

const ACTIONS: Record<Version['action'], string> = { edit: 'Edited', reset: 'Reset to default', restore: 'Restored' };

function TemplateEditor({ emailKey, canEdit, onClose }: { emailKey: string; canEdit: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [confirm, dialog] = useConfirm();
  const [draft, setDraft] = useState<Record<string, string> | null>(null);
  const [note, setNote] = useState('');
  const [variant, setVariant] = useState('0');
  const [view, setView] = useState<'html' | 'text'>('html');
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const { data: t, isError } = useQuery<TemplateDetail>({
    queryKey: ['admin-email-template', emailKey],
    queryFn: () => api.get<TemplateDetail>(`/admin/email-templates/${emailKey}`),
  });

  // The text in use, as loaded; the draft starts from it.
  const saved = useMemo(() => Object.fromEntries((t?.slots ?? []).map((s) => [s.name, s.text])), [t]);
  useEffect(() => { if (t) setDraft(saved); }, [t, saved]);
  const dirty = !!draft && (t?.slots ?? []).some((s) => (draft[s.name] ?? '') !== s.text);

  const debounced = useDebounced(draft, 400);
  const preview = useQuery<{ previews: Preview[] }>({
    queryKey: ['admin-email-template-preview', emailKey, debounced],
    queryFn: () => api.post<{ previews: Preview[] }>(`/admin/email-templates/${emailKey}/preview`, { blocks: debounced }),
    enabled: !!debounced,
    placeholderData: (prev) => prev,
    retry: false,
  });
  const previews = preview.data?.previews ?? [];
  const shown = previews[Number(variant)] ?? previews[0];

  const loaded = (next: TemplateDetail) => {
    qc.setQueryData(['admin-email-template', emailKey], next);
    qc.invalidateQueries({ queryKey: ['admin-email-templates'] });
    setNote('');
  };
  const fail = (e: unknown) => setMessage({ ok: false, text: errorMessage(e) });

  const save = useMutation({
    mutationFn: () => api.put<TemplateDetail>(`/admin/email-templates/${emailKey}`, { baseVersion: t?.version ?? 0, blocks: draft, note }),
    onSuccess: (next) => { loaded(next); setMessage({ ok: true, text: `Saved as version ${next.version}. New emails use it within about a minute.` }); },
    onError: fail,
  });
  const reset = useMutation({
    mutationFn: (why: string) => api.post<TemplateDetail>(`/admin/email-templates/${emailKey}/reset`, { baseVersion: t?.version ?? 0, note: why }),
    onSuccess: (next) => { loaded(next); setMessage({ ok: true, text: 'Back to the default wording.' }); },
    onError: fail,
  });
  const restore = useMutation({
    mutationFn: (v: { version: number; note: string }) =>
      api.post<TemplateDetail>(`/admin/email-templates/${emailKey}/restore`, { baseVersion: t?.version ?? 0, ...v }),
    onSuccess: (next) => { loaded(next); setMessage({ ok: true, text: `Restored. Saved as version ${next.version}.` }); },
    onError: fail,
  });
  const test = useMutation({
    mutationFn: () => api.post<{ sentTo: string }>(`/admin/email-templates/${emailKey}/test`, { blocks: dirty ? draft : null, variant: Number(variant) }),
    onSuccess: (res) => setMessage({ ok: true, text: `Test sent to ${res.sentTo}${dirty ? ' with your unsaved changes' : ''}.` }),
    onError: fail,
  });
  const busy = save.isPending || reset.isPending || restore.isPending;

  const tryClose = async () => {
    if (dirty && !(await confirm({ title: 'Close without saving?', body: 'Your changes to this email will be lost.', confirmLabel: 'Close', tone: 'danger' }))) return;
    onClose();
  };

  return (
    <Drawer
      open
      onClose={tryClose}
      width={1080}
      title={t ? t.about : 'Email template'}
      subtitle={t ? `${t.key} · ${t.version ? `version ${t.version}` : 'default wording'}` : undefined}
      footer={t && canEdit ? (
        <div className="flex flex-col gap-2 w-full">
          {message && <p className={`text-[12px] font-semibold ${message.ok ? 'text-emerald-700' : 'text-rose-600'}`}>{message.text}</p>}
          <div className="flex flex-wrap items-center gap-2">
            <input className="input grow min-w-[200px]" placeholder="What changed (optional, kept with the version)" maxLength={300}
              aria-label="Note for this version" value={note} onChange={(e) => setNote(e.target.value)} />
            <button className="btn btn-primary" disabled={!dirty || busy || preview.isError} onClick={() => { setMessage(null); save.mutate(); }}>
              <Save size={14} /> Save
            </button>
            <button className="btn" disabled={test.isPending || preview.isError} onClick={() => { setMessage(null); test.mutate(); }}>
              <Send size={14} /> Send test to me
            </button>
            <button className="btn" disabled={!t.edited || busy} onClick={async () => {
              const why = await confirm({
                title: 'Go back to the default wording?',
                body: 'Every edited block of this email goes back to the default. The current wording stays in the history, so you can restore it.',
                reasonLabel: 'Why (optional, kept with the version)', confirmLabel: 'Reset to default', tone: 'danger',
              });
              if (typeof why === 'string') { setMessage(null); reset.mutate(why); }
            }}>
              <RotateCcw size={14} /> Reset to default
            </button>
          </div>
        </div>
      ) : undefined}
    >
      {dialog}
      {isError && <p className="text-rose-600 text-[13px] font-semibold">Couldn’t load this email.</p>}
      {!t || !draft ? <div className="h-24 rounded-lg bg-black/5 animate-pulse" /> : (
        <div className="grid lg:grid-cols-2 gap-5">
          <div>
            <p className="text-[12px] text-muted font-medium mb-3">
              Placeholders fill in for each email:{' '}
              {t.placeholders.map((p, i) => (
                <span key={p.name} title={`${p.about} (e.g. ${p.sample})`}>
                  {i > 0 && ', '}<code className="font-mono text-ink">{`{${p.name}}`}</code>
                </span>
              ))}. The subject can only use the placeholders its default has. Leave a blank line between paragraphs.
            </p>
            {t.slots.map((s) => {
              const value = draft[s.name] ?? '';
              const changed = value !== s.default;
              return (
                <label key={s.name} className="block mb-3">
                  <span className="text-[12px] font-extrabold text-muted">
                    {s.label}{changed && <span className="ml-1.5 text-accent">· edited</span>}
                  </span>
                  {s.multiline ? (
                    <textarea className="input min-h-[96px]" maxLength={2000} disabled={!canEdit} value={value}
                      onChange={(e) => setDraft({ ...draft, [s.name]: e.target.value })} />
                  ) : (
                    <input className="input" maxLength={200} disabled={!canEdit} value={value}
                      onChange={(e) => setDraft({ ...draft, [s.name]: e.target.value })} />
                  )}
                  {changed && <span className="block mt-1 text-[11.5px] text-muted">Default: {s.default || '(empty)'}</span>}
                </label>
              );
            })}
            <h4 className="mt-5 mb-2 text-[12px] font-bold uppercase text-muted inline-flex items-center gap-1.5"><History size={13} /> History</h4>
            {t.versions.length === 0 ? (
              <p className="text-[13px] text-muted">Never edited: this email uses the default wording.</p>
            ) : (
              <ul className="divide-y divide-line border border-line rounded-lg">
                {t.versions.map((v, i) => (
                  <li key={v.version} className="flex items-start gap-3 px-3 py-2 text-[12.5px]">
                    <span className="font-bold tabular-nums w-8">v{v.version}</span>
                    <span className="grow">
                      <span className="block font-semibold">
                        {ACTIONS[v.action]}{v.restoredFrom ? ` from v${v.restoredFrom}` : ''}
                        {i === 0 && <span className="ml-1.5 text-accent">· in use</span>}
                      </span>
                      <span className="block text-muted">
                        {formatLocalDateTime(v.createdAt)}{v.createdByEmail ? ` · ${v.createdByEmail}` : ''}
                        {' · '}{Object.keys(v.blocks).length === 0 ? 'default wording' : `${Object.keys(v.blocks).length} edited`}
                      </span>
                      {v.note && <span className="block">“{v.note}”</span>}
                    </span>
                    {canEdit && i > 0 && (
                      <button className="btn !py-1" disabled={busy} onClick={async () => {
                        const why = await confirm({
                          title: `Restore version ${v.version}?`,
                          body: 'Its wording becomes the wording in use, saved as a new version. Nothing in the history is lost.',
                          reasonLabel: 'Why (optional, kept with the version)', confirmLabel: 'Restore',
                        });
                        if (typeof why === 'string') { setMessage(null); restore.mutate({ version: v.version, note: why }); }
                      }}>
                        Restore
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2 mb-2">
              {previews.length > 1 && (
                <Tabs value={variant} onChange={setVariant} options={previews.map((p, i) => ({ id: String(i), label: p.label || `Version ${i + 1}` }))} />
              )}
              <span className="ml-auto">
                <Tabs value={view} onChange={setView} options={[{ id: 'html', label: 'Email' }, { id: 'text', label: 'Plain text' }]} />
              </span>
            </div>
            {preview.isError ? (
              <p className="text-rose-600 text-[13px] font-semibold">{errorMessage(preview.error)}</p>
            ) : !shown ? (
              <div className="h-[520px] rounded-lg bg-black/5 animate-pulse" />
            ) : (
              <>
                <p className="text-[13px] mb-2"><span className="text-muted font-semibold">Subject:</span> <span className="font-semibold">{shown.subject}</span></p>
                {view === 'html' ? (
                  // No scripts, no forms, no same-origin access: the email is shown, never run.
                  <iframe title="Email preview" sandbox="" referrerPolicy="no-referrer" srcDoc={shown.html}
                    className="w-full h-[620px] rounded-lg border border-line bg-white" />
                ) : (
                  <pre className="whitespace-pre-wrap text-[13px] font-mono rounded-lg border border-line p-3">{shown.text}</pre>
                )}
                <p className="mt-2 text-[11.5px] text-muted">Preview with made-up details. Real emails fill in the real business, booking and links.</p>
              </>
            )}
          </div>
        </div>
      )}
    </Drawer>
  );
}
