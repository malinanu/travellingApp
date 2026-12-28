// Drives the real admin and vendor panels against a real API (the Go
// end-to-end harness starts it on a throwaway database), the way staff and
// businesses use them:
//   - the admin signs in with email, password and a 2FA code, opens every
//     admin page, then finds a pending business and approves it;
//   - a vendor signs in and opens every vendor page.
// A page fails when the API answers it with a server error (5xx), the page
// throws, or it shows the panel's crash screen. Nothing here talks to any
// outside service: the API's own outside calls are faked by the harness.
//
// Run by `go test -tags e2e -run TestPanelScreens ./e2e/` (see
// server/e2e/README.md), which passes everything below in the environment:
//   ADMIN_URL VENDOR_URL API_URL
//   ADMIN_EMAIL ADMIN_PASSWORD ADMIN_TOTP_SECRET
//   VENDOR_EMAIL VENDOR_PASSWORD PENDING_BUSINESS SHOTS_DIR (optional)

import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const here = path.dirname(fileURLToPath(import.meta.url));
const env = (k) => {
  const v = process.env[k];
  if (!v) { console.error(`panel-flows: ${k} is not set`); process.exit(2); }
  return v;
};
const pages = JSON.parse(fs.readFileSync(path.join(here, 'pages.json'), 'utf8'));
const apiOrigin = new URL(env('API_URL')).origin;
const shots = process.env.SHOTS_DIR || '';
const failures = [];

// totp is the current 6-digit code for a base32 secret (RFC 6238, SHA-1,
// 30-second steps), as an authenticator app shows it.
function totp(secret, at = Date.now()) {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  let bits = '';
  for (const ch of secret.replace(/=+$/, '').toUpperCase()) {
    bits += alphabet.indexOf(ch).toString(2).padStart(5, '0');
  }
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30000)));
  const h = crypto.createHmac('sha1', key).update(counter).digest();
  const o = h[h.length - 1] & 0xf;
  const n = ((h[o] & 0x7f) << 24) | (h[o + 1] << 16) | (h[o + 2] << 8) | h[o + 3];
  return String(n % 1e6).padStart(6, '0');
}

// watch records, per page, every API call that answered 5xx and every
// error the page threw.
function watch(page, app) {
  const state = { current: '', bad: [] };
  page.on('response', (r) => {
    if (r.url().startsWith(apiOrigin) && r.status() >= 500) {
      state.bad.push(`${app} ${state.current}: ${r.request().method()} ${new URL(r.url()).pathname} answered ${r.status()}`);
    }
  });
  page.on('pageerror', (e) => state.bad.push(`${app} ${state.current}: page threw ${e.message.split('\n')[0]}`));
  return state;
}

async function visitAll(page, state, app, base) {
  for (const p of pages[app]) {
    if (p === '/login') continue;
    state.current = p;
    await page.goto(base + p, { waitUntil: 'networkidle', timeout: 30000 }).catch((e) => state.bad.push(`${app} ${p}: ${e.message.split('\n')[0]}`));
    // The panels' error boundary (app/error.tsx) shows a "500" heading.
    if (await page.getByRole('heading', { name: /^500/ }).count()) {
      state.bad.push(`${app} ${p}: shows the crash screen`);
    }
    if (new URL(page.url()).pathname.startsWith('/login')) {
      state.bad.push(`${app} ${p}: sent back to sign-in`);
    }
    if (shots) await page.screenshot({ path: path.join(shots, `${app}${p.replaceAll('/', '_') || '_home'}.png`) });
  }
}

async function adminFlow(browser) {
  const base = env('ADMIN_URL');
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  const state = watch(page, 'admin');
  state.current = '/login';
  await page.goto(base + '/login', { waitUntil: 'networkidle' });
  await page.locator('input[type=email]').fill(env('ADMIN_EMAIL'));
  await page.locator('input[type=password]').fill(env('ADMIN_PASSWORD'));
  await page.getByRole('button', { name: 'Continue' }).click();
  // A code can be used once; if the harness just used this one, wait for
  // the next.
  for (let attempt = 0; attempt < 2; attempt++) {
    const boxes = page.locator('input[inputmode=numeric]');
    await boxes.first().waitFor({ timeout: 15000 });
    const code = totp(env('ADMIN_TOTP_SECRET'), Date.now() + attempt * 30000);
    if (attempt) await page.waitForTimeout(30000 - (Date.now() % 30000) + 500);
    for (let i = 0; i < 6; i++) await boxes.nth(i).fill(code[i]);
    await page.getByRole('button', { name: /Verify/ }).click();
    const ok = await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 10000 }).then(() => true, () => false);
    if (ok) break;
    if (attempt) failures.push('admin: sign-in with the 2FA code did not finish');
  }
  await visitAll(page, state, 'admin', base);

  // Approve the pending business from the Vendors screen.
  state.current = '/vendors (approve)';
  const name = env('PENDING_BUSINESS');
  await page.goto(base + '/vendors', { waitUntil: 'networkidle' });
  await page.getByPlaceholder(/Search name/).fill(name);
  await page.getByText(name).first().click();
  const approved = page.waitForResponse((r) => r.url().includes('/approve') && r.request().method() === 'POST', { timeout: 15000 });
  await page.getByRole('button', { name: 'Approve', exact: true }).click();
  const res = await approved.catch(() => null);
  if (!res || res.status() >= 300) state.bad.push(`admin /vendors: Approve answered ${res ? res.status() : 'nothing'}`);
  failures.push(...state.bad);
  await page.close();
}

async function vendorFlow(browser) {
  const base = env('VENDOR_URL');
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const state = watch(page, 'vendor');
  state.current = '/login';
  await page.goto(base + '/login', { waitUntil: 'networkidle' });
  await page.locator('input[autocomplete=email]').fill(env('VENDOR_EMAIL'));
  await page.locator('input[autocomplete=current-password]').fill(env('VENDOR_PASSWORD'));
  await page.locator('form button[type=submit]').click();
  const ok = await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 15000 }).then(() => true, () => false);
  if (!ok) {
    failures.push('vendor: sign-in did not finish');
  } else {
    await visitAll(page, state, 'vendor', base);
  }
  failures.push(...state.bad);
  await page.close();
}

const browser = await chromium.launch();
try {
  await adminFlow(browser);
  await vendorFlow(browser);
} catch (e) {
  failures.push(`panel-flows stopped: ${e.message.split('\n')[0]}`);
} finally {
  await browser.close();
}
const checked = pages.admin.length + pages.vendor.length - 2;
if (failures.length) {
  console.log(`panel-flows: ${failures.length} problem(s) on ${checked} pages:`);
  for (const f of failures) console.log('  ' + f);
  process.exit(1);
}
console.log(`panel-flows: ${checked} pages opened against the real API with no server errors; pending business approved from the Vendors screen`);
