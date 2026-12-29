'use client';

// Vendor portal shell — persistent 248px sidebar + topbar with notification
// bell, ported from Prototype/design/VendorApp.jsx.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle, BarChart3, Bell, CalendarCheck, CalendarClock, ChevronDown, LayoutDashboard, Lock, Megaphone, Menu, QrCode, Rocket, Search,
  Store, Tag, Ticket, TrendingUp, UtensilsCrossed, Star, Clock, Wallet, LogOut, LifeBuoy, MoreHorizontal,
  LucideIcon,
} from 'lucide-react';
import Link from 'next/link';
import { usePathname, useRouter } from 'next/navigation';
import { useEffect, useRef, useState } from 'react';

import { ApiError, isAnyBookableCategory, isBookableCategory, normalizeCategories, resolveMediaUrl, type User, type Vendor, type VendorNotification, BRAND_NAME, BRAND_PARTNERS_EMAIL, errorMessage } from '@spotto/shared';
import { api } from '../lib/api';
import LegalAcceptPrompt from './legal-accept-prompt';

// staffHidden marks nav items staff has zero access to on the backend
// (RequireVendorManagerOrAbove — see server.go) — hiding them here is
// defense in depth, not the real enforcement. approvedOnly marks nav items
// that only make sense once the business is actually live to travelers
// (running offers, growth tools, redeeming codes, reports) — pending/
// edits-status vendors can still set up Dashboard/Menu/Profile/Account.
// bookableOnly marks nav items only relevant to categories with a real
// BookingType (see @spotto/shared's isBookableCategory) — a bakery or a
// brand partner never gets a Services/Bookings tab.
// Grouped by what the owner is doing: running today, selling, money, and
// the business itself. hostLabel replaces the label for local hosts (no
// venue); venueOnly items are hidden for hosts; ownerOnly is for account
// owners (billing).
type NavItem = {
  href: string; label: string; hostLabel?: string; icon: LucideIcon; group: NavGroup;
  foodOnly?: boolean; staffHidden?: boolean; approvedOnly?: boolean; bookableOnly?: boolean; venueOnly?: boolean; ownerOnly?: boolean;
};
type NavGroup = 'Today' | 'Sell' | 'Money' | 'Business';
const NAV_GROUPS: NavGroup[] = ['Today', 'Sell', 'Money', 'Business'];
const NAV: NavItem[] = [
  { group: 'Today', href: '/dashboard', label: 'Dashboard', icon: LayoutDashboard },
  { group: 'Today', href: '/validate', label: 'Validate', icon: QrCode, approvedOnly: true },
  { group: 'Today', href: '/bookings', label: 'Bookings', icon: CalendarClock, bookableOnly: true, approvedOnly: true },
  { group: 'Sell', href: '/services', label: 'Services & experiences', hostLabel: 'Experiences', icon: CalendarCheck, bookableOnly: true, staffHidden: true, approvedOnly: true },
  { group: 'Sell', href: '/events', label: 'Events', icon: CalendarClock, approvedOnly: true, staffHidden: true },
  { group: 'Sell', href: '/offers', label: 'Promotions', icon: Tag, approvedOnly: true },
  { group: 'Sell', href: '/ads', label: 'Ads', icon: Megaphone, approvedOnly: true, staffHidden: true },
  { group: 'Sell', href: '/sponsorship', label: 'Daily Quest', icon: Star, approvedOnly: true, staffHidden: true },
  { group: 'Sell', href: '/menu', label: 'Menu', icon: UtensilsCrossed, foodOnly: true, staffHidden: true, venueOnly: true },
  { group: 'Money', href: '/earnings', label: 'Earnings & payouts', icon: Wallet, bookableOnly: true, staffHidden: true, approvedOnly: true },
  { group: 'Money', href: '/subscription', label: 'Plan & billing', icon: Wallet, ownerOnly: true },
  { group: 'Business', href: '/profile', label: 'Profile', icon: Store },
  { group: 'Business', href: '/modes', label: 'Modes', icon: Clock, staffHidden: true, venueOnly: true },
  { group: 'Business', href: '/reports', label: 'Reports', icon: BarChart3, staffHidden: true, approvedOnly: true },
  { group: 'Business', href: '/support', label: 'Help & support', icon: LifeBuoy },
];

// Phones get a bottom bar: the first three of these that the vendor can
// see (same filters as the sidebar), then More, which opens the full menu.
// Owners on a phone mostly scan codes and check today's bookings, so those
// come first. Change the order here; nothing else depends on it.
const BOTTOM_NAV_PRIORITY = ['/dashboard', '/validate', '/bookings', '/offers', '/menu', '/profile'];
const BOTTOM_NAV_SLOTS = 3;
const BOTTOM_LABEL: Record<string, string> = { '/dashboard': 'Home', '/offers': 'Promos' };

// Matched case-insensitively against whatever substring appears in the
// category string — vendor categories are generated in a few different
// places (registration's lowercase ids like "cafe", the admin queue's
// capitalized "Restaurant", cmd/gendata's "Cafe"/"Bakery"/"Street Food")
// and none of them are guaranteed to equal one of these exactly.
const FOOD_KEYWORDS = ['restaurant', 'cafe', 'café', 'bar', 'bakery', 'food', 'coffee', 'takeout', 'delivery'];
export function isFoodCategory(category?: string, categories?: string[]) {
  const list = categories?.length ? categories : category ? [category] : [];
  return list.some((cat) => {
    const c = (cat ?? '').toLowerCase();
    return FOOD_KEYWORDS.some((k) => c.includes(k));
  });
}

const NOTIF_ICONS: Record<string, LucideIcon> = {
  Ticket, Star, Clock, TrendingUp, Wallet, Calendar: CalendarCheck,
};

function toneStyle(tone: string) {
  if (tone === 'sun') return { background: 'rgba(246,184,30,0.16)', color: '#c98a00' };
  if (tone === 'muted') return { background: 'rgba(15,61,58,0.06)', color: 'var(--muted)' };
  return { background: 'var(--accent-tint)', color: 'var(--accent)' };
}

export function SpottoMark({ size = 28, light = false }: { size?: number; light?: boolean }) {
  return (
    // Small-size cut of the brand symbol (brand/logo/spotto-symbol-small.svg): sun over the horizon.
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" role="img" aria-label={BRAND_NAME}>
      <path d="M5.42 17.19A10.58 10.58 0 0 1 26.58 17.19Z" fill="var(--sun)" />
      <path d="M3.3 19.05H28.7" stroke={light ? '#FBF6ED' : 'var(--ink)'} strokeWidth="3.22" strokeLinecap="round" />
      <path d="M8.59 23.54H23.41" stroke={light ? '#0E8C8A' : 'var(--accent)'} strokeWidth="3.22" strokeLinecap="round" />
    </svg>
  );
}

export function useMe() {
  return useQuery<User>({
    queryKey: ['me'],
    queryFn: () => api.get<User>('/me'),
    enabled: typeof window !== 'undefined' && !!api.getToken(),
  });
}

export function useBusiness() {
  return useQuery<Vendor>({
    queryKey: ['business'],
    queryFn: () => api.get<Vendor>('/vendor/business'),
    enabled: typeof window !== 'undefined' && !!api.getToken(),
  });
}

/** Shown in place of a page's content for staff, who have zero backend
 * access to it (RequireVendorManagerOrAbove — see server.go). Pages using
 * this should also skip their data fetch with `enabled: !isStaff` so they
 * don't fire a request that's just going to 403. */
export function RoleLockedCard({ what }: { what: string }) {
  return (
    <div className="card p-8 max-w-md mx-auto text-center">
      <span className="mx-auto w-14 h-14 rounded-2xl bg-accent-tint text-accent flex items-center justify-center mb-4">
        <Lock size={26} />
      </span>
      <h2 className="font-extrabold text-[16px] font-display mb-1.5">Not available for your role</h2>
      <p className="text-muted font-semibold text-[13.5px]">
        {what} is only available to managers and owners. Ask an owner if you need access.
      </p>
    </div>
  );
}

/** Shown where the vendor's package doesn't include a report. One link,
 * to the plans. */
export function PlanLockedCard({ title, body }: { title: string; body: string }) {
  return (
    <div className="card p-8 max-w-md mx-auto text-center">
      <span className="mx-auto w-14 h-14 rounded-2xl bg-accent-tint text-accent flex items-center justify-center mb-4">
        <Lock size={26} />
      </span>
      <h2 className="font-extrabold text-[16px] font-display mb-1.5">{title}</h2>
      <p className="text-muted font-semibold text-[13.5px] mb-4">{body}</p>
      <Link href="/subscription" className="inline-block rounded-xl bg-accent text-white px-4 py-2.5 font-extrabold text-[13.5px]">
        See plans
      </Link>
    </div>
  );
}

function initials(name: string) {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]?.toUpperCase())
    .join('');
}

// enabled is false until the business has loaded, so an account the
// server won't serve vendor data to doesn't poll a 403 every 5 seconds.
function NotificationBell({ enabled }: { enabled: boolean }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const qc = useQueryClient();
  const { data: notifs = [] } = useQuery<VendorNotification[]>({
    queryKey: ['notifications'],
    queryFn: () => api.get<VendorNotification[]>('/vendor/notifications'),
    refetchInterval: 5000,
    enabled,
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
    await api.post('/vendor/notifications/read');
    qc.invalidateQueries({ queryKey: ['notifications'] });
  };

  return (
    <div className="relative" ref={ref}>
      <button
        aria-label="Notifications"
        onClick={() => setOpen((o) => !o)}
        className="tap relative w-10 h-10 rounded-xl flex items-center justify-center border transition-colors"
        style={{ background: open ? 'var(--accent-tint)' : '#fff', borderColor: open ? 'var(--accent)' : 'var(--line)', color: open ? 'var(--accent)' : 'var(--ink)' }}
      >
        <Bell size={19} />
        {unread > 0 && (
          <span className="absolute top-2 right-2.5 w-2 h-2 rounded-full bg-sun" style={{ boxShadow: '0 0 0 2px #fff' }} />
        )}
      </button>
      {open && (
        // Phones: pinned under the header, 16px from each screen edge (the
        // bell isn't at the right edge, so right-0 would push it off-screen).
        <div className="fixed inset-x-4 top-[72px] sm:absolute sm:inset-x-auto sm:top-auto sm:right-0 sm:mt-2 sm:w-[360px] rounded-2xl bg-white overflow-hidden z-40"
          style={{ border: '1px solid var(--line)', boxShadow: '0 24px 50px -20px rgba(16,61,58,0.35)' }}>
          <div className="flex items-center gap-2 px-4 py-3 border-b border-line">
            <span className="font-extrabold text-[14.5px] font-display">Notifications</span>
            {unread > 0 && (
              <span className="rounded-full px-1.5 py-0.5 text-[10.5px] font-extrabold bg-sun text-[#5a3b00]">{unread} new</span>
            )}
            {unread > 0 && (
              <button onClick={markAll} className="ml-auto text-[12px] font-extrabold text-accent">Mark all read</button>
            )}
          </div>
          <div className="max-h-[min(380px,calc(100dvh-160px))] overflow-y-auto overscroll-contain">
            {notifs.length === 0 && (
              <p className="px-4 py-6 text-[13px] text-muted font-semibold">Nothing yet.</p>
            )}
            {notifs.map((n, i) => {
              const NIcon = NOTIF_ICONS[n.icon] ?? Bell;
              return (
                <div key={n.id} className="w-full flex items-start gap-3 px-4 py-3 text-left"
                  style={{ borderTop: i ? '1px solid var(--line)' : 'none', background: n.unread ? 'rgba(246,184,30,0.05)' : '#fff' }}>
                  <span className="w-9 h-9 rounded-xl flex items-center justify-center shrink-0" style={toneStyle(n.tone)}>
                    <NIcon size={16} />
                  </span>
                  <span className="flex-1 min-w-0">
                    <span className="block text-[13px] font-extrabold leading-snug">{n.title}</span>
                    <span className="block text-[12px] text-muted font-semibold mt-0.5 truncate">{n.sub}</span>
                    <span className="block text-[10.5px] text-muted/80 font-bold mt-1">{n.time}</span>
                  </span>
                  {n.unread && <span className="w-2 h-2 rounded-full bg-sun shrink-0 mt-1.5" />}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

/** Requires a token. Rejected/suspended vendors get a full-page gate;
 * pending/edits-status vendors get the real dashboard plus a StatusBanner
 * so they can set up their profile/menu while awaiting approval (approval-
 * only nav items are hidden via NAV's approvedOnly flag). */
export default function Shell({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const pathname = usePathname();
  const [ready, setReady] = useState(false);
  const [navOpen, setNavOpen] = useState(false);
  const [search, setSearch] = useState('');
  const { data: me, isError } = useMe();
  const { data: business, error: businessError } = useBusiness();

  // The menu drawer closes on route change and on Escape.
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

  if (!ready || (!me && !isError)) {
    return <div className="min-h-screen flex items-center justify-center text-muted font-bold">Loading…</div>;
  }

  if (me && (me.vendorStatus === 'rejected' || me.vendorStatus === 'suspended')) {
    return <PendingGate status={me.vendorStatus} />;
  }

  // An account the server won't serve vendor data to: not a vendor, or a
  // vendor whose business was never created or has been deleted. Every
  // /vendor/* call 403s for it, so say that instead of rendering empty
  // pages.
  const businessForbidden = businessError instanceof ApiError && businessError.status === 403;
  if (me && (me.role !== 'vendor' || !me.vendorId || businessForbidden)) {
    return <NoBusinessGate email={me.email} />;
  }

  const isApproved = !me?.vendorStatus || me.vendorStatus === 'approved';
  const allCategories = normalizeCategories(business?.category, business?.profile?.categories);
  const isFood = isFoodCategory(business?.category, allCategories);
  const isBookable = allCategories.length > 0 ? isAnyBookableCategory(allCategories) : isBookableCategory(business?.category);
  const isStaff = me?.vendorRole === 'staff';
  const isHost = business?.kind === 'host';
  const isOwner = me?.vendorRole === 'owner';
  const visibleNav = NAV.filter((n) =>
    (!n.foodOnly || isFood) && (!n.bookableOnly || isBookable) && (!n.staffHidden || !isStaff) && (!n.approvedOnly || isApproved) && (!n.venueOnly || !isHost) && (!n.ownerOnly || isOwner));
  const navLabel = (n: NavItem) => (isHost && n.hostLabel) || n.label;
  const bottomNav = BOTTOM_NAV_PRIORITY
    .map((href) => visibleNav.find((n) => n.href === href))
    .filter((n): n is NavItem => !!n)
    .slice(0, BOTTOM_NAV_SLOTS);

  const submitSearch = (e: React.FormEvent) => {
    e.preventDefault();
    const query = search.trim();
    router.push(query ? `/offers?q=${encodeURIComponent(query)}` : '/offers');
  };

  return (
    <div className="min-h-screen flex">
      <div
        onClick={() => setNavOpen(false)}
        aria-hidden="true"
        className="fixed inset-0 z-30 bg-[rgba(16,61,58,0.4)] transition-opacity lg:hidden"
        style={{ opacity: navOpen ? 1 : 0, pointerEvents: navOpen ? 'auto' : 'none' }}
      />
      <aside
        id="vendor-nav-drawer"
        aria-label="Menu"
        className="w-[248px] max-w-[85vw] shrink-0 border-r border-line bg-white flex flex-col fixed lg:sticky top-0 left-0 h-screen supports-[height:100dvh]:h-dvh z-40 transition-transform -translate-x-full lg:translate-x-0"
        style={{ transform: navOpen ? 'translateX(0)' : undefined, transitionTimingFunction: 'cubic-bezier(0.22,1,0.36,1)' }}
      >
        <div className="h-16 px-5 flex items-center gap-2.5 border-b border-line shrink-0">
          <SpottoMark size={28} />
          <div className="leading-none">
            <p className="font-display font-extrabold text-[18px] tracking-tight">{BRAND_NAME}</p>
            <p className="text-[10.5px] font-extrabold uppercase tracking-widest mt-0.5 text-accent">Vendor</p>
          </div>
        </div>
        <nav className="px-3 py-3 flex-1 overflow-y-auto">
          {NAV_GROUPS.map((group) => {
            const items = visibleNav.filter((n) => n.group === group);
            if (!items.length) return null;
            return (
              <div key={group} className="mb-3">
                <p className="px-3.5 pb-1 text-[10.5px] font-extrabold uppercase tracking-widest text-muted">{group}</p>
                <div className="space-y-0.5">
                  {items.map((n) => {
                    const on = pathname.startsWith(n.href);
                    const Icon = n.icon;
                    return (
                      <Link
                        key={n.href}
                        href={n.href}
                        onClick={() => setNavOpen(false)}
                        className={`w-full flex items-center gap-3 rounded-xl px-3.5 py-2 min-h-11 lg:min-h-0 transition-colors ${
                          on ? 'bg-accent-tint text-accent' : 'text-ink-soft hover:bg-sand'
                        }`}
                      >
                        <Icon size={19} strokeWidth={on ? 2.5 : 2} />
                        <span className="font-extrabold text-[14px]">{navLabel(n)}</span>
                        {n.href === '/validate' && (
                          <span className="ml-auto text-[10px] font-extrabold rounded-full px-1.5 py-0.5 bg-accent text-white">SCAN</span>
                        )}
                      </Link>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </nav>
        <div className="p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))]">
          <Link
            href="/account"
            className={`w-full rounded-xl p-3 flex items-center gap-3 text-left transition-colors ${
              pathname.startsWith('/account') ? 'bg-accent-tint' : 'bg-sand'
            }`}
          >
            <span className="w-10 h-10 rounded-lg bg-accent text-white flex items-center justify-center text-[14px] font-extrabold shrink-0">
              {business ? initials(business.name) : <Store size={18} />}
            </span>
            <span className="min-w-0 flex-1">
              {business ? (
                <span className="block truncate font-extrabold text-[13px]">{business.name}</span>
              ) : (
                <span className="block h-3 w-24 rounded bg-line animate-pulse" />
              )}
              {business?.town && (
                <span className="block text-[11px] text-accent font-extrabold truncate">{business.town}</span>
              )}
            </span>
          </Link>
        </div>
      </aside>

      <div className="flex-1 min-w-0 flex flex-col">
        <header className="h-16 sticky top-0 z-20 bg-cream/90 backdrop-blur border-b border-line px-3 sm:px-5 flex items-center gap-3 shrink-0">
          {/* Tablets only: phones open the menu from the bottom bar's More. */}
          <button onClick={() => setNavOpen(true)} aria-label="Open menu" aria-expanded={navOpen} aria-controls="vendor-nav-drawer"
            className="hidden md:flex lg:hidden w-11 h-11 -ml-1 rounded-lg items-center justify-center text-ink shrink-0">
            <Menu size={22} />
          </button>
          <form onSubmit={submitSearch} className="hidden sm:flex items-center gap-2 rounded-xl px-3 py-2 flex-1 max-w-xs bg-white border border-line">
            <Search size={17} className="text-muted shrink-0" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search offers, codes…"
              className="bg-transparent outline-none text-[13.5px] font-semibold w-full text-ink"
            />
          </form>
          {/* Phones: brand only. Every page renders its own heading, so a
              page title here would just repeat it. */}
          <Link href="/dashboard" className="flex-1 min-w-0 sm:hidden flex items-center gap-2">
            <SpottoMark size={24} />
            <span className="font-display font-extrabold text-[17px] tracking-tight truncate">{BRAND_NAME}</span>
          </Link>
          <div className="ml-auto flex items-center gap-2 shrink-0">
            <NotificationBell enabled={!!business} />
            <Link
              href="/account"
              aria-label="Account"
              className="tap rounded-xl bg-white px-3 py-2 flex items-center gap-2 border transition-colors"
              style={{ borderColor: pathname.startsWith('/account') ? 'var(--accent)' : 'var(--line)' }}
            >
              <span className="w-7 h-7 rounded-lg bg-accent text-white flex items-center justify-center text-[12px] font-extrabold overflow-hidden">
                {me?.avatarUrl ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={resolveMediaUrl(me.avatarUrl)} alt="" className="w-full h-full object-cover" />
                ) : (
                  initials(me?.name || me?.email || '?')
                )}
              </span>
              <ChevronDown size={15} className="text-muted" />
            </Link>
          </div>
        </header>
        {/* Phones: room at the foot for the bottom bar (64px + the home
            indicator's safe area). */}
        <main id="scroll-main" className="flex-1 px-4 pt-4 pb-[calc(5rem+env(safe-area-inset-bottom))] sm:px-8 sm:pt-6 md:pb-6">
          <div className="max-w-[1180px] mx-auto">
            {(me?.vendorStatus === 'pending' || me?.vendorStatus === 'edits') && (
              <StatusBanner status={me.vendorStatus} />
            )}
            {businessError && !businessForbidden && (
              <div className="rounded-2xl px-4 py-3.5 mb-5 flex items-start gap-3 border" style={{ background: 'rgba(225,29,72,0.06)', borderColor: 'rgba(225,29,72,0.3)' }}>
                <span className="w-9 h-9 rounded-xl flex items-center justify-center shrink-0 bg-[rgba(225,29,72,0.12)] text-[#e11d48]">
                  <AlertTriangle size={17} />
                </span>
                <div>
                  <p className="font-extrabold text-[13.5px]">Couldn’t load your business</p>
                  <p className="text-muted font-semibold text-[12.5px] leading-relaxed mt-0.5">
                    {errorMessage(businessError)} Refresh to try again.
                  </p>
                </div>
              </div>
            )}
            {children}
            <LegalAcceptPrompt />
          </div>
        </main>
      </div>

      <nav aria-label="Quick links"
        className="md:hidden fixed inset-x-0 bottom-0 z-20 bg-white/95 backdrop-blur border-t border-line pb-[env(safe-area-inset-bottom)]">
        <div className="grid" style={{ gridTemplateColumns: `repeat(${bottomNav.length + 1}, minmax(0, 1fr))` }}>
          {bottomNav.map((n) => {
            const on = pathname.startsWith(n.href);
            const Icon = n.icon;
            return (
              <Link key={n.href} href={n.href} aria-current={on ? 'page' : undefined}
                className={`h-16 flex flex-col items-center justify-center gap-1 ${on ? 'text-accent' : 'text-ink-soft'}`}>
                <Icon size={21} strokeWidth={on ? 2.5 : 2} />
                <span className="text-[11px] font-extrabold leading-none truncate max-w-full px-1">{BOTTOM_LABEL[n.href] ?? navLabel(n)}</span>
              </Link>
            );
          })}
          <button type="button" onClick={() => setNavOpen(true)} aria-expanded={navOpen} aria-controls="vendor-nav-drawer"
            className={`h-16 flex flex-col items-center justify-center gap-1 ${navOpen ? 'text-accent' : 'text-ink-soft'}`}>
            <MoreHorizontal size={21} />
            <span className="text-[11px] font-extrabold leading-none">More</span>
          </button>
        </div>
      </nav>
    </div>
  );
}

// Full-page block for statuses with nothing to do in the dashboard —
// 'pending'/'edits' vendors get StatusBanner instead and can keep using
// the portal to set up their profile/menu while they wait (see Shell).
function PendingGate({ status }: { status: 'rejected' | 'suspended' }) {
  const router = useRouter();
  return (
    <div className="min-h-screen flex items-center justify-center p-6">
      <div className="card max-w-md w-full p-8 text-center">
        <span className="mx-auto w-14 h-14 rounded-2xl bg-sun/20 text-sun flex items-center justify-center mb-4">
          <Clock size={28} className="text-[#a97b00]" />
        </span>
        <h1 className="text-xl font-extrabold font-display mb-2">
          {status === 'suspended' ? 'Account suspended' : 'Application not approved'}
        </h1>
        <p className="text-muted font-semibold text-[14px] leading-relaxed">
          {status === 'suspended'
            ? `Your account has been suspended after an admin review. Contact ${BRAND_PARTNERS_EMAIL} if you believe this is a mistake.`
            : `Your application was not approved. Contact ${BRAND_PARTNERS_EMAIL} for details.`}
        </p>
        <button
          onClick={() => {
            api.logout();
            router.replace('/login');
          }}
          className="mt-6 inline-flex items-center gap-2 font-extrabold text-accent hover:underline"
        >
          <LogOut size={16} /> Sign out
        </button>
      </div>
    </div>
  );
}

// Shown when the signed-in account has no business the server will serve:
// it's not a vendor account, or its business was never created or deleted.
function NoBusinessGate({ email }: { email: string }) {
  const router = useRouter();
  const signOut = (then: string) => {
    api.logout();
    router.replace(then);
  };
  return (
    <div className="min-h-screen flex items-center justify-center p-6">
      <div className="card max-w-md w-full p-8 text-center">
        <span className="mx-auto w-14 h-14 rounded-2xl bg-accent-tint text-accent flex items-center justify-center mb-4">
          <Store size={26} />
        </span>
        <h1 className="text-xl font-extrabold font-display mb-2">No business linked to this account</h1>
        <p className="text-muted font-semibold text-[14px] leading-relaxed">
          You’re signed in as <span className="font-extrabold text-ink">{email}</span>, but there’s no business on this
          account, so there’s nothing to manage here yet. Sign in with your business account, or register your business
          (with a different email if this one is already taken).
        </p>
        <div className="mt-6 flex flex-col gap-2">
          <button onClick={() => signOut('/login?mode=register')} className="btn-accent py-2.5 font-extrabold">
            Register a business
          </button>
          <button onClick={() => signOut('/login')} className="inline-flex items-center justify-center gap-2 py-2 font-extrabold text-accent hover:underline">
            <LogOut size={16} /> Sign out
          </button>
        </div>
        <p className="text-muted font-semibold text-[12px] mt-4">Think this is a mistake? Contact {BRAND_PARTNERS_EMAIL}.</p>
      </div>
    </div>
  );
}

function StatusBanner({ status }: { status: 'pending' | 'edits' }) {
  return (
    <div className="rounded-2xl px-4 py-3.5 mb-5 flex items-start gap-3 border" style={{ background: 'rgba(246,184,30,0.1)', borderColor: 'rgba(246,184,30,0.4)' }}>
      <span className="w-9 h-9 rounded-xl flex items-center justify-center shrink-0 bg-sun/20 text-[#a97b00]">
        <Clock size={17} />
      </span>
      <div>
        <p className="font-extrabold text-[13.5px]">{status === 'edits' ? 'Changes requested' : 'Pending review'}</p>
        <p className="text-muted font-semibold text-[12.5px] leading-relaxed mt-0.5">
          {status === 'edits'
            ? 'Our team requested edits to your application — check your email for details, update your profile below, then we’ll take another look.'
            : 'Our team is reviewing your business, usually within a day. Feel free to finish setting up your profile and menu while you wait — some features unlock once you’re approved.'}
        </p>
      </div>
    </div>
  );
}
