import { BRAND_NAME } from './brand';
import { scrubText, scrubUrl } from './error-scrub';
// Tiny fetch wrapper with localStorage token auth (localhost demo trade-off;
// see README for the production cookie/CSRF caveat).

export const API_URL = process.env.NEXT_PUBLIC_API_URL || '';

// The R2 bucket behind media uploads is private — the server hands back
// app-relative paths like `/media/raw/<key>?token=...` (see
// handleMediaRaw/signMediaPath server-side) rather than an absolute R2/CDN
// URL, so every <img>/<video>/<a> render site needs to resolve against our
// own API host first. Anything already absolute (http/https) passes
// through unchanged.
export function resolveMediaUrl(url: string): string {
  return url.startsWith('/') ? `${API_URL}${url}` : url;
}

/** A media URL safe for an img/video src: http(s), a same-origin path or a
 * local blob: preview. Anything else (javascript:, data:, …) becomes ''. */
export function safeMediaSrc(url: string): string {
  const resolved = resolveMediaUrl(url || '');
  return /^(?:https?:\/\/|blob:|\/(?!\/))/i.test(resolved) ? resolved : '';
}

/** Shown when no response arrives at all (offline, server down, CORS). */
export const NETWORK_ERROR_MESSAGE = `Can’t reach ${BRAND_NAME}. Check your connection and try again.`;
/** Shown for a server failure that came back without a usable message. */
export const SERVER_ERROR_MESSAGE = 'Something went wrong on our side. Please try again in a moment.';
const TIMEOUT_MESSAGE = 'That took too long. Check your connection and try again.';

/**
 * Every failed API call is thrown as an ApiError. message is always a plain
 * sentence that is safe to show (the server's own `error` text, or one of
 * the fallbacks below), never a browser or parser string. code is the
 * server's machine-readable code ("email_not_verified", "rate_limited",
 * "network_error" for no response) for pages that branch on it, and
 * requestId matches the X-Request-Id header and the server's log line.
 */
export class ApiError extends Error {
  status: number;
  code?: string;
  requestId?: string;
  constructor(status: number, message: string, opts: { code?: string; requestId?: string } = {}) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = opts.code;
    this.requestId = opts.requestId;
  }
}

/**
 * A message written for the person using the portal, e.g. a form check
 * thrown inside a mutation. errorMessage shows its text as is; any other
 * non-API error falls back to the caller's sentence, since its message
 * may be a browser or library string.
 */
export class UserError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'UserError';
  }
}

/** Fallback sentence for an error status that came back without a message. */
function messageForStatus(status: number): string {
  if (status >= 500) return SERVER_ERROR_MESSAGE;
  switch (status) {
    case 401: return 'Your session has ended. Please sign in again.';
    case 403: return 'You don’t have permission to do that.';
    case 404: return 'That couldn’t be found. It may have been removed.';
    case 408: return TIMEOUT_MESSAGE;
    case 409: return 'That conflicts with a change made elsewhere. Refresh and try again.';
    case 413: return 'That is too large to upload or save.';
    case 429: return 'Too many attempts. Please wait a moment and try again.';
    default: return 'That didn’t work. Please check the details and try again.';
  }
}

// Old-style bodies sometimes carried a bare code in "error"
// ({"error": "profile_access_locked"}); that is not a sentence to show.
const BARE_CODE = /^[a-z0-9]+(?:_[a-z0-9]+)+$/;

/** Strips the query and fragment (they can carry tokens or search text). */
function logPath(path: string): string {
  return scrubUrl(path);
}

/** Logs a failed call for developers: what, where, status, code and the
 * request id to search the server log for. Never headers or bodies. */
export function logApiFailure(method: string, path: string, err: ApiError, cause?: unknown) {
  if (typeof console === 'undefined') return;
  const ctx = `status=${err.status} code=${err.code ?? '-'} requestId=${err.requestId ?? '-'}`;
  const line = `api: ${method} ${logPath(path)} failed (${ctx})`;
  // 4xx are usually a form check or permission answer: warn, not error.
  if (err.status >= 400 && err.status < 500) console.warn(line);
  else if (cause instanceof Error) console.error(`${line}: ${cause.name}`);
  else console.error(line);
}

/** Turns a non-2xx response into an ApiError with a safe message. */
export async function apiErrorFromResponse(res: Response): Promise<ApiError> {
  const headerId = res.headers.get('X-Request-Id') ?? undefined;
  let text = '';
  try {
    text = await res.text();
  } catch {
    /* body unreadable: use the status fallback */
  }
  let error: string | undefined;
  let code: string | undefined;
  let requestId = headerId;
  try {
    const data: unknown = text ? JSON.parse(text) : null;
    if (data && typeof data === 'object') {
      const d = data as Record<string, unknown>;
      if (typeof d.error === 'string' && d.error.trim()) error = d.error.trim();
      if (typeof d.code === 'string' && d.code) code = d.code;
      if (typeof d.requestId === 'string' && d.requestId) requestId = d.requestId;
    }
  } catch {
    /* not JSON (e.g. a proxy's HTML error page): use the status fallback */
  }
  if (error && BARE_CODE.test(error)) {
    code ??= error;
    error = undefined;
  }
  return new ApiError(res.status, error ?? messageForStatus(res.status), { code, requestId });
}

/** The ApiError for a fetch() that rejected (no response at all). */
function apiErrorFromFetchFailure(e: unknown): ApiError {
  const name = e instanceof Error ? e.name : '';
  if (name === 'AbortError') return new ApiError(0, 'The request was cancelled. Please try again.', { code: 'aborted' });
  if (name === 'TimeoutError') return new ApiError(0, TIMEOUT_MESSAGE, { code: 'timeout' });
  // fetch() rejects with a bare "TypeError: Failed to fetch" when no
  // response arrives (offline, server down, or a CORS refusal).
  return new ApiError(0, NETWORK_ERROR_MESSAGE, { code: 'network_error' });
}

/**
 * The one way pages turn a caught error into text for the user. ApiError
 * and UserError text is shown as is (with a short reference for server
 * failures, so support can find the log line); anything else (a parser,
 * browser or library error) shows fallback and is logged for developers.
 */
export function errorMessage(e: unknown, fallback = 'Something went wrong. Please try again.'): string {
  if (e instanceof ApiError) {
    const msg = e.message || messageForStatus(e.status);
    // The id's last segment is enough to find the log line and leaves out
    // the server's host name (ids look like "host/abc123-000042").
    const ref = e.requestId?.split('/').pop();
    return e.status >= 500 && ref ? `${msg} (ref: ${ref})` : msg;
  }
  if (e instanceof UserError) return e.message || fallback;
  if (e instanceof Error && e.name === 'TypeError' && /fetch|network|load failed/i.test(e.message)) {
    return NETWORK_ERROR_MESSAGE;
  }
  logUnexpected(e);
  return fallback;
}

// Pages call errorMessage while rendering, so log each error object once.
const loggedErrors = new WeakSet<object>();

function logUnexpected(e: unknown) {
  if (e == null || typeof console === 'undefined') return;
  if (typeof e === 'object') {
    if (loggedErrors.has(e)) return;
    loggedErrors.add(e);
  }
  const what = e instanceof Error ? `${e.name}: ${scrubText(e.message)}` : typeof e;
  console.error(`ui: unexpected error, showing a generic message instead (${what})`, e instanceof Error ? e.stack : undefined);
}

export interface Api {
  get<T>(path: string): Promise<T>;
  post<T>(path: string, body?: unknown): Promise<T>;
  put<T>(path: string, body?: unknown): Promise<T>;
  patch<T>(path: string, body?: unknown): Promise<T>;
  del<T>(path: string): Promise<T>;
  getToken(): string | null;
  /**
   * Stores the access token, plus the session's refresh token when the
   * server sent one (sign-in responses do; password change/2FA disable keep
   * the existing one). remember picks localStorage (survives closing the
   * browser) vs sessionStorage (cleared on tab close) — a real "Remember
   * me" checkbox, not just cosmetic. Omitted, it keeps wherever the session
   * already lives (localStorage for a new one). null clears both tokens.
   */
  setToken(token: string | null, remember?: boolean, refreshToken?: string): void;
  /**
   * Signs this browser out: ends the server session (best effort) and
   * clears the stored tokens. Pass refreshToken for a session that was
   * started but never stored (e.g. a sign-in rejected for the wrong role).
   */
  logout(refreshToken?: string): void;
  onUnauthorized?: () => void;
}

type RefreshResult = 'refreshed' | 'rejected' | 'failed';

/** client is sent as X-Spotto-Client, so the server applies the web
 * session limits and can label the session for admins. */
export function createApi(tokenKey: string, client: 'admin' | 'vendor' = 'vendor'): Api {
  const refreshKey = `${tokenKey}_refresh`;
  const read = (key: string) =>
    typeof window === 'undefined' ? null : window.localStorage.getItem(key) ?? window.sessionStorage.getItem(key);
  const getToken = () => read(tokenKey);
  const getRefresh = () => read(refreshKey);
  const clientHeaders = { 'X-Spotto-Client': client };

  const api: Api = {
    getToken,
    setToken(token, remember, refreshToken) {
      if (typeof window === 'undefined') return;
      const refresh = refreshToken ?? (token ? getRefresh() : null);
      const keep = remember ?? window.sessionStorage.getItem(tokenKey) === null;
      for (const store of [window.localStorage, window.sessionStorage]) {
        store.removeItem(tokenKey);
        store.removeItem(refreshKey);
      }
      if (!token) return;
      const store = keep ? window.localStorage : window.sessionStorage;
      store.setItem(tokenKey, token);
      if (refresh) store.setItem(refreshKey, refresh);
    },
    logout(refreshToken) {
      const refresh = refreshToken ?? getRefresh();
      if (refresh) {
        // keepalive: the request still goes out if the page navigates away.
        fetch(`${API_URL}/auth/logout`, {
          method: 'POST',
          keepalive: true,
          headers: { 'Content-Type': 'application/json', ...clientHeaders },
          body: JSON.stringify({ refreshToken: refresh }),
        }).catch(() => {
          // Best effort: the tokens are cleared below either way.
          console.warn('api: POST /auth/logout got no response; the server session will expire on its own');
        });
      }
      if (!refreshToken) api.setToken(null);
    },
    get: (path) => request('GET', path),
    post: (path, body) => request('POST', path, body),
    put: (path, body) => request('PUT', path, body),
    patch: (path, body) => request('PATCH', path, body),
    del: (path) => request('DELETE', path),
  };

  // Single-flight: requests that hit 401 together share one refresh.
  let refreshing: Promise<RefreshResult> | null = null;

  async function refreshSession(sentToken: string | null): Promise<RefreshResult> {
    // Another request (or tab) already refreshed since this one was sent.
    const current = getToken();
    if (sentToken && current && current !== sentToken) return 'refreshed';
    refreshing ??= doRefresh().finally(() => { refreshing = null; });
    return refreshing;
  }

  async function doRefresh(): Promise<RefreshResult> {
    const used = getRefresh();
    if (!used) return 'rejected';
    let res: Response;
    try {
      res = await fetch(`${API_URL}/auth/refresh`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ...clientHeaders },
        body: JSON.stringify({ refreshToken: used }),
      });
    } catch (e) {
      console.warn(`api: POST /auth/refresh got no response (${e instanceof Error ? e.name : 'error'})`);
      return 'failed';
    }
    if (res.ok) {
      try {
        const data = (await res.json()) as { token: string; refreshToken: string };
        api.setToken(data.token, undefined, data.refreshToken);
        return 'refreshed';
      } catch {
        console.error(`api: POST /auth/refresh returned an unreadable body (status=${res.status} requestId=${res.headers.get('X-Request-Id') ?? '-'})`);
        return 'failed';
      }
    }
    // Another tab sharing this storage rotated the token first.
    if (getRefresh() !== used && getToken()) return 'refreshed';
    return res.status === 401 || res.status === 400 ? 'rejected' : 'failed';
  }

  // A token from before server sessions existed has no refresh token; trade
  // it for a session once, so this deploy doesn't sign anyone out.
  let upgradeChecked = false;
  async function upgradeLegacySession() {
    upgradeChecked = true;
    const token = getToken();
    if (!token || getRefresh()) return;
    try {
      const res = await fetch(`${API_URL}/auth/session/upgrade`, {
        method: 'POST',
        headers: { ...clientHeaders, Authorization: `Bearer ${token}` },
      });
      if (!res.ok) {
        console.warn(`api: POST /auth/session/upgrade failed (status=${res.status} requestId=${res.headers.get('X-Request-Id') ?? '-'})`);
        return;
      }
      const data = (await res.json()) as { token: string; refreshToken: string };
      api.setToken(data.token, undefined, data.refreshToken);
    } catch {
      /* offline or unreadable reply: try again on the next page load */
    }
  }

  async function request<T>(method: string, path: string, body?: unknown, retried = false): Promise<T> {
    if (!upgradeChecked && !path.startsWith('/auth/')) await upgradeLegacySession();
    const headers: Record<string, string> = { ...clientHeaders };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const token = getToken();
    if (token) headers.Authorization = `Bearer ${token}`;

    let res: Response;
    try {
      res = await fetch(`${API_URL}${path}`, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
      });
    } catch (e) {
      const err = apiErrorFromFetchFailure(e);
      logApiFailure(method, path, err, e);
      throw err;
    }
    if (res.status === 401 && !retried && !path.startsWith('/auth/')) {
      const result = await refreshSession(token);
      if (result === 'refreshed') return request<T>(method, path, body, true);
      // Couldn't reach the server to refresh: keep the session and fail
      // this request like any other network error.
      if (result === 'failed') {
        const err = new ApiError(res.status, 'Your session could not be refreshed. Check your connection and try again.', {
          code: 'session_refresh_failed',
          requestId: res.headers.get('X-Request-Id') ?? undefined,
        });
        logApiFailure(method, path, err);
        throw err;
      }
    }
    if (res.status === 401) {
      api.setToken(null);
      api.onUnauthorized?.();
    }
    if (!res.ok) {
      const err = await apiErrorFromResponse(res);
      logApiFailure(method, path, err);
      throw err;
    }
    // 2xx: an empty body (204) is undefined; a body that isn't JSON (a
    // proxy page in front of the API) is a server failure, not a crash.
    let text: string;
    try {
      text = await res.text();
    } catch (e) {
      const err = apiErrorFromFetchFailure(e);
      logApiFailure(method, path, err, e);
      throw err;
    }
    if (!text) return undefined as T;
    try {
      return JSON.parse(text) as T;
    } catch {
      const err = new ApiError(res.status, SERVER_ERROR_MESSAGE, {
        code: 'invalid_response',
        requestId: res.headers.get('X-Request-Id') ?? undefined,
      });
      console.error(`api: ${method} ${logPath(path)} returned a body that isn't JSON (status=${res.status} requestId=${err.requestId ?? '-'} contentType=${res.headers.get('Content-Type') ?? '-'})`);
      throw err;
    }
  }

  return api;
}

/** Downloads a file (e.g. a CSV export) from an authenticated endpoint. */
export async function downloadAuthed(api: Api, path: string, filename: string): Promise<void> {
  const token = api.getToken();
  let res: Response;
  try {
    res = await fetch(`${API_URL}${path}`, { headers: token ? { Authorization: `Bearer ${token}` } : {} });
  } catch (e) {
    const err = apiErrorFromFetchFailure(e);
    logApiFailure('GET', path, err, e);
    throw err;
  }
  if (!res.ok) {
    const err = await apiErrorFromResponse(res);
    logApiFailure('GET', path, err);
    throw err;
  }
  let blob: Blob;
  try {
    blob = await res.blob();
  } catch (e) {
    const err = apiErrorFromFetchFailure(e);
    logApiFailure('GET', path, err, e);
    throw err;
  }
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
