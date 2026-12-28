// k6 test of the money and QR paths at the same moment, on the test copy:
// vendors signing up, choosing a package and paying; boosts; travellers
// booking and paying; deal and loyalty QR scans. See README.md.
//
//   psql "$DATABASE_URL" -f scripts/loadtest/payments-prep.sql
//   PAYHERE_MERCHANT_ID=LOADTEST01 PAYHERE_MERCHANT_SECRET=... \
//   TOKENS_FILE=/tmp/spotto-tokens.json BASE_URL=http://localhost:8881 \
//   k6 run scripts/loadtest/payments-qr.js
//   psql "$DATABASE_URL" -v since="'<start time>'" -f scripts/loadtest/payments-verify.sql
//
// No gateway is called. Checkouts are only created on the API; the test
// then plays PayHere's part by posting the signed server-to-server
// notification itself, signed with a made-up merchant secret that the API
// under test was started with. Start the API with outbound HTTP blocked
// (HTTPS_PROXY pointing nowhere) so nothing can reach PayHere or PayPal.
//
// Rates (per second) and how long: SIGNUP_RATE (2), BOOST_RATE (2),
// BOOK_RATE (10), QR_RATE (20), LOYALTY_RATE (10), DURATION (3m). Booking
// slots: BOOK_SERVICES (20 vendors), BOOK_DAYS (2), BOOK_HOURS (3).
import http from 'k6/http';
import crypto from 'k6/crypto';
import { check } from 'k6';
import { SharedArray } from 'k6/data';
import { Counter } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://localhost:8881';
const MID = __ENV.PAYHERE_MERCHANT_ID || 'LOADTEST01';
const SECRET = __ENV.PAYHERE_MERCHANT_SECRET;
if (!SECRET) throw new Error('PAYHERE_MERCHANT_SECRET: the made-up secret the test API was started with');
const DURATION = __ENV.DURATION || '3m';
const rate = (n, d) => Number(__ENV[n] || d);

const T = new SharedArray('tokens', () => [JSON.parse(open(__ENV.TOKENS_FILE || '/tmp/spotto-tokens.json'))])[0];

// What must never happen. Each should end at 0.
const doubleRedeem = new Counter('bug_coupon_redeemed_twice');
const doubleStamp = new Counter('bug_loyalty_qr_used_twice');
const doubleSignup = new Counter('bug_same_email_registered_twice');
const notActive = new Counter('bug_paid_plan_not_active');
const serverErrors = new Counter('server_errors_5xx');
// What happened, to compare with the database afterwards.
const plansPaid = new Counter('plans_paid');
const plansPaidTwice = new Counter('plans_paid_twice');
const boostsPaid = new Counter('boosts_paid');
const bookingsPaid = new Counter('bookings_paid');
const bookingsFull = new Counter('bookings_refused_full');
const couponsRedeemed = new Counter('coupons_redeemed');
const stamps = new Counter('loyalty_scans_counted');

function scenario(exec, perSecond) {
  return { executor: 'constant-arrival-rate', rate: perSecond, timeUnit: '1s', duration: DURATION,
    preAllocatedVUs: Math.max(10, perSecond * 4), maxVUs: Math.max(50, perSecond * 30), exec };
}
const ENDPOINTS = [
  'POST /auth/register', 'POST /vendor/billing/checkout', 'POST /billing/payhere/notify', 'GET /vendor/billing',
  'POST /vendor/promotions/boost', 'POST /purchases/payhere/notify',
  'POST /bookings', 'POST /bookings/{id}/checkout', 'POST /payments/payhere/notify', 'GET /bookings/{id}/status',
  'POST /claims', 'GET /claims/{code}/status', 'POST /vendor/validate (deal)',
  'POST /me/loyalty/{placeId}/qr', 'POST /vendor/validate (loyalty)',
];
const perEndpoint = {};
for (const n of ENDPOINTS) perEndpoint[`http_req_duration{name:${n}}`] = ['max>=0'];
export const options = {
  scenarios: {
    vendorSignupPay: scenario('vendorSignupPay', rate('SIGNUP_RATE', 2)),
    boost: scenario('boost', rate('BOOST_RATE', 2)),
    booking: scenario('booking', rate('BOOK_RATE', 10)),
    dealQR: scenario('dealQR', rate('QR_RATE', 20)),
    loyaltyQR: scenario('loyaltyQR', rate('LOYALTY_RATE', 10)),
  },
  discardResponseBodies: false,
  summaryTrendStats: ['avg', 'p(50)', 'p(95)', 'p(99)', 'max', 'count'],
  thresholds: {
    bug_coupon_redeemed_twice: ['count==0'], bug_loyalty_qr_used_twice: ['count==0'],
    bug_same_email_registered_twice: ['count==0'], bug_paid_plan_not_active: ['count==0'],
    server_errors_5xx: ['count==0'],
    ...perEndpoint,
  },
};

const md5u = (s) => crypto.md5(s, 'hex').toUpperCase();
const SECRET_MD5 = md5u(SECRET);
const ip = () => `10.${100 + Math.floor(Math.random() * 100)}.${Math.floor(Math.random() * 256)}.${Math.floor(Math.random() * 256)}`;
const pick = (a) => a[Math.floor(Math.random() * a.length)];
const amount = (minor) => (minor / 100).toFixed(2);
const uid = () => `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;

function p(name, tok, addr, json = true) {
  const headers = { 'X-Forwarded-For': addr, 'X-Spotto-Client': 'loadtest' };
  if (tok) headers.Authorization = `Bearer ${tok}`;
  if (json) headers['Content-Type'] = 'application/json';
  return { headers, tags: { name }, timeout: '30s' };
}
function seen(res) {
  if (res.status >= 500 || res.status === 0) serverErrors.add(1, { name: res.request ? '' : '' });
  return res;
}
function call(method, path, name, tok, body, addr) {
  return seen(http.request(method, BASE + path, body === undefined ? null : JSON.stringify(body), p(name, tok, addr || ip())));
}
const json = (r) => { try { return r.json(); } catch (e) { return null; } };

// PayHere's server-to-server notification, as PayHere signs it.
function notifyReq(path, name, orderID, amt, paymentID, subID) {
  const f = { merchant_id: MID, order_id: orderID, payment_id: paymentID, payhere_amount: amt, payhere_currency: 'LKR', status_code: '2' };
  if (subID) f.subscription_id = subID;
  f.md5sig = md5u(MID + orderID + amt + 'LKR' + '2' + SECRET_MD5);
  const prm = p(name, null, '10.250.0.1', false);
  prm.headers['Content-Type'] = 'application/x-www-form-urlencoded';
  return ['POST', BASE + path, f, prm];
}
// PayHere retries a notification until it gets a 200, so each one is sent
// three times at once.
function notifyThrice(path, name, orderID, amt, paymentID, subID) {
  const r = notifyReq(path, name, orderID, amt, paymentID, subID);
  const out = http.batch([r, r, r]).map(seen);
  check(out, { [`${name} 200`]: (a) => a.every((x) => x.status === 200) });
  return out;
}

// A shared set of bookable slots: a few services with room for 3 bookings
// each, so many travellers race for the same seats.
export function setup() {
  const days = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'];
  const services = [];
  for (const v of T.vendors.slice(0, Number(__ENV.BOOK_SERVICES || 20))) {
    const r = call('POST', '/vendor/services', 'setup', v.token, {
      name: 'Load test session', type: 'session', capacity: 3, durationMins: 60, pricingMode: 'per_booking', priceMinor: 250000,
      availability: Object.fromEntries(days.map((d) => [d, [{ start: '00:00', end: '23:59' }]])),
    });
    const s = json(r);
    if (r.status === 201 && s) services.push({ id: s.id, placeId: v.vendorId });
  }
  if (!services.length) throw new Error('no bookable services: run payments-prep.sql and use session-type vendors');
  const slots = [];
  const d0 = new Date();
  // Few slots on purpose (BOOK_DAYS, BOOK_HOURS), so they fill and
  // travellers race for the last seat.
  for (let day = 1; day <= Number(__ENV.BOOK_DAYS || 2); day++) {
    for (let h = 3; h < 3 + Number(__ENV.BOOK_HOURS || 3); h++) {
      const t = new Date(Date.UTC(d0.getUTCFullYear(), d0.getUTCMonth(), d0.getUTCDate() + day, h, 30));
      slots.push(t.toISOString().replace('.000', ''));
    }
  }
  return { services, slots, started: new Date().toISOString() };
}

// A new vendor signs up, picks their package and pays. One in five pays two
// checkouts at once (two tabs). One in ten signs up twice with the same email
// at the same moment.
export function vendorSignupPay() {
  const email = `lt-pay-${uid()}@load.test`;
  const body = { email, password: 'Kandy-Lake-2026!', name: 'Load Test Owner', role: 'vendor',
    businessName: 'Load Test Cafe', category: 'restaurants', town: 'Colombo', lat: 6.92, lng: 79.86 };
  let reg;
  if (Math.random() < 0.1) {
    const r = ['POST', `${BASE}/auth/register`, JSON.stringify(body), p('POST /auth/register', null, ip())];
    const both = http.batch([r, r]).map(seen);
    if (both.filter((x) => x.status === 201).length > 1) doubleSignup.add(1);
    reg = both.find((x) => x.status === 201);
  } else {
    reg = call('POST', '/auth/register', 'POST /auth/register', null, body);
  }
  if (!reg || !check(reg, { 'registered': (r) => r.status === 201 })) return;
  const tok = json(reg).token;
  const addr = ip();
  const tabs = Math.random() < 0.2 ? 2 : 1;
  const orders = [];
  for (let i = 0; i < tabs; i++) {
    const c = call('POST', '/vendor/billing/checkout', 'POST /vendor/billing/checkout', tok, { interval: 'monthly' }, addr);
    if (!check(c, { 'checkout started': (r) => r.status === 200 })) return;
    orders.push(json(c).fields);
  }
  // Both tabs are paid at the same moment.
  const reqs = [];
  for (const f of orders) {
    const r = notifyReq('/billing/payhere/notify', 'POST /billing/payhere/notify', f.order_id, f.amount, `ph_${f.order_id}`, `sub_${f.order_id}`);
    reqs.push(r, r, r);
  }
  const out = http.batch(reqs).map(seen);
  check(out, { 'plan notify 200': (a) => a.every((x) => x.status === 200) });
  plansPaid.add(1);
  if (tabs === 2) plansPaidTwice.add(1);
  const b = json(call('GET', '/vendor/billing', 'GET /vendor/billing', tok, undefined, addr));
  if (!b || !b.subscription || b.subscription.status !== 'active') notActive.add(1);
}

// An approved vendor buys two boosts and both payments land together.
export function boost() {
  const v = pick(T.vendors);
  const addr = ip();
  const reqs = [];
  for (let i = 0; i < 2; i++) {
    const r = call('POST', '/vendor/promotions/boost', 'POST /vendor/promotions/boost', v.token, { useIncluded: false }, addr);
    const b = json(r);
    if (!check(r, { 'boost checkout': (x) => x.status === 200 && b && b.checkout })) return;
    const co = b.checkout;
    const n = notifyReq('/purchases/payhere/notify', 'POST /purchases/payhere/notify', co.purchaseId, amount(co.amountMinor), `ph_${co.purchaseId}`);
    reqs.push(n, n);
  }
  const out = http.batch(reqs).map(seen);
  check(out, { 'boost notify ok': (a) => a.every((x) => x.status < 400) });
  boostsPaid.add(2);
}

// A traveller books a slot and pays. Slots hold 3, so most of a busy slot's
// travellers are turned away; one in ten pays two checkouts at once.
export function booking(data) {
  const t = pick(T.travellers);
  const s = pick(data.services);
  const addr = ip();
  const r = call('POST', '/bookings', 'POST /bookings', t.token,
    { placeId: s.placeId, serviceId: s.id, startAt: pick(data.slots), partySize: 1 }, addr);
  if (r.status === 409) { bookingsFull.add(1); return; }
  const bk = json(r);
  if (!check(r, { 'booked': (x) => x.status === 201 && bk && bk.id })) return;
  const tabs = Math.random() < 0.1 ? 2 : 1;
  const reqs = [];
  for (let i = 0; i < tabs; i++) {
    const c = call('POST', `/bookings/${bk.id}/checkout`, 'POST /bookings/{id}/checkout', t.token, { gateway: 'payhere' }, addr);
    const co = json(c);
    if (!check(c, { 'booking checkout': (x) => x.status === 200 && co && co.checkout })) return;
    const n = notifyReq('/payments/payhere/notify', 'POST /payments/payhere/notify', co.checkout.paymentId,
      amount(co.checkout.chargeAmountMinor), `ph_${co.checkout.paymentId}`);
    reqs.push(n, n);
  }
  const out = http.batch(reqs).map(seen);
  check(out, { 'booking notify ok': (a) => a.every((x) => x.status < 400) });
  const st = json(call('GET', `/bookings/${bk.id}/status`, 'GET /bookings/{id}/status', t.token, undefined, addr));
  if (check(st, { 'booking confirmed': (x) => x && (x.status === 'confirmed' || (x.booking && x.booking.status === 'confirmed')) })) bookingsPaid.add(1);
}

// A traveller claims a deal and two staff phones scan the code at the same
// moment: it must count once.
export function dealQR() {
  const t = pick(T.travellers);
  const v = pick(T.vendors);
  const n = Number(v.vendorId.replace('lt_v_', ''));
  const offer = `lt_o_${n - 1 + (Math.random() < 0.5 ? 0 : 2000)}`;
  const addr = ip();
  const c = call('POST', '/claims', 'POST /claims', t.token, { placeId: v.vendorId, offerId: offer, offerLabel: 'Deal', offerValue: 'Free item' }, addr);
  const cl = json(c);
  if (c.status !== 200 && c.status !== 201) return; // used already, or the deal's limit is reached
  call('GET', `/claims/${cl.code}/status`, 'GET /claims/{code}/status', t.token, undefined, addr);
  const scan = ['POST', `${BASE}/vendor/validate`, JSON.stringify({ code: cl.code }), p('POST /vendor/validate (deal)', v.token, ip())];
  const res = http.batch([scan, scan]).map(seen);
  const valid = res.filter((x) => (json(x) || {}).result === 'valid').length;
  if (valid > 1) doubleRedeem.add(1);
  if (valid === 1) couponsRedeemed.add(1);
  check(res, { 'deal scanned once': () => valid === 1 });
}

// A traveller shows their loyalty QR and two staff phones scan it together.
export function loyaltyQR() {
  const t = pick(T.travellers);
  const v = pick(T.vendors);
  const addr = ip();
  const q = call('POST', `/me/loyalty/${v.vendorId}/qr`, 'POST /me/loyalty/{placeId}/qr', t.token, {}, addr);
  const tok = (json(q) || {}).token;
  if (!check(q, { 'loyalty qr': (x) => x.status === 200 && tok })) return;
  const scan = ['POST', `${BASE}/vendor/validate`, JSON.stringify({ code: tok }), p('POST /vendor/validate (loyalty)', v.token, ip())];
  const res = http.batch([scan, scan]).map(seen);
  const used = res.map((x) => ((json(x) || {}).loyalty || {}).step).filter((s) => s && s !== 'qr_used' && s !== 'qr_expired').length;
  if (used > 1) doubleStamp.add(1);
  if (used === 1) stamps.add(1);
  check(res, { 'loyalty qr used once': () => used === 1 });
}

export function handleSummary(data) {
  const m = data.metrics;
  const secs = (data.state.testRunDurationMs || 1) / 1000;
  const ms = (v) => (v === undefined ? '-' : v >= 1000 ? `${(v / 1000).toFixed(2)} s` : `${Math.round(v)} ms`);
  const c = (k) => (m[k] ? m[k].values.count : 0);
  const rows = [];
  for (const n of ENDPOINTS) {
    const d = m[`http_req_duration{name:${n}}`];
    if (!d || !d.values.count) continue;
    rows.push(`| ${n} | ${(d.values.count / secs).toFixed(1)} | ${ms(d.values['p(50)'])} | ${ms(d.values['p(95)'])} | ${ms(d.values['p(99)'])} |`);
  }
  const md = [
    `Payments and QR, ${secs.toFixed(0)} s. All requests p95 ${ms(m.http_req_duration.values['p(95)'])}, server errors ${c('server_errors_5xx')}.`,
    `Plans paid ${c('plans_paid')} (${c('plans_paid_twice')} paid twice at once), boosts paid ${c('boosts_paid')}, bookings paid ${c('bookings_paid')}, bookings refused as full ${c('bookings_refused_full')}, coupons redeemed ${c('coupons_redeemed')}, loyalty scans counted ${c('loyalty_scans_counted')}.`,
    `Must be 0: coupon redeemed twice ${c('bug_coupon_redeemed_twice')}, loyalty QR used twice ${c('bug_loyalty_qr_used_twice')}, same email registered twice ${c('bug_same_email_registered_twice')}, paid plan not active ${c('bug_paid_plan_not_active')}.`,
    '',
    '| Endpoint | req/s | p50 | p95 | p99 |',
    '|---|---|---|---|---|',
    ...rows,
  ].join('\n') + '\n';
  return { stdout: md, [__ENV.SUMMARY_FILE || 'payments-qr-summary.md']: md };
}
