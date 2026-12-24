// Run with: node --experimental-strip-types --test packages/shared/src/error-scrub.test.ts
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { scrubBreadcrumb, scrubEvent, scrubText, scrubUrl } from './error-scrub.ts';

test('scrubText removes emails, tokens, secrets and long numbers', () => {
  assert.equal(scrubText('No vendor for jane.doe+x@example.co.uk'), 'No vendor for [email]');
  assert.equal(scrubText('Authorization: Bearer abc.def-123'), 'Authorization: Bearer [token]');
  assert.equal(
    scrubText('bad jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.c2lnbmF0dXJlLXZhbHVl here'),
    'bad jwt [token] here',
  );
  assert.equal(scrubText('reset?token=abc123&x=1'), 'reset?token=[redacted]&x=1');
  assert.equal(scrubText('password=hunter2 code=443211'), 'password=[redacted] code=[redacted]');
  assert.equal(scrubText('call +94 77 123 4567 now'), 'call [number] now');
  assert.equal(scrubText('Cannot read properties of undefined (reading "id")'), 'Cannot read properties of undefined (reading "id")');
  assert.equal(scrubText('HTTP 500 on /admin/vendors/42'), 'HTTP 500 on /admin/vendors/42');
});

test('scrubUrl drops query and fragment', () => {
  assert.equal(scrubUrl('https://admin.example.com/reset?token=abc#x'), 'https://admin.example.com/reset');
  assert.equal(scrubUrl('/vendors/12/edit'), '/vendors/12/edit');
});

test('scrubEvent strips user, cookies, auth headers and request body', () => {
  const event = scrubEvent({
    message: 'failed for a@b.com',
    user: { id: 'u1', email: 'a@b.com', ip_address: '1.2.3.4' },
    request: {
      url: 'https://vendor.example.com/login?email=a@b.com',
      headers: { Authorization: 'Bearer x', Cookie: 's=1', 'User-Agent': 'UA', Referer: 'https://x/?t=1' },
      cookies: { s: '1' },
      query_string: 'email=a@b.com',
      data: { password: 'p' },
    },
    exception: { values: [{ value: 'Token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.c2lnbmF0dXJlLXZhbHVl expired' }] },
    breadcrumbs: [
      { category: 'fetch', data: { url: 'https://api.example.com/auth/login?next=/x', method: 'POST' } },
      { category: 'console', message: 'login a@b.com', data: { arguments: ['login', { email: 'a@b.com', n: 1 }] } },
    ],
    extra: { accessToken: 'zzz', note: 'mail me at a@b.com' },
  });
  assert.equal(event.user, undefined);
  assert.equal(event.message, 'failed for [email]');
  assert.deepEqual(event.request, { url: 'https://vendor.example.com/login', headers: { 'User-Agent': 'UA' } });
  assert.equal(event.exception?.values?.[0].value, 'Token [token] expired');
  assert.equal(event.breadcrumbs?.[0].data?.url, 'https://api.example.com/auth/login');
  assert.equal(event.breadcrumbs?.[0].data?.method, 'POST');
  assert.equal(event.breadcrumbs?.[1].message, 'login [email]');
  assert.deepEqual(event.breadcrumbs?.[1].data?.arguments, ['login', { email: '[redacted]', n: 1 }]);
  assert.deepEqual(event.extra, { accessToken: '[redacted]', note: 'mail me at [email]' });
});

test('scrubBreadcrumb scrubs navigation from/to', () => {
  const crumb = scrubBreadcrumb({ category: 'navigation', data: { from: '/a?code=1', to: '/b#t' } });
  assert.deepEqual(crumb.data, { from: '/a', to: '/b' });
});
