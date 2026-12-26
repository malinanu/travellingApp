'use client';

// Help centre & legal: the FAQ the traveller app and vendor portal show,
// and the versioned Terms of use, Privacy policy and Vendor terms. FAQ
// edits reach the app within a few minutes with no release. Legal
// documents are edited as a draft and published as a new version; older
// versions stay read-only, and publishing new Terms asks every traveller
// (or new Vendor terms, every vendor account) to accept them once.
// API: server/internal/http/help_legal.go.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Eye, EyeOff, Loader2, Pencil, Plus, Trash2, X } from 'lucide-react';
import { useState } from 'react';
import { FieldError, fieldErrorId, formatLocalDateTime, renderMarkdown, requiredRule, useConfirm, useRequiredFields, Drawer } from '@spotto/shared';
import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { MarkdownEditor } from '../../components/content-fields';
import { api } from '../../lib/api';

type Audience = 'traveller' | 'vendor';
type Translation = { question?: string; answer?: string };
type HelpArticle = {
  id: string;
  audience: Audience;
  category: string;
  question: string;
  answer: string;
  sortOrder: number;
  active: boolean;
  translations: Record<string, Translation>;
  updatedAt: string;
};
type HelpPayload = { articles: HelpArticle[]; audiences: Audience[]; locales: string[] };

type LegalDoc = {
  id: string;
  type: string;
  version: number;
  title: string;
  body: string;
  changeNote: string;
  publishedAt: string | null;
  updatedAt: string;
};
type LegalSummary = {
  type: string;
  label: string;
  current: LegalDoc | null;
  draft: LegalDoc | null;
  mustAccept: number;
  accepted: number;
  versions: number;
};

const HELP_KEY = ['admin_help'];
const LEGAL_KEY = ['admin_legal'];
const AUDIENCE_LABELS: Record<Audience, string> = { traveller: 'Traveller app', vendor: 'Vendor portal' };
const LOCALE_LABELS: Record<string, string> = { de: 'German', fr: 'French', nl: 'Dutch', ru: 'Russian', si: 'Sinhala' };
const WHO_ACCEPTS: Record<string, string> = {
  terms: 'Travellers are asked to accept each new version once.',
  vendor_terms: 'Vendor accounts are asked to accept each new version once.',
  privacy: 'Shown in the app and on the website; nobody is asked to accept it.',
};

export default function HelpCentrePage() {
  const { data: me } = useMe();
  const canPublish = hasAdminPerm(me, 'content.publish');
  const [tab, setTab] = useState<'faq' | 'legal'>('faq');

  return (
    <Shell>
      <div className="mb-2">
        <h1 className="text-xl font-bold">Help centre &amp; legal</h1>
        <p className="text-[13px] text-muted mt-1 max-w-2xl">
          The FAQ travellers and vendors see, and the legal documents they agree to. FAQ changes reach the app within a few
          minutes, with no app update.
        </p>
      </div>
      <div className="flex gap-2 my-5" role="tablist">
        {([['faq', 'FAQ'], ['legal', 'Legal documents']] as const).map(([k, label]) => (
          <button key={k} role="tab" aria-selected={tab === k} onClick={() => setTab(k)}
            className={`px-4 py-2 rounded-full text-[13px] font-bold border transition-colors ${
              tab === k ? 'bg-primary text-white border-primary' : 'border-line text-muted hover:text-ink'
            }`}>
            {label}
          </button>
        ))}
      </div>
      {tab === 'faq' ? <FaqTab canPublish={canPublish} /> : <LegalTab canPublish={canPublish} />}
    </Shell>
  );
}

// ---- FAQ ----

function FaqTab({ canPublish }: { canPublish: boolean }) {
  const qc = useQueryClient();
  const { data, error, isLoading } = useQuery<HelpPayload>({ queryKey: HELP_KEY, queryFn: () => api.get<HelpPayload>('/admin/help') });
  const [audience, setAudience] = useState<Audience>('traveller');
  const [editing, setEditing] = useState<HelpArticle | 'new' | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const refresh = () => qc.invalidateQueries({ queryKey: HELP_KEY });

  const list = (data?.articles ?? []).filter((a) => a.audience === audience);
  const save = useMutation({
    mutationFn: (a: HelpArticle) => api.put(`/admin/help/${a.id}`, a),
    onSuccess: () => { setActionError(null); refresh(); },
    onError: (e) => setActionError((e as Error)?.message || 'Something went wrong. Try again.'),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/admin/help/${id}`),
    onSuccess: () => { setActionError(null); refresh(); },
    onError: (e) => setActionError((e as Error)?.message || 'Something went wrong. Try again.'),
  });

  return (
    <>
      {confirmDialog}
      {error && <InlineErrorBanner message="Couldn't load the FAQ." />}
      {actionError && <InlineErrorBanner message={actionError} />}
      <div className="flex flex-wrap items-center justify-between gap-3 mb-4">
        <div className="flex gap-2">
          {(['traveller', 'vendor'] as const).map((a) => (
            <button key={a} onClick={() => setAudience(a)}
              className={`px-3 py-1.5 rounded-full text-[12.5px] font-semibold border ${
                audience === a ? 'bg-accent text-primary border-primary/40' : 'border-line text-muted hover:text-ink'
              }`}>
              {AUDIENCE_LABELS[a]} <span className="opacity-70">({(data?.articles ?? []).filter((x) => x.audience === a).length})</span>
            </button>
          ))}
        </div>
        {canPublish && (
          <button className="btn btn-primary text-sm px-4 py-2 flex items-center gap-1.5" onClick={() => setEditing('new')}>
            <Plus size={14} /> New question
          </button>
        )}
      </div>

      {isLoading ? (
        <div className="flex justify-center p-10"><Loader2 className="animate-spin text-muted" size={24} /></div>
      ) : (
        <div className="panel divide-y divide-line">
          {list.map((a) => (
            <div key={a.id} className={`flex items-start gap-3 p-3 ${a.active ? '' : 'opacity-60'}`}>
              <div className="flex-1 min-w-0">
                <div className="font-bold text-[14px]">{a.question}</div>
                <div className="text-[12px] text-muted truncate">
                  {a.active ? 'Live' : 'Hidden'}
                  {a.category && <> · {a.category}</>}
                  {' · '}order {a.sortOrder}
                  {Object.keys(a.translations ?? {}).length > 0 && <> · translated: {Object.keys(a.translations).join(', ')}</>}
                </div>
              </div>
              {canPublish && (
                <div className="flex gap-1 shrink-0">
                  <IconButton title={a.active ? 'Hide' : 'Show'} disabled={save.isPending} onClick={() => save.mutate({ ...a, active: !a.active })}>
                    {a.active ? <EyeOff size={13} /> : <Eye size={13} />}
                  </IconButton>
                  <IconButton title="Edit" onClick={() => setEditing(a)}><Pencil size={13} /></IconButton>
                  <IconButton title="Delete" disabled={remove.isPending} onClick={async () => {
                    if (await confirm({ title: 'Delete this question?', body: `"${a.question}" is removed from the ${AUDIENCE_LABELS[a.audience].toLowerCase()} for good. Hide it instead to keep it.`, confirmLabel: 'Delete', tone: 'danger' })) {
                      remove.mutate(a.id);
                    }
                  }}>
                    <Trash2 size={13} />
                  </IconButton>
                </div>
              )}
            </div>
          ))}
          {list.length === 0 && (
            <div className="p-6 text-[13px] text-muted">
              No questions yet. {audience === 'vendor' ? 'The vendor portal hides its FAQ until there is one.' : 'The app shows its built-in questions until there is one.'}
            </div>
          )}
        </div>
      )}

      {editing && data && (
        <FaqModal
          article={editing === 'new' ? undefined : editing}
          audience={audience}
          locales={data.locales}
          onClose={() => setEditing(null)}
          onSaved={() => { setEditing(null); refresh(); }}
        />
      )}
    </>
  );
}

function IconButton({ title, onClick, disabled, children }: { title: string; onClick: () => void; disabled?: boolean; children: React.ReactNode }) {
  return (
    <button type="button" title={title} aria-label={title} disabled={disabled} onClick={onClick}
      className="w-8 h-8 rounded bg-bg hover:bg-accent flex items-center justify-center text-muted hover:text-primary transition-colors border border-line disabled:opacity-40 disabled:pointer-events-none">
      {children}
    </button>
  );
}

function FaqModal({ article, audience, locales, onClose, onSaved }: {
  article?: HelpArticle;
  audience: Audience;
  locales: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isNew = !article;
  const [aud, setAud] = useState<Audience>(article?.audience ?? audience);
  const [category, setCategory] = useState(article?.category ?? '');
  const [question, setQuestion] = useState(article?.question ?? '');
  const [answer, setAnswer] = useState(article?.answer ?? '');
  const [sortOrder, setSortOrder] = useState(article?.sortOrder ?? 0);
  const [active, setActive] = useState(article?.active ?? true);
  const [translations, setTranslations] = useState<Record<string, Translation>>(article?.translations ?? {});
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const mutation = useMutation({
    mutationFn: () => {
      const body = { audience: aud, category: category.trim(), question: question.trim(), answer: answer.trim(), sortOrder, active, translations };
      return isNew ? api.post<HelpArticle>('/admin/help', body) : api.put<HelpArticle>(`/admin/help/${article!.id}`, body);
    },
    onSuccess: () => onSaved(),
  });

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 backdrop-blur-sm p-4">
      <div className="bg-surface w-full max-w-2xl rounded-xl shadow-2xl border border-line flex flex-col max-h-full">
        <div className="flex items-center justify-between p-5 border-b border-line shrink-0">
          <h2 className="text-lg font-bold">{isNew ? 'New question' : 'Edit question'}</h2>
          <button onClick={onClose} className="text-muted hover:text-ink" aria-label="Close"><X size={20} /></button>
        </div>
        <form noValidate className="flex flex-col overflow-y-auto p-5 gap-5"
          onSubmit={(e) => {
            e.preventDefault();
            if (mutation.isPending) return;
            if (!check({ faqQ: requiredRule(question, 'Write the question'), faqA: requiredRule(answer, 'Write the answer') })) return;
            mutation.mutate();
          }}>
          {mutation.isError && (
            <div className="bg-red-500/10 text-red-500 p-3 rounded text-sm font-semibold">
              Couldn&apos;t save: {(mutation.error as Error)?.message || 'try again.'}
            </div>
          )}
          <div className="grid grid-cols-2 gap-4">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="faq-aud">Shown in</label>
              <select id="faq-aud" value={aud} onChange={(e) => setAud(e.target.value as Audience)} className="input">
                {(['traveller', 'vendor'] as const).map((a) => <option key={a} value={a}>{AUDIENCE_LABELS[a]}</option>)}
              </select>
            </div>
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="faq-cat">Category (optional)</label>
              <input id="faq-cat" value={category} maxLength={60} className="input" placeholder="e.g. Bookings" onChange={(e) => setCategory(e.target.value)} />
            </div>
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="faq-q">Question</label>
            <input id="faq-q" value={question} maxLength={300} className="input" {...fieldProps('faqQ')}
              onChange={(e) => { setQuestion(e.target.value); if (e.target.value.trim()) clear('faqQ'); }} />
            <FieldError id={fieldErrorId('faqQ')} message={errors.faqQ} />
          </div>
          <div className="flex flex-col gap-1.5">
            <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Answer</label>
            <MarkdownEditor value={answer} rows={8} onChange={(v) => { setAnswer(v); if (v.trim()) clear('faqA'); }} />
            <FieldError id={fieldErrorId('faqA')} message={errors.faqA} />
          </div>
          <div className="grid grid-cols-2 gap-4 items-end">
            <div className="flex flex-col gap-1.5">
              <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="faq-order">Order</label>
              <input id="faq-order" type="number" value={sortOrder} className="input" onChange={(e) => setSortOrder(Number(e.target.value) || 0)} />
              <span className="text-[11px] text-muted">Lower comes first. {isNew && '0 puts it at the end.'}</span>
            </div>
            <label className="flex items-center gap-2 text-[13px] font-semibold pb-6">
              <input type="checkbox" checked={active} onChange={(e) => setActive(e.target.checked)} /> Live (shown to {aud === 'vendor' ? 'vendors' : 'travellers'})
            </label>
          </div>
          <details className="flex flex-col gap-2">
            <summary className="text-[12px] font-bold text-muted uppercase tracking-wide cursor-pointer">Translations (optional)</summary>
            <span className="text-[11px] text-muted">A language left empty shows the English text.</span>
            {locales.map((loc) => (
              <div key={loc} className="grid grid-cols-[80px_1fr] gap-2 mt-2">
                <span className="text-[12px] font-semibold pt-2">{LOCALE_LABELS[loc] ?? loc}</span>
                <div className="flex flex-col gap-1">
                  <input value={translations[loc]?.question ?? ''} maxLength={300} className="input text-[13px]" placeholder="Question"
                    onChange={(e) => setTranslations((t) => ({ ...t, [loc]: { ...t[loc], question: e.target.value } }))} />
                  <textarea value={translations[loc]?.answer ?? ''} rows={3} className="input text-[13px]" placeholder="Answer (Markdown)"
                    onChange={(e) => setTranslations((t) => ({ ...t, [loc]: { ...t[loc], answer: e.target.value } }))} />
                </div>
              </div>
            ))}
          </details>
          <div className="flex justify-end gap-3 mt-2 pt-4 border-t border-line">
            <button type="button" onClick={onClose} className="btn bg-accent text-accent-foreground px-4 py-2 hover:bg-accent/80">Cancel</button>
            <button type="submit" disabled={mutation.isPending} className="btn btn-primary px-4 py-2 flex items-center gap-2">
              {mutation.isPending && <Loader2 size={14} className="animate-spin" />}
              {isNew ? 'Add question' : 'Save changes'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

// ---- Legal ----

function LegalTab({ canPublish }: { canPublish: boolean }) {
  const { data, error, isLoading } = useQuery<{ documents: LegalSummary[] }>({
    queryKey: LEGAL_KEY,
    queryFn: () => api.get<{ documents: LegalSummary[] }>('/admin/legal'),
  });
  const [editing, setEditing] = useState<LegalSummary | null>(null);
  const [history, setHistory] = useState<LegalSummary | null>(null);

  if (isLoading) return <div className="flex justify-center p-10"><Loader2 className="animate-spin text-muted" size={24} /></div>;
  return (
    <>
      {error && <InlineErrorBanner message="Couldn't load the legal documents." />}
      <div className="grid gap-4 md:grid-cols-3">
        {(data?.documents ?? []).map((d) => (
          <div key={d.type} className="panel p-4 flex flex-col gap-2">
            <div className="font-bold text-[15px]">{d.label}</div>
            <div className="text-[12.5px] text-muted">{WHO_ACCEPTS[d.type]}</div>
            {d.current ? (
              <div className="text-[13px]">
                <span className="font-semibold">Version {d.current.version}</span>, published {formatLocalDateTime(d.current.publishedAt ?? undefined)}
                {d.mustAccept > 0 && (
                  <div className="text-[12.5px] text-muted">Accepted by {d.accepted.toLocaleString()} of {d.mustAccept.toLocaleString()} accounts</div>
                )}
              </div>
            ) : (
              <div className="text-[13px] text-muted">Not published yet. The app and website link to the website copy until you publish one.</div>
            )}
            {d.draft && <div className="text-[12.5px] font-semibold text-amber-600">Draft of version {d.draft.version} saved {formatLocalDateTime(d.draft.updatedAt)}</div>}
            <div className="flex flex-wrap gap-2 mt-auto pt-2">
              {canPublish && (
                <button className="btn btn-primary text-[12.5px] px-3 py-1.5" onClick={() => setEditing(d)}>
                  {d.draft ? 'Edit draft' : 'New version'}
                </button>
              )}
              {d.versions > 0 && (
                <button className="btn bg-accent text-accent-foreground text-[12.5px] px-3 py-1.5" onClick={() => setHistory(d)}>Versions</button>
              )}
            </div>
          </div>
        ))}
      </div>
      {editing && <LegalEditor summary={editing} onClose={() => setEditing(null)} />}
      {history && <LegalHistory summary={history} onClose={() => setHistory(null)} />}
    </>
  );
}

function LegalEditor({ summary, onClose }: { summary: LegalSummary; onClose: () => void }) {
  const qc = useQueryClient();
  const start = summary.draft ?? summary.current;
  const [title, setTitle] = useState(start?.title ?? summary.label);
  const [body, setBody] = useState(start?.body ?? '');
  const [changeNote, setChangeNote] = useState(summary.draft?.changeNote ?? '');
  const [hasDraft, setHasDraft] = useState(!!summary.draft);
  const [saved, setSaved] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const nextVersion = summary.draft?.version ?? (summary.current?.version ?? 0) + 1;
  const refresh = () => qc.invalidateQueries({ queryKey: LEGAL_KEY });
  const fail = (e: unknown) => setErr((e as Error)?.message || 'Something went wrong. Try again.');

  const saveDraft = useMutation({
    mutationFn: () => api.put<LegalDoc>(`/admin/legal/${summary.type}/draft`, { title, body, changeNote }),
    onSuccess: () => { setErr(null); setHasDraft(true); setSaved(true); refresh(); },
    onError: fail,
  });
  const publish = useMutation({
    mutationFn: async () => {
      await api.put<LegalDoc>(`/admin/legal/${summary.type}/draft`, { title, body, changeNote });
      return api.post<LegalDoc>(`/admin/legal/${summary.type}/publish`);
    },
    onSuccess: () => { refresh(); onClose(); },
    onError: fail,
  });
  const discard = useMutation({
    mutationFn: () => api.del(`/admin/legal/${summary.type}/draft`),
    onSuccess: () => { refresh(); onClose(); },
    onError: fail,
  });
  const busy = saveDraft.isPending || publish.isPending || discard.isPending;

  return (
    <Drawer open onClose={onClose} width={760} title={`${summary.label}: version ${nextVersion}`}
      subtitle={hasDraft ? 'Draft. Nobody sees it until you publish.' : 'Starts from the current version. Saved as a draft until you publish.'}
      footer={
        <>
          {hasDraft && (
            <button className="btn text-rose-600 border border-line text-[13px] px-3 py-2 mr-auto" disabled={busy} onClick={async () => {
              if (await confirm({ title: 'Discard this draft?', confirmLabel: 'Discard', tone: 'danger' })) discard.mutate();
            }}>Discard draft</button>
          )}
          <button className="btn bg-accent text-accent-foreground text-[13px] px-3 py-2" disabled={busy || !body.trim()} onClick={() => saveDraft.mutate()}>
            {saveDraft.isPending ? 'Saving…' : saved ? 'Saved' : 'Save draft'}
          </button>
          <button className="btn btn-primary text-[13px] px-3 py-2" disabled={busy || !body.trim()} onClick={async () => {
            const asks = summary.type === 'terms' ? ' Every traveller will be asked to accept it the next time they open the app.'
              : summary.type === 'vendor_terms' ? ' Every vendor account will be asked to accept it the next time they open the portal.' : '';
            if (await confirm({
              title: `Publish version ${nextVersion}?`,
              body: `It replaces the current version everywhere. Published versions can't be edited.${asks}`,
              confirmLabel: 'Publish',
            })) publish.mutate();
          }}>
            {publish.isPending ? 'Publishing…' : 'Publish'}
          </button>
        </>
      }>
      {confirmDialog}
      <div className="flex flex-col gap-4">
        {err && <InlineErrorBanner message={err} />}
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="legal-title">Title</label>
          <input id="legal-title" value={title} maxLength={200} className="input" onChange={(e) => { setTitle(e.target.value); setSaved(false); }} />
        </div>
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-bold text-muted uppercase tracking-wide" htmlFor="legal-note">What changed</label>
          <input id="legal-note" value={changeNote} maxLength={500} className="input" placeholder="e.g. Clearer refund rules for bookings"
            onChange={(e) => { setChangeNote(e.target.value); setSaved(false); }} />
          <span className="text-[11px] text-muted">One line, shown with the &quot;we&apos;ve updated our terms&quot; prompt.</span>
        </div>
        <div className="flex flex-col gap-1.5">
          <label className="text-[12px] font-bold text-muted uppercase tracking-wide">Document</label>
          <MarkdownEditor value={body} rows={22} onChange={(v) => { setBody(v); setSaved(false); }} />
        </div>
      </div>
    </Drawer>
  );
}

function LegalHistory({ summary, onClose }: { summary: LegalSummary; onClose: () => void }) {
  const { data, isLoading } = useQuery<{ versions: LegalDoc[] }>({
    queryKey: [...LEGAL_KEY, summary.type],
    queryFn: () => api.get<{ versions: LegalDoc[] }>(`/admin/legal/${summary.type}`),
  });
  const [open, setOpen] = useState<LegalDoc | null>(null);
  return (
    <Drawer open onClose={onClose} width={760} title={`${summary.label}: versions`} subtitle="Published versions are read-only.">
      {isLoading ? <Loader2 className="animate-spin text-muted" size={20} /> : (
        <div className="flex flex-col gap-2">
          {(data?.versions ?? []).map((v) => (
            <div key={v.id} className="panel">
              <button className="w-full text-left p-3 flex items-center gap-2" onClick={() => setOpen(open?.id === v.id ? null : v)}>
                <span className="font-bold text-[13.5px]">Version {v.version}</span>
                <span className="text-[12px] text-muted">
                  {v.publishedAt ? `published ${formatLocalDateTime(v.publishedAt)}` : 'draft'}
                  {v.changeNote && <> · {v.changeNote}</>}
                </span>
              </button>
              {open?.id === v.id && (
                <div className="md px-4 pb-4 border-t border-line pt-3" dangerouslySetInnerHTML={{ __html: renderMarkdown(v.body) }} />
              )}
            </div>
          ))}
        </div>
      )}
    </Drawer>
  );
}
