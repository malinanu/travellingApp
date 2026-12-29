'use client';

// One travel post in the Content editor. ?id=<post> opens a post; ?type=<type>
// starts a new one, created on its first save. Publishers save drafts and
// send them for review; admins publish (their own posts straight away), send
// a publisher's post back with a note, or take a live post down. An audio
// post's transcript is made after its upload (a Gemini job in the worker); its
// chapters (each with a photo) and corrected lines are edited together on one
// timeline (components/chapters-timeline.tsx) and saved with the post.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertCircle, ArrowLeft, CheckCircle2, Eye, Headphones, ImagePlus, Loader2, Send, Trash2, Upload } from 'lucide-react';
import Link from 'next/link';
import { useRouter, useSearchParams } from 'next/navigation';
import { Suspense, useEffect, useRef, useState, type ReactNode } from 'react';

import {
  resolveMediaUrl, shrinkImage, timeAgo, uploadMedia, validateFile,
  type AudioDepth, type AudioVariant, type ContentChapter, type ContentItem, type ContentTranscript, type ContentType, type ItineraryDay, type StudioTown, FieldError, fieldErrorId, requiredRule, useRequiredFields, errorMessage, UserError,
} from '@spotto/shared';
import { ChaptersTimeline } from '../../../components/chapters-timeline';
import { Field, ItineraryEditor, LinkedPlaces, MarkdownEditor, StatusPill } from '../../../components/content-fields';
import { CONTENT_TYPES, LANGUAGES, contentTypeMeta, formatDuration, languageName } from '../../../components/content-meta';
import { InlineErrorBanner } from '../../../components/route-status';
import Shell, { hasAdminPerm, useMe } from '../../../components/shell';
import { api } from '../../../lib/api';

const RED = '#e11d48';
const GREEN = '#059669';

export default function ContentEditPage() {
  return (
    <Shell>
      <Suspense>
        <Editor />
      </Suspense>
    </Shell>
  );
}

type Form = {
  type: ContentType;
  title: string;
  summary: string;
  body: string;
  audioSeconds: number;
  chapters: ContentChapter[];
  placeIds: string[];
  days: ItineraryDay[];
  /** Comma-separated while editing. */
  tags: string;
  regionId: string;
  language: string;
};

const emptyForm = (type: ContentType): Form => ({
  type, title: '', summary: '', body: '', audioSeconds: 0, chapters: [], placeIds: [], days: [], tags: '', regionId: '', language: 'en',
});

const toForm = (c: ContentItem): Form => ({
  type: c.type, title: c.title, summary: c.summary, body: c.body ?? '', audioSeconds: c.audioSeconds,
  chapters: c.chapters, placeIds: c.placeIds, days: c.days, tags: c.tags.join(', '), regionId: c.regionId ?? '', language: c.language,
});

const toInput = (f: Form) => ({ ...f, tags: f.tags.split(',').map((t) => t.trim()).filter(Boolean) });

const BODY_LABEL: Record<ContentType, { label: string; hint: string }> = {
  audio: { label: 'Description', hint: 'What listeners will hear, shown under the player.' },
  blog: { label: 'Post', hint: '' },
  guide: { label: 'Guide', hint: 'Use ## headings for each section.' },
  itinerary: { label: 'Introduction', hint: 'Who this plan suits, how to get there, what to bring.' },
  tip: { label: 'Tip', hint: 'Keep it short: a few sentences.' },
};

/** "galle-fort_walk v2.mp3" → "Galle fort walk v2": a starting title for an
 * audio post uploaded before it has one, like a video site does. */
function titleFromFileName(name: string): string {
  const t = name.replace(/\.[^.]+$/, '').replace(/[-_.]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 160);
  return t.charAt(0).toUpperCase() + t.slice(1);
}

// A new post is saved as a draft before its first upload, and a draft needs
// a title.
const TITLE_FIRST = 'Add a title first: the post is saved as a draft before the file uploads.';

function readAudioDuration(file: File): Promise<number | null> {
  return new Promise((resolve) => {
    const url = URL.createObjectURL(file);
    const audio = new Audio();
    audio.preload = 'metadata';
    const done = (v: number | null) => {
      URL.revokeObjectURL(url);
      resolve(v);
    };
    audio.onloadedmetadata = () => done(Number.isFinite(audio.duration) ? audio.duration : null);
    audio.onerror = () => done(null);
    audio.src = url;
  });
}

function Editor() {
  const params = useSearchParams();
  const router = useRouter();
  const qc = useQueryClient();
  const { data: me } = useMe();
  const isAdmin = me?.role === 'admin';
  // Admin actions below follow the permission their route checks (server.go).
  const mayPublish = isAdmin && hasAdminPerm(me, 'content.publish');
  const mayUnpublish = isAdmin && hasAdminPerm(me, 'content.unpublish');
  const mayManageAudio = isAdmin && hasAdminPerm(me, 'content.manage_transcripts');
  const [id, setId] = useState<string | null>(params.get('id'));
  const startType = (CONTENT_TYPES.find((t) => t.type === params.get('type'))?.type ?? 'blog') as ContentType;

  const { data: item, isError } = useQuery<ContentItem>({
    queryKey: ['studio-item', id],
    queryFn: () => api.get<ContentItem>(`/studio/content/${encodeURIComponent(id ?? '')}`),
    enabled: !!id,
    // Check on a transcript being made until it's ready.
    refetchInterval: (q) => (['queued', 'working'].includes(q.state.data?.transcript?.status ?? '') ? 15_000 : false),
  });
  const { data: towns = [] } = useQuery<StudioTown[]>({
    queryKey: ['studio-regions'],
    queryFn: () => api.get<StudioTown[]>('/studio/regions'),
    staleTime: 10 * 60_000,
  });

  const [form, setForm] = useState<Form | null>(id ? null : emptyForm(startType));
  const [saved, setSaved] = useState(() => (id ? '' : JSON.stringify(emptyForm(startType))));
  useEffect(() => {
    if (item && !form) {
      const f = toForm(item);
      setForm(f);
      setSaved(JSON.stringify(f));
    }
  }, [item, form]);

  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Which action the error came from: an upload's shows in its own panel.
  const [errorAt, setErrorAt] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [rejecting, setRejecting] = useState(false);
  const [note, setNote] = useState('');
  const noteChecks = useRequiredFields();
  // The post's id as of the latest save. A handler that saves twice (an
  // upload to a new post) must not create it twice while `id` is still the
  // value from before the first save.
  const idRef = useRef(id);
  const audioRef = useRef<HTMLAudioElement>(null);
  const [redoing, setRedoing] = useState(false);
  const [redoError, setRedoError] = useState<string | null>(null);

  // The finished transcript's lines as corrected here, saved with the post.
  // A new or saved transcript (its updatedAt changes) replaces them.
  const done = item?.transcript?.status === 'done' && item.transcript.segments.length > 0 ? item.transcript : undefined;
  const [lineTexts, setLineTexts] = useState<string[]>([]);
  const [linesOf, setLinesOf] = useState<string | null>(null);
  if ((done?.updatedAt ?? null) !== linesOf) {
    setLinesOf(done?.updatedAt ?? null);
    setLineTexts(done?.segments.map((s) => s.text) ?? []);
  }

  if (isError) return <InlineErrorBanner message="Couldn't open this post. It may have been deleted." />;
  if (!form || (id && !item)) return <p className="text-muted font-semibold text-[13px] py-10 text-center">Loading…</p>;

  const status = item?.status ?? 'draft';
  const isOwn = !item || item.authorId === me?.id;
  const editable = isAdmin || status === 'draft' || status === 'rejected' || status === 'archived';
  const formDirty = JSON.stringify(form) !== saved;
  const linesDirty = !!done && lineTexts.some((t, i) => t !== done.segments[i]?.text);
  const dirty = formDirty || linesDirty;
  const meta = contentTypeMeta(form.type);
  const set = (patch: Partial<Form>) => setForm((f) => (f ? { ...f, ...patch } : f));

  const applyItem = (it: ContentItem) => {
    qc.setQueryData(['studio-item', it.id], it);
    const f = toForm(it);
    setForm(f);
    setSaved(JSON.stringify(f));
    qc.invalidateQueries({ queryKey: ['studio-content'] });
  };

  const save = async (override?: Form): Promise<ContentItem> => {
    const body = toInput(override ?? form);
    const current = idRef.current;
    const it = current
      ? await api.put<ContentItem>(`/studio/content/${encodeURIComponent(current)}`, body)
      : await api.post<ContentItem>('/studio/content', body);
    if (!current) {
      idRef.current = it.id;
      setId(it.id);
      window.history.replaceState(null, '', `/content/edit?id=${encodeURIComponent(it.id)}`);
    }
    applyItem(it);
    return it;
  };
  const ensureId = async () => idRef.current ?? (await save()).id;
  // The post (with its chapters), then any corrected transcript lines.
  const saveAll = async () => {
    if (formDirty || !idRef.current) await save();
    if (linesDirty) await saveTranscript(lineTexts.map((t) => t.trim()));
  };

  const run = async (label: string, fn: () => Promise<string | void>) => {
    setBusy(label);
    setError(null);
    setNotice(null);
    try {
      const msg = await fn();
      if (msg) setNotice(msg);
    } catch (e) {
      setError(errorMessage(e, 'Something went wrong. Please try again.'));
      setErrorAt(label);
    } finally {
      setBusy(null);
    }
  };
  const errorIn = (label: string) =>
    error && errorAt === label ? <p className="text-[12px] font-semibold mt-2" style={{ color: RED }}>{error}</p> : null;

  const transition = (label: string, path: string, body?: unknown, done?: string) =>
    run(label, async () => {
      await saveAll();
      applyItem(await api.post<ContentItem>(path.replace(':id', encodeURIComponent(idRef.current ?? '')), body));
      return done;
    });

  const uploadCover = (file: File) =>
    run('cover', async () => {
      const bad = validateFile(file, 'image');
      if (bad) throw new UserError(bad);
      if (!idRef.current && !form.title.trim()) throw new UserError(TITLE_FIRST);
      const pid = await ensureId();
      await uploadMedia(api, file, { ownerType: 'content', ownerId: pid, role: 'cover' });
      await qc.invalidateQueries({ queryKey: ['studio-item', pid] });
    });

  const uploadAudio = (file: File) =>
    run('audio', async () => {
      const bad = validateFile(file, 'audio');
      if (bad) throw new UserError(bad);
      // No title yet: start from the file's name (editable above), so the
      // draft can be saved and the audio attached to it.
      const base = form.title.trim() ? form : { ...form, title: titleFromFileName(file.name) };
      if (!base.title) throw new UserError(TITLE_FIRST);
      const seconds = await readAudioDuration(file);
      const pid = idRef.current ?? (await save(base)).id;
      await uploadMedia(api, file, { ownerType: 'content', ownerId: pid, role: 'audio' });
      const next = { ...base, audioSeconds: seconds ? Math.round(seconds) : base.audioSeconds };
      await save(next);
      await qc.invalidateQueries({ queryKey: ['studio-item', pid] });
      return 'Audio uploaded.';
    });

  // Chapter photos are shrunk first: travellers load them on mobile data.
  const uploadChapterPhoto = async (file: File) => {
    const small = await shrinkImage(file);
    const bad = validateFile(small, 'image');
    if (bad) throw new UserError(bad);
    if (!idRef.current && !form.title.trim()) throw new UserError(TITLE_FIRST);
    const pid = await ensureId();
    const m = await uploadMedia(api, small, { ownerType: 'content', ownerId: pid, role: 'chapter' });
    return m.url;
  };

  const uploadInline = async (file: File) => {
    const bad = validateFile(file, 'image');
    if (bad) throw new UserError(bad);
    if (!idRef.current && !form.title.trim()) throw new UserError(TITLE_FIRST);
    const pid = await ensureId();
    const m = await uploadMedia(api, file, { ownerType: 'content', ownerId: pid, role: 'inline' });
    return m.url;
  };

  const remove = () =>
    run('delete', async () => {
      if (!id) {
        router.push('/content');
        return;
      }
      if (!window.confirm('Delete this post for good? Its files are deleted too.')) return;
      await api.del(`/studio/content/${encodeURIComponent(id)}`);
      qc.invalidateQueries({ queryKey: ['studio-content'] });
      router.push('/content');
    });

  // Transcript changes update the post as loaded, never the form, so unsaved
  // edits to the post survive them.
  const transcriptPath = () => `/studio/content/${encodeURIComponent(idRef.current ?? '')}/transcript`;
  const saveTranscript = async (texts: string[]) => {
    const it = await api.put<ContentItem>(transcriptPath(), { texts });
    qc.setQueryData(['studio-item', it.id], it);
  };
  const redoTranscript = async () => {
    setRedoing(true);
    setRedoError(null);
    try {
      const it = await api.post<ContentItem>(`${transcriptPath()}/retry`);
      qc.setQueryData(['studio-item', it.id], it);
    } catch (e) {
      setRedoError(errorMessage(e, 'Something went wrong. Please try again.'));
    } finally {
      setRedoing(false);
    }
  };
  const transcript = item?.transcript;

  const canPublish = mayPublish && status !== 'published' && (isOwn || status === 'in_review' || status === 'archived');
  const bodyLabel = BODY_LABEL[form.type];

  return (
    <>
      <div className="flex flex-wrap items-center gap-2.5 mb-4">
        <Link href="/content" className="btn py-1.5 px-3 text-[12px] flex items-center gap-1.5"><ArrowLeft size={13} /> All posts</Link>
        <span className="flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11.5px] font-bold" style={{ background: `${meta.color}1a`, color: meta.color }}>
          <meta.icon size={12} /> {meta.label}
        </span>
        <StatusPill status={status} />
        {item?.authorName && isAdmin && !isOwn && <span className="text-[12px] text-muted font-semibold">by {item.authorName}</span>}
        {dirty && editable && <span className="text-[12px] font-semibold" style={{ color: '#c98a00' }}>Unsaved changes</span>}
      </div>

      {status === 'rejected' && item?.reviewNote && (
        <Banner color={RED} title={isOwn ? 'An admin sent this back' : 'Sent back to the author'}>
          &ldquo;{item.reviewNote}&rdquo;{isOwn && ' Make the changes, then send it for review again.'}
        </Banner>
      )}
      {!isAdmin && status === 'in_review' && (
        <Banner color="#c98a00" title="Waiting for review">An admin is checking this post. You can edit it again if they send it back.</Banner>
      )}
      {!isAdmin && status === 'published' && (
        <Banner color={GREEN} title="Live">Travellers can read this now. Ask an admin to take it down if it needs changes.</Banner>
      )}
      {isAdmin && status === 'published' && (
        <Banner color={GREEN} title="Live">Changes you save here show to travellers straight away.</Banner>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-[1fr_330px] gap-5 items-start">
        <div className="space-y-4 min-w-0">
          <div className="panel p-5 space-y-4">
            <input value={form.title} onChange={(e) => set({ title: e.target.value })} disabled={!editable} maxLength={160}
              placeholder={`${meta.label} title`} className="w-full bg-transparent outline-none text-[22px] font-bold" />
            <Field label="Summary" hint="One or two sentences, shown in lists and at the top of the post.">
              <textarea className="input resize-y" rows={2} maxLength={400} disabled={!editable} value={form.summary}
                onChange={(e) => set({ summary: e.target.value })} />
            </Field>
          </div>

          {form.type === 'audio' && (
            <>
              <div className="panel p-5">
                <PanelTitle>Audio file</PanelTitle>
                {item?.audioUrl ? (
                  // No controls: the Chapters & transcript player bar plays it.
                  <audio ref={audioRef} preload="metadata" src={resolveMediaUrl(item.audioUrl)} />
                ) : (
                  <p className="text-[12.5px] text-muted font-semibold mb-2">No file yet. MP3 or M4A, up to 200 MB.</p>
                )}
                <div className="flex flex-wrap items-center gap-3">
                  {editable && (
                    <FilePick accept="audio/mpeg,audio/mp4,audio/x-m4a,audio/aac,.mp3,.m4a" onPick={uploadAudio} busy={busy === 'audio'}
                      label={item?.audioUrl ? 'Replace audio' : 'Upload audio'} icon={<Upload size={13} />} />
                  )}
                  {form.audioSeconds > 0 && <span className="text-[12px] text-muted font-semibold">Length {formatDuration(form.audioSeconds)}</span>}
                  {item?.audioUrl && busy !== 'audio' && (
                    <span className="text-[12px] text-muted font-semibold">Play it in Chapters &amp; transcript below.</span>
                  )}
                  {busy === 'audio' && <span className="text-[12px] text-muted font-semibold">Uploading — large files take a few minutes.</span>}
                </div>
                {errorIn('audio')}
                {item?.audioUrl && busy !== 'audio' && (
                  <TranscriptState transcript={transcript} busy={redoing} error={redoError} onRedo={editable ? redoTranscript : undefined} />
                )}
              </div>
              <div className="panel p-5">
                <PanelTitle>Chapters &amp; transcript</PanelTitle>
                <ChaptersTimeline chapters={form.chapters} onChapters={(chapters) => set({ chapters })}
                  transcript={done} texts={lineTexts} onTexts={setLineTexts}
                  audio={audioRef} hasAudio={!!item?.audioUrl} lengthSec={form.audioSeconds} editable={editable}
                  onUploadPhoto={editable ? uploadChapterPhoto : undefined}
                  onRedo={editable ? redoTranscript : undefined}
                  onSave={() => run('save', async () => { await saveAll(); return 'Saved.'; })}
                  saving={busy === 'save'} dirty={dirty} />
              </div>
              {id && mayManageAudio && (
                <AudioVariantsPanel contentId={id} defaultLang={form.language || 'en'} />
              )}
            </>
          )}

          {form.type === 'guide' && (
            <div className="panel p-5">
              <PanelTitle>Places in this guide</PanelTitle>
              <p className="text-[12px] text-muted font-semibold mb-3">Travellers can open each place in the app.</p>
              <LinkedPlaces ids={form.placeIds} onChange={(placeIds) => set({ placeIds })} disabled={!editable} />
            </div>
          )}

          {form.type === 'itinerary' && (
            <div className="panel p-5">
              <PanelTitle>Day by day</PanelTitle>
              <p className="text-[12px] text-muted font-semibold mb-3">Travellers can add this plan to their trip in the app.</p>
              <ItineraryEditor days={form.days} onChange={(days) => set({ days })} disabled={!editable} />
            </div>
          )}

          <div className="panel p-5">
            <PanelTitle>{bodyLabel.label}</PanelTitle>
            {bodyLabel.hint && <p className="text-[12px] text-muted font-semibold mb-3">{bodyLabel.hint}</p>}
            <MarkdownEditor value={form.body} onChange={(body) => set({ body })} disabled={!editable}
              onUploadImage={editable ? uploadInline : undefined} rows={form.type === 'tip' ? 6 : 18} />
          </div>
        </div>

        <div className="space-y-4 lg:sticky lg:top-0">
          <div className="panel p-5 space-y-2.5">
            <PanelTitle>{isAdmin ? 'Publish' : 'Review'}</PanelTitle>
            {editable && (
              <button className="btn w-full flex items-center justify-center gap-2" disabled={!!busy || (!dirty && !!id)}
                onClick={() => run('save', async () => { await saveAll(); return 'Saved.'; })}>
                {busy === 'save' ? <Loader2 size={14} className="animate-spin" /> : null}
                {status === 'published' ? 'Save changes' : id ? 'Save draft' : 'Create draft'}
              </button>
            )}
            {!isAdmin && editable && (
              <button className="btn btn-primary w-full flex items-center justify-center gap-2" disabled={!!busy}
                onClick={() => transition('submit', '/studio/content/:id/submit', undefined, 'Sent for review. You’ll see here when it’s live or sent back.')}>
                <Send size={14} /> Send for review
              </button>
            )}
            {canPublish && (
              <button className="btn btn-primary w-full flex items-center justify-center gap-2" disabled={!!busy}
                onClick={() => transition('publish', '/admin/content/:id/publish', undefined, 'Live — travellers can read it now.')}>
                <CheckCircle2 size={14} /> {status === 'in_review' ? 'Approve and publish' : 'Publish'}
              </button>
            )}
            {mayPublish && status === 'in_review' && !rejecting && (
              <button className="btn w-full" disabled={!!busy} onClick={() => setRejecting(true)}>Send back with a note</button>
            )}
            {rejecting && (
              <form noValidate className="space-y-2" onSubmit={(e) => {
                e.preventDefault();
                if (busy || !noteChecks.check({ note: requiredRule(note, 'Tell the author what to change') })) return;
                transition('reject', '/admin/content/:id/reject', { note: note.trim() }, 'Sent back to the author.').then(() => { setRejecting(false); setNote(''); });
              }}>
                <textarea autoFocus className="input" rows={3} value={note} {...noteChecks.fieldProps('note')}
                  onChange={(e) => { setNote(e.target.value); if (e.target.value.trim()) noteChecks.clear('note'); }}
                  placeholder="What should the author change?" />
                <FieldError id={fieldErrorId('note')} message={noteChecks.errors.note} />
                <div className="flex gap-2 justify-end">
                  <button type="button" className="btn py-1 px-3 text-[12px]" onClick={() => setRejecting(false)}>Cancel</button>
                  <button type="submit" className="btn btn-danger py-1 px-3 text-[12px]" disabled={!!busy}>Send back</button>
                </div>
              </form>
            )}
            {mayUnpublish && status === 'published' && (
              <button className="btn w-full" disabled={!!busy}
                onClick={() => transition('unpublish', '/admin/content/:id/unpublish', undefined, 'Taken down. Travellers no longer see it.')}>
                Take down
              </button>
            )}
            {busy && busy !== 'save' && busy !== 'cover' && busy !== 'audio' && (
              <p className="text-[12px] text-muted font-semibold flex items-center gap-1.5"><Loader2 size={12} className="animate-spin" /> Working…</p>
            )}
            {notice && <p className="text-[12px] font-semibold flex items-start gap-1.5" style={{ color: GREEN }}><CheckCircle2 size={13} className="mt-[1px] shrink-0" /> {notice}</p>}
            {error && errorAt !== 'audio' && errorAt !== 'cover' && <p className="text-[12px] font-semibold" style={{ color: RED }}>{error}</p>}
            {!isAdmin && (
              <p className="text-[11.5px] text-muted font-semibold pt-1">An admin checks every post before travellers see it.</p>
            )}
          </div>

          {mayPublish && id && item && <PricingPanel item={item} onSaved={applyItem} />}

          <div className="panel p-5 space-y-3.5">
            <PanelTitle>Details</PanelTitle>
            <Field label="Type">
              <select className="input" value={form.type} disabled={!editable} onChange={(e) => set({ type: e.target.value as ContentType })}>
                {CONTENT_TYPES.map((t) => <option key={t.type} value={t.type}>{t.label}</option>)}
              </select>
            </Field>
            <Field label="Town" hint="Travellers near it see the post first.">
              <select className="input" value={form.regionId} disabled={!editable} onChange={(e) => set({ regionId: e.target.value })}>
                <option value="">All of Sri Lanka</option>
                {towns.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
              </select>
            </Field>
            <Field label="Language">
              <select className="input" value={form.language} disabled={!editable} onChange={(e) => set({ language: e.target.value })}>
                {LANGUAGES.map((l) => <option key={l.code} value={l.code}>{l.label}</option>)}
                {!LANGUAGES.some((l) => l.code === form.language) && <option value={form.language}>{form.language}</option>}
              </select>
            </Field>
            <Field label="Tags" hint="Separate with commas, e.g. food, beaches, history.">
              <input className="input" value={form.tags} disabled={!editable} onChange={(e) => set({ tags: e.target.value })} />
            </Field>
          </div>

          <div className="panel p-5">
            <PanelTitle>Cover photo</PanelTitle>
            {item?.coverUrl ? (
              // eslint-disable-next-line @next/next/no-img-element
              <img src={resolveMediaUrl(item.coverUrl)} alt="" className="w-full aspect-[16/9] object-cover rounded-lg mb-3" />
            ) : (
              <div className="w-full aspect-[16/9] rounded-lg mb-3 flex items-center justify-center" style={{ background: `${meta.color}14` }}>
                <meta.icon size={30} style={{ color: meta.color, opacity: 0.55 }} />
              </div>
            )}
            {editable && (
              <FilePick accept="image/jpeg,image/png,image/webp" onPick={uploadCover} busy={busy === 'cover'}
                label={item?.coverUrl ? 'Replace photo' : 'Add a photo'} icon={<ImagePlus size={13} />} />
            )}
            {errorIn('cover')}
            <p className="text-[11.5px] text-muted font-semibold mt-2">A wide photo works best. JPEG, PNG or WebP, up to 8 MB.</p>
          </div>

          {item && (item.publishedAt || item.views > 0) && (
            <div className="panel p-5 text-[12.5px] font-semibold space-y-1.5">
              <PanelTitle>Readers</PanelTitle>
              {item.publishedAt && <p className="text-muted">First published {timeAgo(item.publishedAt)}</p>}
              <p className="flex items-center gap-1.5"><Eye size={13} className="text-muted" /> {item.views.toLocaleString()} views</p>
              {item.type === 'audio' && <p className="flex items-center gap-1.5"><Headphones size={13} className="text-muted" /> {item.plays.toLocaleString()} listens</p>}
            </div>
          )}

          {(isAdmin || editable) && (
            <button className="btn w-full flex items-center justify-center gap-2 text-[12.5px]" style={{ color: RED }} disabled={!!busy} onClick={remove}>
              <Trash2 size={13} /> {id ? 'Delete post' : 'Discard'}
            </button>
          )}
        </div>
      </div>
    </>
  );
}

/** Under the audio player: where the transcript is up to. */
function TranscriptState({ transcript, busy, error, onRedo }: {
  transcript?: ContentTranscript;
  busy: boolean;
  error: string | null;
  /** Unset when the post can't be changed now. */
  onRedo?: () => void;
}) {
  const status = transcript?.status;
  const redo = (label: string) => onRedo && (
    <button type="button" className="btn py-1 px-2.5 text-[11.5px] flex items-center gap-1.5" disabled={busy} onClick={onRedo}>
      {busy && <Loader2 size={11} className="animate-spin" />} {label}
    </button>
  );
  let line: ReactNode;
  if (busy || status === 'queued' || status === 'working') {
    line = (
      <span className="flex items-center gap-1.5 text-muted">
        <Loader2 size={13} className="animate-spin shrink-0" /> Making the transcript… This usually takes a few minutes, and this page updates by itself.
      </span>
    );
  } else if (status === 'done') {
    line = transcript!.segments.length > 0 ? (
      <span className="flex items-center gap-1.5" style={{ color: GREEN }}>
        <CheckCircle2 size={13} className="shrink-0" /> Transcript ready · {languageName(transcript!.language)}{transcript!.edited && ' · corrected'}
      </span>
    ) : (
      <span className="text-muted">No speech was heard in this recording.</span>
    );
  } else if (status === 'failed') {
    line = (
      <span className="flex items-start gap-1.5" style={{ color: RED }}>
        <AlertCircle size={13} className="shrink-0 mt-[2px]" />
        <span>Couldn&rsquo;t make the transcript{transcript!.error ? `: ${transcript!.error}` : '.'}</span>
      </span>
    );
  } else {
    line = <span className="text-muted">No transcript yet.</span>;
  }
  return (
    <div className="mt-3 pt-3 text-[12px] font-semibold space-y-2" style={{ borderTop: '1px solid var(--line)' }}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {line}
        {!busy && status === 'failed' && redo('Try again')}
        {!busy && !status && redo('Make a transcript')}
      </div>
      {error && <p style={{ color: RED }}>{error}</p>}
    </div>
  );
}

/** Paid posts: travellers get the summary, the start of the text and a
 * short audio preview (MP3 or AAC only) until they unlock it. */
function PricingPanel({ item, onSaved }: { item: ContentItem; onSaved: (it: ContentItem) => void }) {
  const [price, setPrice] = useState(String((item.priceMinor ?? 0) / 100));
  const [preview, setPreview] = useState(String(item.previewSeconds ?? 60));
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState('');
  useEffect(() => {
    setPrice(String((item.priceMinor ?? 0) / 100));
    setPreview(String(item.previewSeconds ?? 60));
  }, [item.id, item.priceMinor, item.previewSeconds]);
  const audioPath = (item.audioUrl ?? '').split('?')[0].toLowerCase();
  const noPreview = item.type === 'audio' && !!audioPath && !(audioPath.endsWith('.mp3') || audioPath.endsWith('.aac'));

  async function save() {
    setBusy(true);
    setMsg('');
    try {
      const it = await api.put<ContentItem>(`/admin/content/${encodeURIComponent(item.id)}/pricing`, {
        priceMinor: Math.round(Number(price || 0) * 100), previewSeconds: Math.round(Number(preview || 0)),
      });
      onSaved(it);
      setMsg(it.priceMinor ? 'Saved. Travellers now see a preview and an unlock button.' : 'Saved. Free for everyone.');
    } catch (e) {
      setMsg(errorMessage(e, 'Could not save.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="panel p-5 space-y-3">
      <PanelTitle>Price</PanelTitle>
      <Field label="Price to unlock (LKR, 0 = free)">
        <input className="input" type="number" min={0} step={50} value={price} onChange={(e) => setPrice(e.target.value)} />
      </Field>
      <Field label="Free audio preview (seconds)">
        <input className="input" type="number" min={0} max={600} step={15} value={preview} onChange={(e) => setPreview(e.target.value)} />
      </Field>
      {noPreview && (
        <p className="text-[11.5px] font-semibold" style={{ color: RED }}>
          This audio is M4A, which can&apos;t be previewed. Upload an MP3 to give travellers a free preview.
        </p>
      )}
      <button className="btn w-full" disabled={busy} onClick={save}>{busy ? 'Saving…' : 'Save price'}</button>
      {msg && <p className="text-[12px] font-semibold text-muted">{msg}</p>}
    </div>
  );
}

function PanelTitle({ children }: { children: ReactNode }) {
  return <h2 className="font-bold text-[14px] mb-3">{children}</h2>;
}

function Banner({ color, title, children }: { color: string; title: string; children: ReactNode }) {
  return (
    <div className="rounded-xl px-4 py-3 mb-4" style={{ background: `${color}14`, border: `1px solid ${color}40` }}>
      <p className="font-bold text-[13px]" style={{ color }}>{title}</p>
      <p className="text-[12.5px] font-semibold mt-0.5">{children}</p>
    </div>
  );
}

function FilePick({ accept, onPick, busy, label, icon }: { accept: string; onPick: (f: File) => void; busy: boolean; label: string; icon: ReactNode }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button type="button" className="btn py-1.5 px-3 text-[12px] flex items-center gap-1.5" disabled={busy} onClick={() => input.current?.click()}>
        {busy ? <Loader2 size={13} className="animate-spin" /> : icon} {busy ? 'Uploading…' : label}
      </button>
      <input ref={input} type="file" accept={accept} className="hidden"
        onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ''; if (f) onPick(f); }} />
    </>
  );
}

const DEPTH_OPTIONS: { id: AudioDepth; label: string; hint: string }[] = [
  { id: 'quick', label: 'Quick', hint: '1–2 min highlights' },
  { id: 'standard', label: 'Standard', hint: '3–5 min main guide' },
  { id: 'in_depth', label: 'In-depth', hint: '8+ min full story' },
];

function AudioVariantsPanel({ contentId, defaultLang }: { contentId: string; defaultLang: string }) {
  const qc = useQueryClient();
  const [lang, setLang] = useState(defaultLang || 'en');
  const [depth, setDepth] = useState<AudioDepth>('quick');
  const [audioUrl, setAudioUrl] = useState('');
  const [audioSeconds, setAudioSeconds] = useState(0);
  const [readLaterText, setReadLaterText] = useState('');
  const [busy, setBusy] = useState<'save' | 'tts' | 'upload' | string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);

  const { data: variants = [] } = useQuery<AudioVariant[]>({
    queryKey: ['content-variants', contentId],
    queryFn: () => api.get<AudioVariant[]>(`/admin/content/${contentId}/variants`),
  });

  const refresh = () => qc.invalidateQueries({ queryKey: ['content-variants', contentId] });

  const onUpload = async (file: File) => {
    const bad = validateFile(file, 'audio');
    if (bad) { setErr(bad); return; }
    setBusy('upload');
    setErr(null);
    setMsg(null);
    try {
      const secs = await readAudioDuration(file);
      const uploaded = await uploadMedia(api, file, { ownerType: 'content', ownerId: contentId, role: 'audio' });
      setAudioUrl(uploaded.url);
      if (secs) setAudioSeconds(Math.round(secs));
      setMsg('Audio uploaded — click Save variant to publish.');
    } catch (e) {
      setErr(errorMessage(e, 'Upload failed. Please try again.'));
    } finally {
      setBusy(null);
    }
  };

  const onSaveVariant = async () => {
    setBusy('save');
    setErr(null);
    setMsg(null);
    try {
      await api.put(`/admin/content/${contentId}/variants`, {
        language: lang,
        depth,
        audioUrl,
        audioSeconds,
        readLaterText,
      });
      await refresh();
      setAudioUrl('');
      setAudioSeconds(0);
      setReadLaterText('');
      setMsg(`Saved ${languageName(lang)} · ${depth.replace('_', '-')} variant.`);
    } catch (e) {
      setErr(errorMessage(e, 'Could not save the variant. Please try again.'));
    } finally {
      setBusy(null);
    }
  };

  const onGenerateTts = async () => {
    setBusy('tts');
    setErr(null);
    setMsg(null);
    try {
      await api.post(`/admin/content/${contentId}/tts`, { language: lang, depth });
      await refresh();
      setMsg(`AI voice generated for ${languageName(lang)} · ${depth.replace('_', '-')} (pending review).`);
    } catch (e) {
      setErr(errorMessage(e, 'Couldn’t generate the audio. Please try again.'));
    } finally {
      setBusy(null);
    }
  };

  const onReview = async (variantId: string, status: 'approved' | 'rejected') => {
    setBusy(variantId);
    setErr(null);
    try {
      await api.post(`/admin/content/${contentId}/variants/${variantId}/review`, { status });
      await refresh();
    } catch (e) {
      setErr(errorMessage(e, 'Could not update the variant. Please try again.'));
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="panel p-5">
      <div className="flex items-center justify-between gap-3 mb-3">
        <div>
          <h2 className="text-[14px] font-extrabold">Depth levels, languages &amp; read-later text</h2>
          <p className="text-[12px] text-muted mt-0.5">
            Attach Quick, Standard, or In-depth audio tracks and read-later summaries per language.
          </p>
        </div>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-2 gap-3 mb-3">
        <div>
          <label className="block text-[11.5px] font-bold text-muted mb-1">Language</label>
          <select
            className="input w-full"
            value={lang}
            onChange={(e) => setLang(e.target.value)}
          >
            {LANGUAGES.map((l) => (
              <option key={l.code} value={l.code}>{l.label} ({l.code})</option>
            ))}
          </select>
        </div>
        <div>
          <label className="block text-[11.5px] font-bold text-muted mb-1">Depth level</label>
          <select
            className="input w-full"
            value={depth}
            onChange={(e) => setDepth(e.target.value as AudioDepth)}
          >
            {DEPTH_OPTIONS.map((d) => (
              <option key={d.id} value={d.id}>{d.label} — {d.hint}</option>
            ))}
          </select>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2 mb-3">
        <FilePick
          accept="audio/mpeg,audio/mp4,audio/x-m4a,audio/aac,.mp3,.m4a"
          onPick={onUpload}
          busy={busy === 'upload'}
          label={audioUrl ? 'Replace variant audio' : 'Upload variant audio'}
          icon={<Upload size={13} />}
        />
        {audioSeconds > 0 && (
          <span className="text-[12px] text-muted font-semibold">{formatDuration(audioSeconds)}</span>
        )}
        <button
          type="button"
          className="btn py-1.5 px-3 text-[12px]"
          disabled={!!busy}
          onClick={onGenerateTts}
        >
          {busy === 'tts' ? 'Generating AI voice…' : 'Generate AI voice (TTS)'}
        </button>
      </div>

      <div className="mb-3">
        <label className="block text-[11.5px] font-bold text-muted mb-1">Read-later text (optional)</label>
        <textarea
          className="input w-full min-h-[84px]"
          placeholder="Concise or full text for travellers who prefer reading instead of listening…"
          value={readLaterText}
          onChange={(e) => setReadLaterText(e.target.value)}
        />
      </div>

      <div className="flex items-center gap-3 mb-4">
        <button
          type="button"
          className="btn-primary py-1.5 px-3.5 text-[12.5px]"
          disabled={!!busy || (!audioUrl && !readLaterText.trim())}
          onClick={onSaveVariant}
        >
          {busy === 'save' ? 'Saving…' : 'Save variant'}
        </button>
        {msg && <span className="text-[12px] font-semibold" style={{ color: GREEN }}>{msg}</span>}
        {err && <span className="text-[12px] font-semibold" style={{ color: RED }}>{err}</span>}
      </div>

      {variants.length > 0 && (
        <div className="space-y-2 border-t border-line pt-3">
          {variants.map((v) => (
            <div key={v.id} className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-2 px-3 py-2 text-[12px]">
              <div className="min-w-0">
                <span className="font-bold">{languageName(v.language)}</span>
                <span className="mx-1.5 text-muted">·</span>
                <span className="font-semibold capitalize">{v.depth.replace('_', '-')}</span>
                {v.audioSeconds > 0 && (
                  <span className="ml-2 text-muted">{formatDuration(v.audioSeconds)}</span>
                )}
                {v.isAiVoice && (
                  <span className="ml-2 rounded-full bg-amber-500/15 px-2 py-0.5 text-[10.5px] font-bold text-amber-700">
                    AI voice
                  </span>
                )}
                {v.readLaterText && (
                  <span className="ml-2 text-muted">· Has read-later text</span>
                )}
              </div>
              <div className="flex items-center gap-2">
                <span className="text-[11px] font-bold uppercase text-muted">{v.status.replace('_', ' ')}</span>
                {v.status !== 'approved' && (
                  <button
                    type="button"
                    className="btn py-1 px-2 text-[11px]"
                    disabled={busy === v.id}
                    onClick={() => onReview(v.id, 'approved')}
                  >
                    Approve
                  </button>
                )}
                {v.status !== 'rejected' && (
                  <button
                    type="button"
                    className="btn py-1 px-2 text-[11px]"
                    style={{ color: RED }}
                    disabled={busy === v.id}
                    onClick={() => onReview(v.id, 'rejected')}
                  >
                    Reject
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
