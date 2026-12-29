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
// step names what the script is doing, so a timeout says where it stopped.
let step = 'starting';
let lastPage = null;
const recent = []; // the last API answers, shown when a flow stops
const notOk = []; // every API call that failed or answered 4xx, shown when a flow stops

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

// stayLocal cuts the page off from every host but its panel and the API, as
// panel-layout.mjs does, so the map pages don't pull tiles, fonts and
// sprites from the public tile server during the check.
async function stayLocal(page, base) {
  const own = new URL(base).origin;
  await page.route((url) => url.origin !== own && url.origin !== apiOrigin, (route) => route.abort());
}

// settle opens a page and waits for it to load, then gives the network up
// to 10 seconds to go quiet. Under Playwright 1.55 the map pages (admin
// /destinations and /geo, vendor /profile) never counted as quiet in CI, so
// waiting for that alone timed out on every map page. A page that is still
// busy after the load event is logged with what it is waiting on, not failed;
// 5xx answers, thrown errors and the crash screen still fail it.
async function settle(page, url, timeout) {
  const pending = new Set();
  const start = (r) => pending.add(r);
  const end = (r) => pending.delete(r);
  page.on('request', start);
  page.on('requestfinished', end);
  page.on('requestfailed', end);
  try {
    await page.goto(url, { waitUntil: 'load', timeout });
    const quiet = await page.waitForLoadState('networkidle', { timeout: 10000 }).then(() => true, () => false);
    if (!quiet) {
      const open = [...pending].slice(0, 5).map((r) => { const u = new URL(r.url()); return u.origin + u.pathname; });
      console.log(`panel-flows: ${new URL(url).pathname} still busy after load: ${open.join(', ') || 'nothing tracked'}`);
    }
  } finally {
    page.off('request', start);
    page.off('requestfinished', end);
    page.off('requestfailed', end);
  }
}

// watch records, per page, every API call that answered 5xx and every
// error the page threw.
function watch(page, app) {
  const state = { current: '', bad: failures };
  page.on('response', (r) => {
    if (r.url().startsWith(apiOrigin)) {
      const line = `${r.request().method()} ${new URL(r.url()).pathname} ${r.status()}`;
      recent.push(line);
      if (recent.length > 12) recent.shift();
      if (r.status() >= 400 && r.status() < 500 && notOk.length < 30) {
        r.text().then((b) => notOk.push(`${line} ${b.slice(0, 120)}`), () => notOk.push(line));
      }
    }
    if (r.url().startsWith(apiOrigin) && r.status() >= 500) {
      state.bad.push(`${app} ${state.current}: ${r.request().method()} ${new URL(r.url()).pathname} answered ${r.status()}`);
    }
  });
  page.on('requestfailed', (q) => {
    if (q.url().startsWith(apiOrigin) && notOk.length < 30) {
      notOk.push(`${q.method()} ${new URL(q.url()).pathname} failed: ${q.failure()?.errorText}`);
    }
  });
  page.on('pageerror', (e) => state.bad.push(`${app} ${state.current}: page threw ${e.message.split('\n')[0]}`));
  return state;
}

async function visitAll(page, state, app, base) {
  for (const p of pages[app]) {
    if (p === '/login') continue;
    state.current = p;
    await settle(page, base + p, 30000).catch((e) => state.bad.push(`${app} ${p}: ${e.message.split('\n')[0]}`));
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
  lastPage = page;
  await stayLocal(page, base);
  const state = watch(page, 'admin');
  step = 'admin sign-in';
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
  step = 'admin pages';
  await visitAll(page, state, 'admin', base);

  // Approve the pending business from the Vendors screen.
  state.current = '/vendors (approve)';
  const name = env('PENDING_BUSINESS');
  step = 'admin: find the pending business on the Vendors screen';
  await page.goto(base + '/vendors', { waitUntil: 'networkidle' });
  await page.getByPlaceholder(/Search name/).fill(name);
  // Narrow layouts draw a list and a sheet; take the copy on screen.
  await page.locator(`button:has-text("${name}") >> visible=true`).first().click();
  step = 'admin: press Approve';
  const approved = page.waitForResponse((r) => r.url().includes('/approve') && r.request().method() === 'POST', { timeout: 15000 });
  await page.locator('button:text-is("Approve") >> visible=true').first().click();
  const res = await approved.catch(() => null);
  if (!res || res.status() >= 300) state.bad.push(`admin /vendors: Approve answered ${res ? res.status() : 'nothing'}`);
  await page.close();
}

async function vendorFlow(browser) {
  const base = env('VENDOR_URL');
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  lastPage = page;
  await stayLocal(page, base);
  const state = watch(page, 'vendor');
  step = 'vendor sign-in';
  state.current = '/login';
  await page.goto(base + '/login', { waitUntil: 'networkidle' });
  await page.locator('input[autocomplete=email]').fill(env('VENDOR_EMAIL'));
  await page.locator('input[autocomplete=current-password]').fill(env('VENDOR_PASSWORD'));
  // Enter submits the form, as a phone keyboard's Go key does, and can't be
  // blocked by a banner over the button.
  await page.locator('input[autocomplete=current-password]').press('Enter');
  const ok = await page.waitForURL((u) => !u.pathname.startsWith('/login'), { timeout: 15000 }).then(() => true, () => false);
  if (!ok) {
    failures.push('vendor: sign-in did not finish');
  } else {
    step = 'vendor pages';
    await visitAll(page, state, 'vendor', base);
  }
  await page.close();
}

// stopped records where a flow broke off, with what the page showed.
async function stopped(e) {
  failures.push(`panel-flows stopped during "${step}": ${e.message.split('\n')[0]}`);
  if (lastPage && !lastPage.isClosed()) {
    failures.push(`  page was ${lastPage.url()}`);
    failures.push(`  last API answers: ${recent.join(', ')}`);
    failures.push(`  API calls that failed or answered 4xx: ${notOk.join(' | ') || 'none'}`);
    const main = lastPage.locator('main');
    const text = await ((await main.count()) ? main.first() : lastPage.locator('body')).innerText().catch(() => '');
    failures.push(`  it showed: ${text.replace(/\s+/g, ' ').slice(0, 600)}`);
    if (shots) await lastPage.screenshot({ path: path.join(shots, `stopped-${step.replace(/\W+/g, '-')}.png`), fullPage: true }).catch(() => {});
  }
}

const browser = await chromium.launch();
try {
  // Each flow runs even when the other breaks off.
  await adminFlow(browser).catch(stopped);
  await vendorFlow(browser).catch(stopped);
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
