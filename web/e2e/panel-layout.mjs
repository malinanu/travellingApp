// Opens every admin and vendor page at phone and tablet sizes, on a touch
// screen, and fails when one breaks:
//   - the page scrolls sideways, or a control sits past the right edge;
//   - a button, link, field or switch takes a tap smaller than 44px (Apple
//     and Android's minimum), or a checkbox is smaller than 20px.
// The API is replayed from fixtures/<app>.json, so no server or database is
// needed. See README.md for recording new fixtures.
//
//   node panel-layout.mjs --app admin --base http://localhost:3001 [--shots dir]
//   node panel-layout.mjs --app admin --base http://localhost:3001 --record --token <jwt>

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

const here = path.dirname(fileURLToPath(import.meta.url));
const arg = (name, fallback) => {
  const i = process.argv.indexOf(`--${name}`);
  if (i < 0) return fallback;
  const next = process.argv[i + 1];
  return next && !next.startsWith('--') ? next : true;
};

const app = arg('app');
const base = arg('base');
const api = arg('api', process.env.NEXT_PUBLIC_API_URL || 'http://localhost:8881');
const record = arg('record', false) === true;
const shots = arg('shots', '');
const only = arg('pages', '');
if (!['admin', 'vendor'].includes(app) || !base) {
  console.error('usage: node panel-layout.mjs --app admin|vendor --base <url> [--record --token <jwt>] [--shots dir]');
  process.exit(2);
}

const tokenKey = app === 'admin' ? 'spotto_admin_token' : 'spotto_vendor_token';
// Replays don't check the token; any non-empty value signs the panel in.
const token = record ? arg('token') : 'layout-check';
const fixturesFile = path.join(here, 'fixtures', `${app}.json`);
const allPages = JSON.parse(fs.readFileSync(path.join(here, 'pages.json'), 'utf8'))[app];
const pages = only ? only.split(',') : allPages;

const sizes = [
  { name: 'phone-375', width: 375, height: 812 },
  { name: 'phone-414', width: 414, height: 896 },
  { name: 'tablet-768-portrait', width: 768, height: 1024 },
  { name: 'tablet-1024-landscape', width: 1024, height: 768 },
  { name: 'tablet-1024-portrait', width: 1024, height: 1366 },
  { name: 'tablet-1366-landscape', width: 1366, height: 1024 },
];

const fixtures = record ? {} : JSON.parse(fs.readFileSync(fixturesFile, 'utf8'));
const missing = new Set();
const apiOrigin = new URL(api).origin;

function keyOf(method, url) {
  const u = new URL(url);
  return { exact: `${method} ${u.pathname}${u.search}`, path: `${method} ${u.pathname}` };
}

const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || undefined });
const failures = [];

for (const size of sizes) {
  const context = await browser.newContext({
    viewport: { width: size.width, height: size.height },
    hasTouch: true,
    isMobile: true,
    deviceScaleFactor: 1,
  });
  await context.addInitScript(([k, v]) => localStorage.setItem(k, v), [tokenKey, token]);
  // Nothing leaves the machine: map tiles, fonts and other hosts are cut off.
  await context.route(
    (url) => url.origin !== new URL(base).origin && url.origin !== apiOrigin,
    (route) => route.abort(),
  );
  if (record) {
    context.on('response', async (res) => {
      if (!res.url().startsWith(apiOrigin) || res.request().method() === 'OPTIONS') return;
      try {
        const body = await res.text();
        const { exact, path: p } = keyOf(res.request().method(), res.url());
        const entry = { status: res.status(), contentType: res.headers()['content-type'] || 'application/json', body };
        fixtures[exact] = entry;
        fixtures[p] ??= entry;
      } catch {
        // A redirect or an aborted request has no body.
      }
    });
  } else {
    await context.route(`${apiOrigin}/**`, (route) => {
      const req = route.request();
      if (req.method() === 'OPTIONS') return route.fulfill({ status: 204 });
      const { exact, path: p } = keyOf(req.method(), req.url());
      const hit = fixtures[exact] || fixtures[p];
      if (!hit) {
        missing.add(p);
        return route.fulfill({ status: 404, contentType: 'application/json', body: '{"error":"no fixture"}' });
      }
      return route.fulfill({ status: hit.status, contentType: hit.contentType, body: hit.body });
    });
  }

  for (const pagePath of pages) {
    const page = await context.newPage();
    const where = `${app} ${pagePath} at ${size.name} (${size.width}x${size.height})`;
    try {
      // Load, then up to 10 s for the network to go quiet. Under Playwright
      // 1.55 the map pages never counted as quiet in CI, so waiting for that
      // alone timed out on every map page; the wait for "Loading…" below
      // still holds the measurement until the page has its data.
      await page.goto(base + pagePath, { waitUntil: 'load', timeout: 45000 });
      await page.waitForLoadState('networkidle', { timeout: 10000 }).catch(() => {});
      await page
        .waitForFunction(() => !/Loading…|Loading\.\.\./.test(document.body.innerText), null, { timeout: 15000 })
        .catch(() => {});
      await page.waitForTimeout(400);
      const result = await page.evaluate(measure);
      if (result.docOverflow > 1) failures.push(`${where}: the page scrolls sideways by ${result.docOverflow}px`);
      for (const o of result.offscreen) failures.push(`${where}: ${o} sits past the right edge`);
      for (const s of result.small) failures.push(`${where}: ${s}`);
      if (shots) {
        fs.mkdirSync(shots, { recursive: true });
        await page.screenshot({ path: path.join(shots, `${app}${pagePath.replace(/\//g, '_') || '_home'}__${size.name}.png`) });
      }
    } catch (e) {
      failures.push(`${where}: didn't load (${String(e.message).split('\n')[0]})`);
    }
    await page.close();
  }
  await context.close();
}
await browser.close();

if (record) {
  fs.mkdirSync(path.dirname(fixturesFile), { recursive: true });
  const sorted = Object.fromEntries(Object.entries(fixtures).sort(([a], [b]) => a.localeCompare(b)));
  fs.writeFileSync(fixturesFile, JSON.stringify(sorted, null, 1) + '\n');
  console.log(`recorded ${Object.keys(sorted).length} responses to ${path.relative(process.cwd(), fixturesFile)}`);
}
if (missing.size) console.log(`no fixture for (pages showed their error state): ${[...missing].sort().join(', ')}`);

const unique = [...new Set(failures)];
if (unique.length) {
  console.log(`\n${unique.length} problem(s):`);
  for (const f of unique) console.log(`  ✗ ${f}`);
  process.exit(1);
}
console.log(`✓ ${app}: ${pages.length} pages at ${sizes.length} sizes, nothing broke`);

// Runs in the page.
function measure() {
  const vw = document.documentElement.clientWidth;
  const docOverflow = document.documentElement.scrollWidth - vw;
  const clipped = (el) => {
    for (let p = el.parentElement; p; p = p.parentElement) {
      const cs = getComputedStyle(p);
      if (/(auto|scroll|hidden|clip)/.test(cs.overflowX)) return true;
    }
    return false;
  };
  const hidden = (el) => {
    const cs = getComputedStyle(el);
    return cs.visibility === 'hidden' || el.closest('[aria-hidden=true],[inert]');
  };
  const name = (el) =>
    `${el.tagName.toLowerCase()} "${(el.getAttribute('aria-label') || el.innerText || el.getAttribute('placeholder') || el.type || '').trim().replace(/\s+/g, ' ').slice(0, 40)}"`;

  const offscreen = [];
  const small = [];
  for (const raw of document.querySelectorAll('a[href],button,input,select,textarea,[role=button],[role=tab]')) {
    if (raw.type === 'hidden' || hidden(raw)) continue;
    const rb = raw.getBoundingClientRect();
    // A visually hidden checkbox (a switch) is tapped through its label.
    const el = rb.width <= 2 && rb.height <= 2 && raw.closest('label') ? raw.closest('label') : raw;
    const b = el.getBoundingClientRect();
    if (b.width === 0 || b.height === 0) continue;
    const cs = getComputedStyle(el);
    if (cs.position === 'fixed' && b.left >= vw) continue; // a drawer parked off screen
    if (b.right > vw + 1 && !clipped(el)) offscreen.push(name(el));
    // A touch ring (::after, see globals.css) counts toward the tap size.
    const ring = getComputedStyle(el, '::after');
    let w = b.width;
    let h = b.height;
    if (ring.content && ring.content !== 'none' && ring.position === 'absolute') {
      w = Math.max(w, parseFloat(ring.width) || 0);
      h = Math.max(h, parseFloat(ring.height) || 0);
    }
    const box = el.tagName === 'INPUT' && (el.type === 'checkbox' || el.type === 'radio');
    const min = box ? 20 : 44;
    if (Math.round(w) < min || Math.round(h) < min) small.push(`${name(el)} takes a ${Math.round(w)}x${Math.round(h)} tap (needs ${min}x${min})`);
  }
  return { docOverflow, offscreen: offscreen.slice(0, 5), small: small.slice(0, 15) };
}
