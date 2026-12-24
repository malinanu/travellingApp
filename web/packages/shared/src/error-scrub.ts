// Strips personal data and credentials from browser error reports before
// they leave the admin or vendor portal (see error-tracking.tsx). Pure
// functions with no Sentry import, so they are unit-tested on their own:
//   node --experimental-strip-types --test packages/shared/src/error-scrub.test.ts

const EMAIL = /[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}/gi;
const BEARER = /\b(Bearer|Basic|Token)\s+[A-Za-z0-9._~+/=-]+/gi;
// JSON Web Tokens: three base64url parts, the first starting "eyJ".
const JWT = /\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}/g;
// key=value pairs in URLs or messages whose key names a secret.
const SECRET_PARAM =
  /\b((?:access_|refresh_|id_|reset_|auth_)?token|password|passwd|secret|code|otp|key|api_?key|signature|sig|session|email|phone)=([^&\s#"']+)/gi;
// Long digit runs (phone or card numbers) of 9+ digits, allowing spaces/dashes.
const LONG_NUMBER = /\+?\d(?:[\s-]?\d){8,}/g;

export function scrubText(input: string): string {
  return input
    .replace(JWT, '[token]')
    .replace(BEARER, '$1 [token]')
    .replace(SECRET_PARAM, '$1=[redacted]')
    .replace(EMAIL, '[email]')
    .replace(LONG_NUMBER, '[number]');
}

// Drops the query string and fragment from a URL; they can carry reset
// tokens, sign-in codes or search text.
export function scrubUrl(url: string): string {
  const cut = url.search(/[?#]/);
  return scrubText(cut === -1 ? url : url.slice(0, cut));
}

const KEEP_HEADERS = new Set(['user-agent', 'content-type', 'accept', 'x-request-id']);

type Loose = Record<string, unknown>;

function scrubDeep(value: unknown, depth = 0): unknown {
  if (depth > 6) return '[deep]';
  if (typeof value === 'string') return scrubText(value);
  if (Array.isArray(value)) return value.map((v) => scrubDeep(v, depth + 1));
  if (value && typeof value === 'object') {
    const out: Loose = {};
    for (const [k, v] of Object.entries(value as Loose)) {
      out[k] = /pass|secret|token|auth|cookie|email|phone/i.test(k) ? '[redacted]' : scrubDeep(v, depth + 1);
    }
    return out;
  }
  return value;
}

// The subset of a Sentry event this scrubber touches. Typed loosely so this
// file needs no Sentry types; error-tracking.tsx passes the real event.
export interface ScrubbableEvent {
  message?: string;
  user?: unknown;
  request?: { url?: string; headers?: Record<string, string>; cookies?: unknown; query_string?: unknown; data?: unknown };
  exception?: { values?: Array<{ value?: string }> };
  breadcrumbs?: ScrubbableBreadcrumb[];
  extra?: Loose;
  contexts?: Loose;
  tags?: Loose;
  [k: string]: unknown;
}

export interface ScrubbableBreadcrumb {
  message?: string;
  data?: Loose;
  [k: string]: unknown;
}

export function scrubBreadcrumb<T extends ScrubbableBreadcrumb>(crumb: T): T {
  if (crumb.message) crumb.message = scrubText(crumb.message);
  if (crumb.data) {
    const data: Loose = { ...crumb.data };
    for (const k of ['url', 'from', 'to']) {
      if (typeof data[k] === 'string') data[k] = scrubUrl(data[k] as string);
    }
    // Console breadcrumbs keep their arguments here.
    if (data.arguments) data.arguments = scrubDeep(data.arguments);
    crumb.data = data;
  }
  return crumb;
}

export function scrubEvent<T extends ScrubbableEvent>(event: T): T {
  delete event.user;
  if (event.message) event.message = scrubText(event.message);
  if (event.request) {
    const req = event.request;
    if (req.url) req.url = scrubUrl(req.url);
    delete req.cookies;
    delete req.query_string;
    delete req.data;
    if (req.headers) {
      const kept: Record<string, string> = {};
      for (const [k, v] of Object.entries(req.headers)) {
        if (KEEP_HEADERS.has(k.toLowerCase())) kept[k] = v;
      }
      req.headers = kept;
    }
  }
  for (const ex of event.exception?.values ?? []) {
    if (ex.value) ex.value = scrubText(ex.value);
  }
  if (event.breadcrumbs) event.breadcrumbs = event.breadcrumbs.map((b) => scrubBreadcrumb(b));
  if (event.extra) event.extra = scrubDeep(event.extra) as Loose;
  if (event.contexts) event.contexts = scrubDeep(event.contexts) as Loose;
  if (event.tags) event.tags = scrubDeep(event.tags) as Loose;
  return event;
}
