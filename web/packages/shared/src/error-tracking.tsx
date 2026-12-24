'use client';

// Browser error tracking (Sentry) for the admin and vendor portals.
//
// Off unless the portal's container has SENTRY_DSN set: the DSN is read at
// runtime from the portal's own GET /client-config route (so it can be set
// in Portainer without rebuilding the image), and the Sentry SDK is only
// downloaded when a DSN comes back. No user id, email, cookies, auth headers
// or query strings are sent (error-scrub.ts).

import { useEffect } from 'react';

import { scrubBreadcrumb, scrubEvent, type ScrubbableBreadcrumb, type ScrubbableEvent } from './error-scrub';

export interface ClientErrorConfig {
  dsn: string;
  environment: string;
}

type SentryModule = typeof import('@sentry/browser');

let sentry: SentryModule | null = null;
let state: 'unknown' | 'starting' | 'off' | 'on' = 'unknown';
// Errors from error boundaries that land before the SDK has loaded.
const early: unknown[] = [];

function turnOff() {
  state = 'off';
  early.length = 0;
}

async function start(app: string) {
  if (state !== 'unknown' || typeof window === 'undefined') return;
  state = 'starting';
  let cfg: ClientErrorConfig | null = null;
  try {
    const res = await fetch('/client-config', { cache: 'no-store' });
    if (res.ok) cfg = ((await res.json()) as { sentry?: ClientErrorConfig }).sentry ?? null;
  } catch {
    // offline or the route is missing: stay off
  }
  if (!cfg?.dsn) return turnOff();
  let S: SentryModule;
  try {
    S = await import('@sentry/browser');
  } catch {
    return turnOff();
  }
  S.init({
    dsn: cfg.dsn,
    environment: cfg.environment,
    // Collect no user info, cookies, headers, query strings or bodies;
    // beforeSend scrubs whatever slips through.
    dataCollection: {
      userInfo: false,
      cookies: false,
      httpHeaders: false,
      urlQueryParams: false,
      httpBodies: [],
      stackFrameVariables: false,
    },
    // Errors only: no performance tracing or session replay.
    tracesSampleRate: 0,
    initialScope: { tags: { app } },
    // The scrubbers edit the objects in place; the casts only bridge
    // their loose types to Sentry's.
    beforeSend: (event) => scrubEvent(event as unknown as ScrubbableEvent) as unknown as typeof event,
    beforeBreadcrumb: (crumb) => scrubBreadcrumb(crumb as unknown as ScrubbableBreadcrumb) as unknown as typeof crumb,
  });
  sentry = S;
  state = 'on';
  for (const err of early.splice(0)) S.captureException(err);
}

/** Reports an error caught by an error boundary (window errors are caught automatically). */
export function reportError(error: unknown) {
  if (sentry) sentry.captureException(error);
  else if (state !== 'off' && early.length < 10) early.push(error);
}

/** Mount once in the root layout. Renders nothing. */
export function ErrorTracking({ app }: { app: 'admin' | 'vendor' }) {
  useEffect(() => {
    void start(app);
  }, [app]);
  return null;
}
