// Browser error-tracking settings, read from this container's environment at
// request time so they can change in Portainer without a rebuild. Nothing
// here is secret: a Sentry DSN only lets a browser send error reports.
export const dynamic = 'force-dynamic';

export function GET() {
  const dsn = (process.env.SENTRY_DSN ?? '').trim();
  const body = {
    sentry: dsn
      ? {
          dsn,
          environment: (process.env.SENTRY_ENVIRONMENT ?? '').trim() || process.env.NODE_ENV || 'production',
        }
      : null,
  };
  return Response.json(body, { headers: { 'Cache-Control': 'no-store' } });
}
