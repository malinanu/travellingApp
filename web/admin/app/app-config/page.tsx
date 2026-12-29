'use client';

// App config: what the traveller app reads from GET /config. Force-update
// versions per store, maintenance mode, feature switches (also enforced by
// the API) and the support and legal links shown in Profile. One form,
// saved as a whole; every save is in the audit log with what changed.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, Headphones, LifeBuoy, MessageCircle, Mic, Power, Smartphone, ToggleLeft } from 'lucide-react';
import { useEffect, useState, type ReactNode } from 'react';
import { BRAND_NAME, errorMessage } from '@spotto/shared';

import Shell, { hasAdminPerm, useMe } from '../../components/shell';
import { InlineErrorBanner } from '../../components/route-status';
import { api } from '../../lib/api';

const RED = '#e11d48';
const AMBER = '#d97706';
const GREEN = '#059669';

// Keep in step with VoiceMaxQuestions* in server/internal/domain/app_config.go.
const VOICE_MIN_QUESTIONS = 1;
const VOICE_MAX_QUESTIONS = 5;
const VOICE_DEFAULT_QUESTIONS = 3;
// Keep in step with AskAgain* in server/internal/domain/app_config.go.
const ASK_SNOOZE_MIN = 1;
const ASK_SNOOZE_MAX = 90;
const ASK_SNOOZE_DEFAULT = 14;
const ASK_MAX_NOT_NOW_MIN = 1;
const ASK_MAX_NOT_NOW_MAX = 10;
const ASK_MAX_NOT_NOW_DEFAULT = 3;

// Keep in step with Guide* in server/internal/domain/guide_proximity.go.
interface GuideProximity { placeRadiusMeters: number; regionRadiusMeters: number; maxWatched: number; cooldownHours: number }
const GUIDE_FIELDS: { key: keyof GuideProximity; label: string; min: number; max: number; def: number }[] = [
  { key: 'placeRadiusMeters', label: 'At a guide place within (metres)', min: 50, max: 2000, def: 300 },
  { key: 'regionRadiusMeters', label: 'Near a guide area within (metres)', min: 100, max: 5000, def: 800 },
  { key: 'maxWatched', label: 'Guides the phone watches when closed', min: 1, max: 10, def: 5 },
  { key: 'cooldownHours', label: 'Ask again about a guide after (hours)', min: 1, max: 168, def: 24 },
];
const GUIDE_DEFAULTS: GuideProximity = { placeRadiusMeters: 300, regionRadiusMeters: 800, maxWatched: 5, cooldownHours: 24 };

interface PlatformConfig { minVersion: string; latestVersion: string; storeUrl: string }
interface AppConfig {
  android: PlatformConfig;
  ios: PlatformConfig;
  updateMessage: string;
  maintenance: { enabled: boolean; message: string; endsAt?: string | null };
  flags: Record<string, boolean>;
  links: { supportEmail: string; supportWhatsApp: string; supportUrl: string; privacyUrl: string; termsUrl: string };
  voiceSearch?: { maxQuestions: number };
  guideProximity?: GuideProximity;
  askAgain?: { notNowSnoozeDays: number; maxNotNow: number };
  updatedAt?: string;
  updatedBy?: string;
}
interface FlagInfo { key: string; label: string; description: string; default: boolean }
interface AppConfigResponse { config: AppConfig; flagCatalog: FlagInfo[] }

export default function AppConfigPage() {
  return (
    <Shell>
      <AppConfigEditor />
    </Shell>
  );
}

// datetime-local wants "YYYY-MM-DDTHH:mm" in local time.
function toLocalInput(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function AppConfigEditor() {
  const { data: me } = useMe();
  const canManage = hasAdminPerm(me, 'app_config.manage');
  const qc = useQueryClient();
  const { data, isLoading, isError } = useQuery<AppConfigResponse>({
    queryKey: ['admin-app-config'],
    queryFn: () => api.get<AppConfigResponse>('/admin/app-config'),
  });

  const [draft, setDraft] = useState<AppConfig | null>(null);
  const [endsAt, setEndsAt] = useState('');
  const [reason, setReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [saved, setSaved] = useState(false);
  useEffect(() => {
    if (data && !draft) {
      setDraft(structuredClone(data.config));
      setEndsAt(toLocalInput(data.config.maintenance.endsAt));
    }
  }, [data, draft]);

  const save = useMutation({
    mutationFn: () => api.put<AppConfigResponse>('/admin/app-config', {
      ...draft,
      maintenance: { ...draft!.maintenance, endsAt: draft!.maintenance.enabled && endsAt ? new Date(endsAt).toISOString() : null },
      reason: reason.trim(),
    }),
    onSuccess: (res) => {
      qc.setQueryData(['admin-app-config'], res);
      setDraft(structuredClone(res.config));
      setEndsAt(toLocalInput(res.config.maintenance.endsAt));
      setReason('');
      setConfirming(false);
      setSaved(true);
    },
    onError: () => setConfirming(false),
  });

  if (isError) return <InlineErrorBanner message="Couldn't load the app config. Try again." />;
  if (isLoading || !data || !draft) return <div className="panel p-10 text-center text-muted font-semibold">Loading…</div>;

  const before = data.config;
  const set = (fn: (c: AppConfig) => void) => {
    const next = structuredClone(draft);
    fn(next);
    setDraft(next);
    setSaved(false);
  };

  // Changes that lock travellers out get spelled out before saving.
  const warnings: string[] = [];
  if (draft.maintenance.enabled && !before.maintenance.enabled) warnings.push('Maintenance mode will cover the whole app for every traveller.');
  for (const [name, p, b] of [['Android', draft.android, before.android], ['iOS', draft.ios, before.ios]] as const) {
    if (p.minVersion && p.minVersion !== b.minVersion) warnings.push(`${name} travellers below version ${p.minVersion} will have to update before they can use the app.`);
  }
  for (const f of data.flagCatalog) {
    if (before.flags[f.key] !== false && draft.flags[f.key] === false) warnings.push(`${f.label} will switch off for everyone, older app versions included.`);
  }
  const dirty = JSON.stringify({ ...draft, updatedAt: undefined, updatedBy: undefined }) !== JSON.stringify({ ...before, updatedAt: undefined, updatedBy: undefined })
    || endsAt !== toLocalInput(before.maintenance.endsAt);

  return (
    <form noValidate className="space-y-4 max-w-3xl" onSubmit={(e) => {
      e.preventDefault();
      if (!canManage || save.isPending) return;
      if (warnings.length && !confirming) { setConfirming(true); return; }
      save.mutate();
    }}>
      <div>
        <h1 className="text-xl font-bold">App config</h1>
        <p className="text-[13px] text-muted font-semibold">
          The traveller app reads this when it opens and when it comes back to the screen. Changes reach every phone within about a minute.
          {before.updatedAt && <> Last saved {new Date(before.updatedAt).toLocaleString()}{before.updatedBy && ` by ${before.updatedBy}`}.</>}
        </p>
      </div>

      <Section icon={<Smartphone size={15} />} title="App versions">
        <p className="text-[12px] text-muted font-semibold mb-3">
          Below the minimum version, the app shows a screen that only lets the traveller update. Below the latest version, it shows a prompt they can skip. Leave a box empty to skip that check.
        </p>
        {(['android', 'ios'] as const).map((k) => (
          <div key={k} className="grid grid-cols-1 sm:grid-cols-[90px_1fr_1fr_2fr] gap-2 items-end mb-3">
            <span className="text-[13px] font-bold pb-2">{k === 'android' ? 'Android' : 'iOS'}</span>
            <Field label="Minimum">
              <input className="input w-full py-1.5" value={draft[k].minVersion} placeholder="1.0.0" disabled={!canManage}
                onChange={(e) => set((c) => { c[k].minVersion = e.target.value; })} />
            </Field>
            <Field label="Latest">
              <input className="input w-full py-1.5" value={draft[k].latestVersion} placeholder="1.2.0" disabled={!canManage}
                onChange={(e) => set((c) => { c[k].latestVersion = e.target.value; })} />
            </Field>
            <Field label="Store link">
              <input className="input w-full py-1.5" value={draft[k].storeUrl} placeholder="https://" disabled={!canManage}
                onChange={(e) => set((c) => { c[k].storeUrl = e.target.value; })} />
            </Field>
          </div>
        ))}
        <Field label="Update message (optional)">
          <input className="input w-full py-1.5" value={draft.updateMessage} maxLength={300} disabled={!canManage}
            placeholder={`A new version of ${BRAND_NAME} is ready, with faster maps.`}
            onChange={(e) => set((c) => { c.updateMessage = e.target.value; })} />
        </Field>
      </Section>

      <Section icon={<Power size={15} />} title="Maintenance mode">
        <Toggle checked={draft.maintenance.enabled} disabled={!canManage} label="Show the maintenance screen"
          onChange={(v) => set((c) => { c.maintenance.enabled = v; })} color={RED} />
        <div className="grid grid-cols-1 sm:grid-cols-[2fr_1fr] gap-2 mt-3">
          <Field label="Message travellers see">
            <input className="input w-full py-1.5" value={draft.maintenance.message} maxLength={300} disabled={!canManage}
              placeholder={`We're upgrading ${BRAND_NAME} and will be back by 3 PM.`}
              onChange={(e) => set((c) => { c.maintenance.message = e.target.value; })} />
          </Field>
          <Field label="Expected back (optional)">
            <input type="datetime-local" className="input w-full py-1.5" value={endsAt} disabled={!canManage || !draft.maintenance.enabled}
              onChange={(e) => { setEndsAt(e.target.value); setSaved(false); }} />
          </Field>
        </div>
        <p className="text-[11.5px] text-muted font-semibold mt-2">
          The app shows the screen and checks again every minute. The API keeps running, so the admin panel, vendor portal and payment webhooks still work.
        </p>
      </Section>

      <Section icon={<ToggleLeft size={15} />} title="Feature switches">
        <p className="text-[12px] text-muted font-semibold mb-2">Switch a feature off if it misbehaves or costs too much. The API refuses it too, so older app versions are covered.</p>
        <div className="space-y-2.5">
          {data.flagCatalog.map((f) => (
            <div key={f.key} className="flex items-start gap-3">
              <Toggle checked={draft.flags[f.key] ?? f.default} disabled={!canManage} label={f.label}
                onChange={(v) => set((c) => { c.flags[f.key] = v; })} color={GREEN} />
              <p className="text-[11.5px] text-muted font-semibold pt-0.5">{f.description}</p>
            </div>
          ))}
        </div>
      </Section>

      <Section icon={<Mic size={15} />} title="Voice search">
        <p className="text-[12px] text-muted font-semibold mb-3">
          After the traveller says what they want, the assistant may ask a few short questions before it shows places. It searches sooner when it already knows enough. Each question is one more AI call, so a lower number costs less.
        </p>
        <Field label={`Most questions before it searches (${VOICE_MIN_QUESTIONS} to ${VOICE_MAX_QUESTIONS})`}>
          <select className="input py-1.5 w-32" disabled={!canManage}
            value={draft.voiceSearch?.maxQuestions || VOICE_DEFAULT_QUESTIONS}
            onChange={(e) => set((c) => { c.voiceSearch = { maxQuestions: Number(e.target.value) }; })}>
            {Array.from({ length: VOICE_MAX_QUESTIONS - VOICE_MIN_QUESTIONS + 1 }, (_, i) => VOICE_MIN_QUESTIONS + i).map((n) => (
              <option key={n} value={n}>{n}{n === VOICE_DEFAULT_QUESTIONS ? ' (default)' : ''}</option>
            ))}
          </select>
        </Field>
        <p className="text-[11.5px] text-muted font-semibold mt-2">Switch the whole feature off under Feature switches.</p>
      </Section>

      <Section icon={<Headphones size={15} />} title="Audio guide nearby prompt">
        <p className="text-[12px] text-muted font-semibold mb-3">
          &ldquo;You&rsquo;re at &hellip; play the audio guide?&rdquo; for travellers who turned on Nearby alerts. A banner while the app is open, a notification when it&rsquo;s closed. The phone works it out; the location isn&rsquo;t sent.
        </p>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          {GUIDE_FIELDS.map((f) => (
            <Field key={f.key} label={`${f.label}, ${f.min} to ${f.max}`}>
              <input type="number" className="input w-32 py-1.5" min={f.min} max={f.max} disabled={!canManage}
                value={draft.guideProximity?.[f.key] || f.def}
                onChange={(e) => set((c) => { c.guideProximity = { ...GUIDE_DEFAULTS, ...c.guideProximity, [f.key]: Number(e.target.value) }; })} />
            </Field>
          ))}
        </div>
        <p className="text-[11.5px] text-muted font-semibold mt-2">Closed-app guides share the phone&rsquo;s limit with saved places (20 on iPhone). Switch the whole feature off under Feature switches.</p>
      </Section>

      <Section icon={<MessageCircle size={15} />} title="Asking skipped questions again">
        <p className="text-[12px] text-muted font-semibold mb-3">
          Travellers who skipped onboarding questions are asked again later, one small prompt at a time (never in their first session, at most one per session).
        </p>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          <Field label={`"Not now" hides a prompt for (days, ${ASK_SNOOZE_MIN} to ${ASK_SNOOZE_MAX})`}>
            <input className="input py-1.5 w-32" type="number" min={ASK_SNOOZE_MIN} max={ASK_SNOOZE_MAX} disabled={!canManage}
              value={draft.askAgain?.notNowSnoozeDays || ASK_SNOOZE_DEFAULT}
              onChange={(e) => set((c) => { c.askAgain = { notNowSnoozeDays: Number(e.target.value), maxNotNow: c.askAgain?.maxNotNow || ASK_MAX_NOT_NOW_DEFAULT }; })} />
          </Field>
          <Field label={`Stop asking after this many "Not now" taps (${ASK_MAX_NOT_NOW_MIN} to ${ASK_MAX_NOT_NOW_MAX})`}>
            <input className="input py-1.5 w-32" type="number" min={ASK_MAX_NOT_NOW_MIN} max={ASK_MAX_NOT_NOW_MAX} disabled={!canManage}
              value={draft.askAgain?.maxNotNow || ASK_MAX_NOT_NOW_DEFAULT}
              onChange={(e) => set((c) => { c.askAgain = { notNowSnoozeDays: c.askAgain?.notNowSnoozeDays || ASK_SNOOZE_DEFAULT, maxNotNow: Number(e.target.value) }; })} />
          </Field>
        </div>
      </Section>

      <Section icon={<LifeBuoy size={15} />} title="Support and legal links">
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          <Field label="Support email">
            <input className="input w-full py-1.5" type="email" value={draft.links.supportEmail} disabled={!canManage}
              onChange={(e) => set((c) => { c.links.supportEmail = e.target.value; })} />
          </Field>
          <Field label="Support WhatsApp (optional)">
            <input className="input w-full py-1.5" value={draft.links.supportWhatsApp} placeholder="+94771234567" disabled={!canManage}
              onChange={(e) => set((c) => { c.links.supportWhatsApp = e.target.value; })} />
          </Field>
          <Field label="Help page (optional)">
            <input className="input w-full py-1.5" value={draft.links.supportUrl} placeholder="https://" disabled={!canManage}
              onChange={(e) => set((c) => { c.links.supportUrl = e.target.value; })} />
          </Field>
          <span />
          <Field label="Privacy policy">
            <input className="input w-full py-1.5" value={draft.links.privacyUrl} placeholder="https://" disabled={!canManage}
              onChange={(e) => set((c) => { c.links.privacyUrl = e.target.value; })} />
          </Field>
          <Field label="Terms of use">
            <input className="input w-full py-1.5" value={draft.links.termsUrl} placeholder="https://" disabled={!canManage}
              onChange={(e) => set((c) => { c.links.termsUrl = e.target.value; })} />
          </Field>
        </div>
        <p className="text-[11.5px] text-muted font-semibold mt-2">Google Play and the App Store both require a working privacy policy link.</p>
      </Section>

      {canManage ? (
        <div className="panel p-4 space-y-3">
          <Field label="Reason (optional, saved in the audit log)">
            <input className="input w-full py-1.5" value={reason} onChange={(e) => setReason(e.target.value)} placeholder="e.g. Release 1.3 is live on both stores" />
          </Field>
          {confirming && (
            <div className="rounded-lg p-3 text-[12.5px] font-semibold" style={{ background: `color-mix(in srgb, ${AMBER} 10%, transparent)` }}>
              <p className="flex items-center gap-1.5 font-bold mb-1" style={{ color: AMBER }}><AlertTriangle size={13} /> Check before you save</p>
              <ul className="list-disc pl-5 space-y-0.5">{warnings.map((w) => <li key={w}>{w}</li>)}</ul>
            </div>
          )}
          {save.isError && <p className="text-[12px] font-semibold" style={{ color: RED }}>{errorMessage(save.error)}</p>}
          {saved && !dirty && <p className="text-[12px] font-semibold flex items-center gap-1.5" style={{ color: GREEN }}><CheckCircle2 size={13} /> Saved. Phones pick it up within about a minute.</p>}
          <div className="flex justify-end gap-2">
            {(dirty || confirming) && (
              <button type="button" className="btn py-1.5 px-3 text-[12px]" onClick={() => {
                setDraft(structuredClone(before)); setEndsAt(toLocalInput(before.maintenance.endsAt)); setConfirming(false); save.reset();
              }}>Discard changes</button>
            )}
            <button type="submit" className={`btn ${confirming ? 'btn-danger' : 'btn-primary'} py-1.5 px-3 text-[12px]`} disabled={!dirty || save.isPending}>
              {save.isPending ? 'Saving…' : confirming ? 'Save anyway' : 'Save app config'}
            </button>
          </div>
        </div>
      ) : (
        <p className="text-[12px] text-muted font-semibold">You can view the app config. Changing it needs the &ldquo;Change app config&rdquo; permission.</p>
      )}
    </form>
  );
}

function Section({ icon, title, children }: { icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <section className="panel p-5">
      <h2 className="font-bold text-[14px] flex items-center gap-2 mb-3">{icon} {title}</h2>
      {children}
    </section>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block">
      <span className="text-[12px] font-bold block mb-1">{label}</span>
      {children}
    </label>
  );
}

function Toggle({ checked, onChange, label, disabled, color }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean; color: string }) {
  return (
    <button type="button" role="switch" aria-checked={checked} disabled={disabled} onClick={() => onChange(!checked)}
      className="flex items-center gap-2 text-[13px] font-bold shrink-0 min-w-[220px] text-left disabled:opacity-60">
      <span className="relative inline-block w-9 h-5 rounded-full transition-colors" style={{ background: checked ? color : 'var(--line)' }}>
        <span className="absolute top-0.5 w-4 h-4 rounded-full bg-white transition-all" style={{ left: checked ? 18 : 2 }} />
      </span>
      {label}
    </button>
  );
}
