'use client';

// Admin command-center shell — 232px dark rail (a slide-in drawer below lg) + command bar with KPI
// strip, theme toggle (light/dark CSS vars), real ⌘K search, and a real
// notification bell. Port of AdminApp.jsx. Publishers (accounts an admin
// lets write travel content) get a slimmer shell: only Content and their
// profile, and none of the admin-only data.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity, Banknote, Bell, CalendarCheck, CreditCard, Flag, History, KeyRound, Landmark, LayoutDashboard, Layers, Mail, Map, MapPin, Megaphone, MessageSquare, Moon, Newspaper, Percent, Search, Smartphone, ShieldAlert, ShieldCheck, Shapes, Sparkles, Store, Sun, Tag, UserCheck, Users, LucideIcon,
  ListChecks, BellRing, Compass, MapPinCheck, Route, Wrench, Inbox, Lightbulb, Ticket, LifeBuoy, TrendingUp, Menu, Footprints,
} from 'lucide-react';
import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import { useEffect, useRef, useState } from 'react';

import { formatCurrency, BRAND_NAME } from '@spotto/shared';
import type { AdminKPIs, AdminNotification, AdminOpsAttention, AdminSearchResults, User } from '@spotto/shared';
import { api } from '../lib/api';

// Grouped by job. forPublishers: also shown to publishers, who see nothing
// else. perm: the admin permission the page needs (super-admins hold all),
// mirroring the server's RequireAdminPermission.
type NavGroup = 'Overview' | 'Vendors & hosts' | 'Bookings & money' | 'Growth & content' | 'People & access' | 'Settings';
const NAV_GROUPS: NavGroup[] = ['Overview', 'Vendors & hosts', 'Bookings & money', 'Growth & content', 'People & access', 'Settings'];
type NavItem = { href: string; label: string; icon: LucideIcon; group: NavGroup; superAdminOnly?: boolean; forPublishers?: boolean; perm?: string | string[]; exact?: boolean };
const NAV: NavItem[] = [
  { group: 'Overview', href: '/', label: 'Dashboard', icon: LayoutDashboard, exact: true },
  { group: 'Overview', href: '/metrics', label: 'Investor metrics', icon: TrendingUp, perm: 'metrics.view' },
  { group: 'Vendors & hosts', href: '/queue', label: 'Approval queue', icon: UserCheck, perm: 'queue.view' },
  { group: 'Vendors & hosts', href: '/vendors', label: 'Vendors & hosts', icon: Store, perm: ['vendors.view', 'queue.view'] },
  { group: 'Vendors & hosts', href: '/offers', label: 'Live offers', icon: Tag, perm: 'vendors.view' },
  { group: 'Vendors & hosts', href: '/experiences', label: 'Experiences', icon: Ticket, perm: 'services.view' },
  { group: 'Vendors & hosts', href: '/spots', label: 'Spots', icon: MapPin, perm: 'spots.view' },
  { group: 'Vendors & hosts', href: '/attraction-review', label: 'Attraction review', icon: MapPinCheck, perm: 'spots.view' },
  { group: 'Vendors & hosts', href: '/reports', label: 'User reports', icon: Flag, perm: ['vendors.moderate_reviews', 'content.unpublish'] },
  { group: 'Vendors & hosts', href: '/support', label: 'Support inbox', icon: MessageSquare, perm: 'users.view' },
  { group: 'Bookings & money', href: '/bookings', label: 'Bookings', icon: CalendarCheck, perm: 'bookings.view' },
  { group: 'Bookings & money', href: '/finance', label: 'Finance', icon: Banknote, perm: 'finance.view' },
  { group: 'Bookings & money', href: '/payouts', label: 'Payouts', icon: Landmark, perm: 'finance.view' },
  { group: 'Bookings & money', href: '/commission-rules', label: 'Commission rules', icon: Percent, perm: 'finance.view' },
  { group: 'Bookings & money', href: '/subscriptions', label: 'Vendor subscriptions', icon: CreditCard, perm: 'subscriptions.view' },
  { group: 'Growth & content', href: '/ads', label: 'Ads & brand campaigns', icon: Megaphone, perm: 'ads.view' },
  { group: 'Growth & content', href: '/quests', label: 'Quests', icon: Activity, perm: 'quests' },
  { group: 'Growth & content', href: '/events', label: 'Events', icon: CalendarCheck, perm: 'content.view' },
  { group: 'Growth & content', href: '/push', label: 'Push notifications', icon: Bell, perm: 'push.view' },
  { group: 'Growth & content', href: '/push/log', label: 'Push delivery log', icon: BellRing, perm: 'push.view' },
  { group: 'Growth & content', href: '/broadcasts', label: 'Email broadcasts', icon: Mail, perm: ['email_broadcasts.view', 'email_broadcasts.send'] },
  { group: 'Growth & content', href: '/content', label: 'Content', icon: Newspaper, forPublishers: true },
  { group: 'Growth & content', href: '/discovery', label: 'Discovery', icon: Lightbulb, perm: ['content.view', 'content.publish'] },
  { group: 'Growth & content', href: '/local-guide', label: 'Local Guide', icon: Sparkles, perm: 'local_guide' },
  { group: 'Growth & content', href: '/geo', label: 'Geo-analytics', icon: Map, perm: 'geo' },
  { group: 'Growth & content', href: '/passers-by', label: 'People passing by', icon: Footprints, perm: 'passers_by.view' },
  { group: 'People & access', href: '/users', label: 'Users', icon: Users, perm: 'users.view' },
  { group: 'People & access', href: '/access-control', label: 'Admin access', icon: ShieldCheck, perm: 'access_control.view' },
  { group: 'People & access', href: '/access-grants', label: 'Vendor PIN grants', icon: KeyRound, perm: 'access_grants.view' },
  { group: 'People & access', href: '/audit-log', label: 'Audit log', icon: History, perm: 'audit_log.view' },
  { group: 'People & access', href: '/emails', label: 'Emails', icon: Mail, perm: ['email.view', 'email.templates'] },
  { group: 'People & access', href: '/email-automations', label: 'Email automations', icon: Mail, perm: ['email_automation.view', 'email_automation.manage'] },
  { group: 'People & access', href: '/leads', label: 'Website leads', icon: Inbox, perm: ['leads.view', 'leads.manage'] },
  { group: 'Settings', href: '/categories', label: 'Categories', icon: Shapes, perm: 'categories' },
  { group: 'Settings', href: '/signup-options', label: 'Sign-up options', icon: ListChecks, perm: 'signup_options.view' },
  { group: 'Settings', href: '/help-centre', label: 'Help centre & legal', icon: LifeBuoy, perm: ['content.view', 'content.publish'] },
  { group: 'Settings', href: '/destinations', label: 'Areas', icon: Compass, perm: ['settings.view', 'areas.view', 'areas.manage'] },
  { group: 'Settings', href: '/taxonomy-lists', label: 'Interests & vibe tags', icon: Tag, perm: 'signup_options.view' },
  { group: 'Settings', href: '/tags', label: 'Core Engine tags', icon: Tag, perm: 'tags.view' },
  { group: 'Settings', href: '/traveller-types', label: 'Traveller types', icon: Users, perm: 'settings.view' },
  { group: 'Settings', href: '/trips', label: 'Trips & visitors', icon: Route, perm: 'settings.view' },
  { group: 'Settings', href: '/packages', label: 'Vendor packages', icon: Layers, perm: 'packages.view' },
  { group: 'Settings', href: '/app-config', label: 'App config', icon: Smartphone, perm: 'app_config.view' },
  { group: 'Settings', href: '/system', label: 'System health', icon: Activity, perm: 'system.health' },
  { group: 'Settings', href: '/system/jobs', label: 'Background jobs', icon: Activity, perm: 'jobs.view' },
  { group: 'Settings', href: '/system/processing', label: 'Processing queues', icon: Wrench, perm: 'jobs.view' },
];

/** Whether this admin holds perm: super-admins hold everything; a parent
 * feature ("finance") grants its sub-permissions ("finance.view"). */
// Mirrors hasAdminPermission in server/internal/http/superadmin.go: a feature
// ("queue") covers its sub-permissions ("queue.view"), and any sub-permission
// passes a feature-level check. An array passes when any one of them does,
// like RequireAdminPermission with several names.
export function hasAdminPerm(me: User | undefined, perm: string | string[]): boolean {
  if (!me) return false;
  if (me.isSuperAdmin) return true;
  if (Array.isArray(perm)) return perm.some((p) => hasAdminPerm(me, p));
  const perms = me.adminPermissions ?? [];
  if (perms.includes('*') || perms.includes(perm) || perms.includes(perm.split('.')[0])) return true;
  return perms.some((p) => p.startsWith(`${perm}.`));
}

function matches(n: NavItem, pathname: string) {
  if (n.exact) return pathname === n.href;
  return pathname === n.href || pathname.startsWith(`${n.href}/`);
}

/** The nav item for this page: the longest matching href wins, so
 * /push/log lights up "Push delivery log", not "Push notifications". */
function activeItem(items: NavItem[], pathname: string): NavItem | undefined {
  let best: NavItem | undefined;
  for (const n of items) {
    if (matches(n, pathname) && (!best || n.href.length > best.href.length)) best = n;
  }
  return best;
}

// Reversed small-size cut of the brand symbol (brand/logo/spotto-symbol-small-reversed.svg),
// for the always-dark sidebar and login panel.
export function SpottoMark({ size = 26 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" role="img" aria-label={BRAND_NAME}>
      <path d="M5.42 17.19A10.58 10.58 0 0 1 26.58 17.19Z" fill="#F6B81E" />
      <path d="M3.3 19.05H28.7" stroke="#FBF6ED" strokeWidth="3.22" strokeLinecap="round" />
      <path d="M8.59 23.54H23.41" stroke="#0E8C8A" strokeWidth="3.22" strokeLinecap="round" />
    </svg>
  );
}

export function useMe() {
  return useQuery<User>({
    queryKey: ['admin-me'],
    queryFn: () => api.get<User>('/me'),
    enabled: typeof window !== 'undefined' && !!api.getToken(),
  });
}

/** Admin-only fields on /me about two-step sign-in (see admin_security.go). */
export type AdminTwoFactorState = { adminTwoFactorRequired?: boolean; adminTwoFactorEnforced?: boolean };

/** Pages publishers may open; anything else sends them to Content. */
const PUBLISHER_PATHS = ['/content', '/profile'];

function useKpis(enabled: boolean) {
  return useQuery<AdminKPIs>({
    queryKey: ['admin-kpis'],
    queryFn: () => api.get<AdminKPIs>('/admin/kpis'),
    refetchInterval: 10000,
    enabled,
  });
}

/** Posts waiting for an admin to review them (the Content badge). */
export function useReviewCount(enabled: boolean) {
  return useQuery<{ count: number }>({
    queryKey: ['admin-content-review-count'],
    queryFn: () => api.get<{ count: number }>('/admin/content/review-count'),
    refetchInterval: 30000,
    enabled,
  });
}

/** Live "Needs attention" counts (dashboard tiles and rail badges). The
 * server filters items by the caller's permissions. */
export function useOpsAttention(enabled: boolean) {
  return useQuery<AdminOpsAttention>({
    queryKey: ['admin-ops-attention'],
    queryFn: () => api.get<AdminOpsAttention>('/admin/ops/attention'),
    refetchInterval: 30000,
    enabled,
  });
}

const NOTIF_ICONS: Record<string, LucideIcon> = { UserCheck, ShieldAlert, Smartphone, Activity, Banknote, Mail, MessageSquare, Flag, Bell };
// Each bucket id from Store.AdminNotifications routes to the page where an
// admin actually resolves it.
const NOTIF_TARGET: Record<string, string> = {
  'pending-vendors': '/queue',
  'bad-review-vendors': '/geo',
  'phone-codes': '/',
};

function toneStyle(tone: string) {
  if (tone === 'sun') return { background: 'rgba(246,184,30,0.16)', color: '#c98a00' };
  if (tone === 'muted') return { background: 'rgba(255,255,255,0.06)', color: 'var(--muted)' };
  if (tone === 'danger') return { background: 'rgba(220,38,38,0.12)', color: '#dc2626' };
  return { background: 'var(--accent-tint)', color: 'var(--accent)' };
}

function AdminNotificationBell() {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const qc = useQueryClient();
  const { data: notifs = [] } = useQuery<AdminNotification[]>({
    queryKey: ['admin-notifications'],
    queryFn: () => api.get<AdminNotification[]>('/admin/notifications'),
    refetchInterval: 15000,
  });
  const unread = notifs.filter((n) => n.unread).length;

  useEffect(() => {
    const onDoc = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, []);

  const markAll = async () => {
    await api.post('/admin/notifications/read');
    qc.invalidateQueries({ queryKey: ['admin-notifications'] });
  };

  return (
    <div className="relative" ref={ref}>
      <button
        aria-label="Notifications"
        onClick={() => setOpen((o) => !o)}
        className="tap relative w-9 h-9 rounded-lg flex items-center justify-center border border-line bg-bg text-ink-soft"
      >
        <Bell size={16} />
        {unread > 0 && (
          <span className="absolute top-1.5 right-2 w-2 h-2 rounded-full" style={{ background: 'var(--accent)', boxShadow: '0 0 0 2px var(--bg)' }} />
        )}
      </button>
      {open && (
        <div className="fixed left-3 right-3 top-[62px] sm:absolute sm:left-auto sm:right-0 sm:top-auto sm:mt-2 sm:w-[340px] rounded-xl overflow-hidden z-40"
          style={{ background: 'var(--surface)', border: '1px solid var(--line)', boxShadow: '0 24px 50px -20px rgba(0,0,0,0.35)' }}>
          <div className="flex items-center gap-2 px-4 py-3 border-b border-line">
            <span className="font-bold text-[13.5px]">Notifications</span>
            {unread > 0 && (
              <button onClick={markAll} className="ml-auto text-[12px] font-bold" style={{ color: 'var(--accent)' }}>Mark all read</button>
            )}
          </div>
          <div className="max-h-[min(360px,calc(100dvh-140px))] overflow-y-auto overscroll-contain">
            {notifs.length === 0 && (
              <p className="px-4 py-6 text-[13px] text-muted font-semibold">Nothing needs attention right now.</p>
            )}
            {notifs.map((n, i) => {
              const NIcon = NOTIF_ICONS[n.icon] ?? Bell;
              return (
                <button key={n.id} onClick={() => { setOpen(false); router.push(n.href ?? NOTIF_TARGET[n.id] ?? '/queue'); }}
                  className="w-full flex items-start gap-3 px-4 py-3 min-h-11 text-left transition-colors"
                  style={{ borderTop: i ? '1px solid var(--line)' : 'none' }}>
                  <span className="w-9 h-9 rounded-lg flex items-center justify-center shrink-0" style={toneStyle(n.tone)}>
                    <NIcon size={16} />
                  </span>
                  <span className="flex-1 min-w-0">
                    <span className="block text-[13px] font-bold leading-snug">{n.title}</span>
                    <span className="block text-[12px] text-muted font-medium mt-0.5">{n.sub}</span>
                    <span className="block text-[10.5px] text-muted font-semibold mt-1">{n.time}</span>
                  </span>
                  {n.unread && <span className="w-2 h-2 rounded-full shrink-0 mt-1.5" style={{ background: 'var(--accent)' }} />}
                </button>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

function useTheme() {
  const [theme, setTheme] = useState<'light' | 'dark'>('light');
  useEffect(() => {
    const saved = (localStorage.getItem('spotto_admin_theme') as 'light' | 'dark') || 'light';
    setTheme(saved);
  }, []);
  const toggle = () => {
    const next = theme === 'light' ? 'dark' : 'light';
    setTheme(next);
    document.documentElement.dataset.theme = next;
    localStorage.setItem('spotto_admin_theme', next);
  };
  return { theme, toggle };
}

function Rail({ pending, isAdmin, className = 'hidden lg:flex', onNavigate, top }: { pending: number; isAdmin: boolean; className?: string; onNavigate?: () => void; top?: React.ReactNode }) {
  const pathname = usePathname();
  const { data: me } = useMe();
  const { data: review } = useReviewCount(isAdmin);
  const { data: ops } = useOpsAttention(isAdmin);
  const visibleNav = NAV.filter((n) => (isAdmin ? (!n.superAdminOnly || me?.isSuperAdmin) && (!n.perm || hasAdminPerm(me, n.perm)) : n.forPublishers));
  const activeHref = activeItem(visibleNav, pathname)?.href;
  const badge: Record<string, number> = { '/queue': pending, '/content': review?.count ?? 0 };
  // Ops items each name the page that resolves them; scheduled pushes are
  // news, not work, so they don't badge the rail.
  for (const it of ops?.items ?? []) {
    if (it.tone === 'info') continue;
    badge[it.href] = (badge[it.href] ?? 0) + it.count;
  }
  return (
    <aside className={`w-[232px] shrink-0 flex-col overflow-y-auto ${className}`} style={{ background: '#103d3a', borderRight: '1px solid rgba(255,255,255,0.06)' }}>
      <div className="flex items-center gap-2.5 px-5 h-[58px]" style={{ borderBottom: '1px solid rgba(255,255,255,0.06)' }}>
        <SpottoMark size={26} />
        <div className="leading-none">
          <p className="font-bold text-[16px] tracking-tight text-white">{BRAND_NAME}</p>
          <p className="text-[9.5px] font-bold uppercase tracking-[0.18em] mt-0.5" style={{ color: 'var(--accent)' }}>
            Command Center
          </p>
        </div>
      </div>

      {top}
      <nav className="flex-1 px-3 py-3">
        {NAV_GROUPS.map((group) => {
          const items = visibleNav.filter((n) => n.group === group);
          if (!items.length) return null;
          return (
            <div key={group} className="mb-3">
              <p className="px-3 pb-1.5 text-[10px] font-bold uppercase tracking-[0.15em]" style={{ color: 'rgba(255,255,255,0.3)' }}>
                {isAdmin ? group : 'Publishing'}
              </p>
              <div className="space-y-0.5">
                {items.map((n) => {
                  const on = n.href === activeHref;
                  const Icon = n.icon;
                  return (
                    <Link
                      key={n.href}
                      href={n.href}
                      onClick={onNavigate}
                      className="w-full flex items-center gap-3 rounded-lg px-3 py-2 min-h-11 lg:min-h-0 transition-all"
                      style={{
                        background: on ? 'rgba(255,255,255,0.07)' : 'transparent',
                        color: on ? '#fff' : 'rgba(255,255,255,0.55)',
                        boxShadow: on ? 'inset 2px 0 0 var(--accent)' : 'none',
                      }}
                    >
                      <Icon size={17} strokeWidth={on ? 2.4 : 2} style={{ color: on ? 'var(--accent)' : 'inherit' }} />
                      <span className="font-semibold text-[13px]">{n.label}</span>
                      {(badge[n.href] ?? 0) > 0 && (
                        <span className="ml-auto rounded-full px-1.5 py-0.5 text-[10px] font-bold text-white" style={{ background: 'var(--accent)' }}>
                          {badge[n.href]}
                        </span>
                      )}
                    </Link>
                  );
                })}
              </div>
            </div>
          );
        })}
      </nav>

      <div className="p-3">
        <div className="rounded-lg p-3" style={{ background: 'rgba(255,255,255,0.04)' }}>
          <p className="flex items-center gap-2 text-[11px] font-bold" style={{ color: '#16a34a' }}>
            <Activity size={13} /> All systems operational
          </p>
          <p className="text-[10.5px] font-medium mt-1" style={{ color: 'rgba(255,255,255,0.4)' }}>
            API live · Postgres connected
          </p>
        </div>
      </div>
    </aside>
  );
}

function resultRoute(kind: 'vendor' | 'subscription', status?: string, id?: string): string {
  // Non-pending vendors used to route to /geo, which silently drops any
  // vendor without coordinates — /vendors always has a row for them.
  let route = '/subscriptions';
  if (kind === 'vendor') route = status === 'pending' ? '/queue' : '/vendors';
  return id ? `${route}?id=${id}` : route;
}

/** inline: the phone copy inside the nav drawer, full width with its
 * results below it rather than in a floating box, and no ⌘K shortcut. */
function CommandSearch({ inline = false, onNavigate }: { inline?: boolean; onNavigate?: () => void } = {}) {
  const router = useRouter();
  const [q, setQ] = useState('');
  const [debouncedQ, setDebouncedQ] = useState('');
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const t = setTimeout(() => setDebouncedQ(q), 300);
    return () => clearTimeout(t);
  }, [q]);

  const enabled = debouncedQ.trim().length >= 2;
  const { data: results } = useQuery<AdminSearchResults>({
    queryKey: ['admin-search', debouncedQ],
    queryFn: () => api.get<AdminSearchResults>(`/admin/search?q=${encodeURIComponent(debouncedQ)}`),
    enabled,
  });

  useEffect(() => {
    const onDoc = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (!inline && (e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        inputRef.current?.focus();
        setOpen(true);
      }
    };
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDoc);
      document.removeEventListener('keydown', onKey);
    };
  }, [inline]);

  const go = (path: string) => {
    setOpen(false);
    onNavigate?.();
    router.push(path);
  };

  const showDropdown = open && enabled;
  const hasResults = !!results && (results.vendors.length + results.subscriptions.length) > 0;

  return (
    <div className="relative" ref={ref}>
      <div className={`flex items-center gap-2 rounded-lg px-3 py-1.5 ${inline ? 'w-full min-h-11' : 'w-[220px] lg:w-[280px]'}`} style={{ background: 'var(--bg)', border: '1px solid var(--line)' }}>
        <Search size={16} className="text-muted" />
        <input
          ref={inputRef}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onFocus={() => setOpen(true)}
          placeholder="Search vendors, subscriptions…"
          aria-label="Search vendors and subscriptions"
          type="search"
          className="bg-transparent outline-none text-[13px] font-medium w-full min-w-0"
          style={{ color: 'var(--ink)' }}
        />
        {!inline && <kbd className="text-[10px] font-mono rounded px-1 py-0.5" style={{ background: 'var(--surface)', border: '1px solid var(--line)', color: 'var(--muted)' }}>
          ⌘K
        </kbd>}
      </div>
      {showDropdown && (
        <div className={`${inline ? 'mt-2 w-full' : 'absolute left-0 top-full mt-2 w-[380px] max-w-[calc(100vw-2rem)]'} rounded-xl overflow-hidden z-40`}
          style={{ background: 'var(--surface)', border: '1px solid var(--line)', boxShadow: '0 24px 50px -20px rgba(0,0,0,0.35)' }}>
          {!hasResults && (
            <p className="px-4 py-5 text-[13px] text-muted font-semibold">
              {results ? 'No matches.' : 'Searching…'}
            </p>
          )}
          {results && results.vendors.length > 0 && (
            <ResultGroup label="Vendors">
              {results.vendors.map((v) => (
                <ResultRow key={v.id} title={v.name} sub={`${v.category} · ${v.town}`} onClick={() => go(resultRoute('vendor', v.status, v.id))} />
              ))}
            </ResultGroup>
          )}
          {results && results.subscriptions.length > 0 && (
            <ResultGroup label="Subscriptions">
              {results.subscriptions.map((s) => (
                <ResultRow key={s.id} title={s.vendor} sub={`${s.tier} · ${s.state}`} onClick={() => go(resultRoute('subscription', undefined, String(s.id)))} />
              ))}
            </ResultGroup>
          )}
        </div>
      )}
    </div>
  );
}

function ResultGroup({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="border-b border-line last:border-0">
      <p className="px-4 pt-2.5 pb-1 text-[10px] font-bold uppercase tracking-wide text-muted">{label}</p>
      {children}
    </div>
  );
}

function ResultRow({ title, sub, onClick }: { title: string; sub?: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="w-full text-left px-4 py-2 transition-colors hover:bg-[color:var(--bg)]">
      <span className="block text-[13px] font-bold truncate">{title}</span>
      {sub && <span className="block text-[11.5px] text-muted font-medium truncate">{sub}</span>}
    </button>
  );
}

function CommandBar({ title, isAdmin, navOpen, onMenu }: { title: string; isAdmin: boolean; navOpen: boolean; onMenu: () => void }) {
  const router = useRouter();
  const { data: kpis } = useKpis(isAdmin);
  const { data: me } = useMe();
  const { theme, toggle } = useTheme();

  const strip = [
    { label: 'Pending approvals', value: kpis?.pendingVendors ?? '—' },
    { label: 'Active subs', value: kpis?.activeSubs ?? '—' },
    { label: 'Platform MRR', value: kpis ? formatCurrency(kpis.mrr) : '—' },
  ];

  return (
    <header className="flex items-center gap-2 sm:gap-4 px-3 sm:px-5 h-[58px] shrink-0" style={{ background: 'var(--surface)', borderBottom: '1px solid var(--line)' }}>
      <button
        type="button"
        aria-label={navOpen ? 'Close navigation' : 'Open navigation'}
        aria-expanded={navOpen}
        aria-controls="admin-nav-drawer"
        onClick={onMenu}
        className="lg:hidden w-11 h-11 -ml-1.5 rounded-lg flex items-center justify-center text-ink-soft shrink-0"
      >
        <Menu size={20} />
      </button>
      <h1 className="font-bold text-[15px] flex-1 min-w-0 truncate lg:whitespace-normal lg:flex-none lg:w-[180px] lg:shrink-0">{title}</h1>
      {isAdmin && <div className="hidden md:block"><CommandSearch /></div>}

      <div className="shrink-0 lg:shrink lg:flex-1 flex items-center justify-end gap-2 sm:gap-3 lg:gap-6">
        {isAdmin && strip.map((k) => (
          <div key={k.label} className="hidden lg:block text-right">
            <p className="font-bold text-[14px]">{k.value}</p>
            <p className="text-[10px] font-semibold text-muted mt-0.5">{k.label}</p>
          </div>
        ))}
        <button aria-label="Toggle theme" onClick={toggle}
          className="tap w-9 h-9 rounded-lg flex items-center justify-center border border-line bg-bg text-ink-soft">
          {theme === 'light' ? <Moon size={16} /> : <Sun size={16} />}
        </button>
        {isAdmin && <AdminNotificationBell />}
        <button
          onClick={() => router.push('/profile')}
          aria-label="Profile"
          className="tap flex items-center gap-2 rounded-lg px-2 py-1.5 border border-line bg-bg"
        >
          <span className="w-7 h-7 rounded-full bg-accent text-white flex items-center justify-center text-[11px] font-bold">
            {isAdmin ? 'A' : (me?.name || me?.email || 'P').charAt(0).toUpperCase()}
          </span>
          <span className="hidden sm:block text-left leading-tight">
            <span className="block font-bold text-[12px] max-w-[140px] truncate">{isAdmin ? 'Admin' : me?.name || me?.email}</span>
            <span className="block text-[10px] font-semibold text-muted">{isAdmin ? (me?.isSuperAdmin ? 'Super-admin' : 'Admin') : 'Publisher'}</span>
          </span>
        </button>
      </div>
    </header>
  );
}

export default function Shell({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const pathname = usePathname();
  const [ready, setReady] = useState(false);
  const { data: me, isError } = useMe();
  const isAdmin = me?.role === 'admin';
  // Admins must turn on two-step sign-in before any /admin call works, so
  // until they do, only the Profile page (where they enrol) is shown.
  const needs2fa = isAdmin && !!(me as AdminTwoFactorState | undefined)?.adminTwoFactorRequired;
  const onProfile = pathname.startsWith('/profile');
  const publisherOnly = !!me && !isAdmin && !!me.publisher;
  const allowedForPublisher = PUBLISHER_PATHS.some((p) => pathname.startsWith(p));
  const { data: kpis } = useKpis(isAdmin && !needs2fa);
  const [navOpen, setNavOpen] = useState(false);

  // The nav drawer closes on route change and on Escape.
  useEffect(() => { setNavOpen(false); }, [pathname]);
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setNavOpen(false); };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [navOpen]);

  useEffect(() => {
    if (!api.getToken()) {
      router.replace('/login');
      return;
    }
    api.onUnauthorized = () => router.replace('/login');
    setReady(true);
  }, [router]);

  useEffect(() => {
    const saved = (localStorage.getItem('spotto_admin_theme') as 'light' | 'dark') || 'light';
    document.documentElement.dataset.theme = saved;
  }, []);

  useEffect(() => {
    if (publisherOnly && !allowedForPublisher) router.replace('/content');
  }, [publisherOnly, allowedForPublisher, router]);

  useEffect(() => {
    if (needs2fa && !onProfile) router.replace('/profile');
  }, [needs2fa, onProfile, router]);

  if (!ready || (!me && !isError) || (publisherOnly && !allowedForPublisher) || (needs2fa && !onProfile)) {
    return <div className="min-h-screen flex items-center justify-center text-muted font-bold" style={{ background: 'var(--bg)' }}>Loading…</div>;
  }
  if (me && !isAdmin && !publisherOnly) {
    return <div className="min-h-screen flex items-center justify-center font-bold">This account doesn&apos;t have access to the Command Center.</div>;
  }

  if (needs2fa) {
    return (
      <div className="min-h-screen overflow-y-auto p-4 md:p-6" style={{ background: 'var(--bg)' }}>
        <div className="max-w-xl mx-auto mb-4 panel p-5" style={{ borderColor: 'var(--accent)' }}>
          <h2 className="font-bold text-[15px] mb-1">Turn on two-step sign-in to continue</h2>
          <p className="text-[13.5px] text-muted font-medium">
            Every admin account needs an authenticator app code at sign-in. Set it up below, and the Command Center opens as soon as it&apos;s on.
          </p>
        </div>
        <div className="max-w-xl mx-auto">{children}</div>
      </div>
    );
  }

  const title = activeItem(NAV, pathname)?.label ?? (pathname.startsWith('/profile') ? 'Profile' : '');

  return (
    // The page scrolls inside <main>, under the command bar, so sticky parts
    // of a page (the content editor's sidebar and audio player) stay in view.
    // h-dvh: phone browsers' 100vh is taller than the visible area while the
    // address bar shows, which pushed the page's foot out of reach.
    <div className="h-screen supports-[height:100dvh]:h-dvh flex overflow-hidden print:h-auto print:overflow-visible" style={{ background: 'var(--bg)' }}>
      <div className="contents print:hidden"><Rail pending={kpis?.pendingVendors ?? 0} isAdmin={isAdmin} /></div>
      <div className="flex-1 min-w-0 min-h-0 flex flex-col">
        <div className="contents print:hidden"><CommandBar title={title} isAdmin={isAdmin} navOpen={navOpen} onMenu={() => setNavOpen((o) => !o)} /></div>
        <main className="flex-1 min-h-0 overflow-y-auto overscroll-contain p-3 sm:p-4 md:p-6 pb-[max(1rem,env(safe-area-inset-bottom))] md:pb-6 print:overflow-visible print:p-0">{children}</main>
      </div>
      {navOpen && (
        // Phones and tablets: the same rail as a slide-in drawer.
        <div id="admin-nav-drawer" className="fixed inset-0 z-50 lg:hidden print:hidden" role="dialog" aria-modal="true" aria-label="Navigation">
          <div className="absolute inset-0 bg-black/40" aria-hidden="true" onClick={() => setNavOpen(false)} />
          <div className="admin-drawer-in absolute inset-y-0 left-0 flex max-w-[85vw]">
            <Rail pending={kpis?.pendingVendors ?? 0} isAdmin={isAdmin} className="flex h-full" onNavigate={() => setNavOpen(false)}
              top={isAdmin ? <div className="md:hidden px-3 pt-3"><CommandSearch inline onNavigate={() => setNavOpen(false)} /></div> : undefined} />
          </div>
        </div>
      )}
    </div>
  );
}
