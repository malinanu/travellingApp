// k6 load test for Spotto: the API calls the mobile app makes, plus the
// vendor and admin panels. See scripts/loadtest/README.md.
//
//   TOKENS_FILE=/tmp/spotto-tokens.json BASE_URL=http://localhost:8881 \
//   PROFILE=peak k6 run scripts/loadtest/spotto.js
//
// PROFILE picks the load shape:
//   smoke  - 20 users for 1 minute, to check the script and the data.
//   peak   - ACTIVE concurrent users (default 5000 = 5% of 100,000 registered)
//            for DURATION (default 10m). Each user opens one screen every
//            THINK_MIN-THINK_MAX seconds (default 5-15, so ~500 screens/s).
//   ramp   - raises traveller screens per second in 10 steps of RAMP_STEP
//            (default 2m) up to RAMP_TO (default 2000), to find the ceiling.
// TRAVELLER_PCT / VENDOR_PCT / ADMIN_PCT split the users (default 97/2.5/0.5).
import http from 'k6/http';
import { check, group, sleep } from 'k6';
import { SharedArray } from 'k6/data';
import { Rate } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://localhost:8881';
const PROFILE = __ENV.PROFILE || 'smoke';
const ACTIVE = Number(__ENV.ACTIVE || 5000);
// PAGED=1 (default) plays the app after the paging fix: one page on open,
// map tiles on the map. PAGED=0 plays the app before it.
const PAGED = (__ENV.PAGED || '1') !== '0';
const DURATION = __ENV.DURATION || '10m';
const THINK_MIN = Number(__ENV.THINK_MIN || 5);
const THINK_MAX = Number(__ENV.THINK_MAX || 15);
const RAMP_TO = Number(__ENV.RAMP_TO || 2000);
const RAMP_STEP = __ENV.RAMP_STEP || '2m';
const pct = (name, d) => Number(__ENV[name] || d) / 100;
const TRAVELLER = pct('TRAVELLER_PCT', 97);
const VENDOR = pct('VENDOR_PCT', 2.5);

const tokens = new SharedArray('tokens', () => {
  const t = JSON.parse(open(__ENV.TOKENS_FILE || '/tmp/spotto-tokens.json'));
  return [t];
});
const T = tokens[0];

const errors = new Rate('spotto_errors');

// Users are modelled as arrivals: ACTIVE users who each open a screen every
// THINK seconds make ACTIVE / THINK screens per second. That needs far fewer
// k6 VUs than one VU per user (5,000 VUs alone would need ~15 GB), and new
// screens keep arriving when the API slows down, as real phones do.
const avgThink = (THINK_MIN + THINK_MAX) / 2;
const MAX_VUS = Number(__ENV.MAX_VUS || 3000);
function rateScenario(execName, perSecond, stages) {
  const base = { timeUnit: '1s', preAllocatedVUs: Math.min(MAX_VUS, Math.max(20, Math.ceil(perSecond * 0.5))), maxVUs: MAX_VUS, exec: execName };
  if (stages) return { executor: 'ramping-arrival-rate', startRate: 10, stages, ...base };
  return { executor: 'constant-arrival-rate', rate: Math.max(1, Math.round(perSecond)), duration: DURATION, ...base };
}
function shape() {
  if (PROFILE === 'smoke') {
    return { traveller: { executor: 'constant-vus', vus: 20, duration: '1m', exec: 'travellerLoop' } };
  }
  if (PROFILE === 'peak') {
    const rps = (share) => (ACTIVE * share) / avgThink;
    return {
      traveller: rateScenario('travellerScreen', rps(TRAVELLER)),
      vendor: rateScenario('vendorScreen', Math.max(1, rps(VENDOR))),
      admin: rateScenario('adminScreen', Math.max(1, rps(1 - TRAVELLER - VENDOR))),
    };
  }
  // ramp: screens per second climb in 10 steps up to RAMP_TO.
  const steps = [];
  const step = Math.max(10, Math.round(RAMP_TO / 10));
  for (let r = step; r <= RAMP_TO; r += step) {
    steps.push({ duration: '15s', target: r }, { duration: RAMP_STEP, target: r });
  }
  return { traveller: rateScenario('travellerScreen', RAMP_TO, steps) };
}

const ENDPOINTS = [
  'GET /admin/analytics',
  'GET /admin/finance/summary',
  'GET /admin/growth',
  'GET /admin/metrics/overview',
  'GET /admin/places',
  'GET /admin/users?q=',
  'GET /admin/vendors',
  'GET /ads',
  'GET /api/v1/discovery',
  'GET /config',
  'GET /me',
  'GET /me/quest',
  'GET /me/saved-places',
  'GET /me/trip',
  'GET /me/trips',
  'GET /places (first load)',
  'GET /places (scroll)',
  'GET /places/tile',
  'GET /places/{id}',
  'GET /places/{id}/reviews',
  'GET /search',
  'GET /vendor/business',
  'GET /vendor/dashboard',
  'GET /vendor/offers',
  'GET /vendor/redemptions',
  'POST /analytics/events',
  'POST /api/v1/match',
];

// One no-op threshold per endpoint makes k6 report each one's latency.
const perEndpoint = {};
for (const n of ENDPOINTS) {
  perEndpoint[`http_req_duration{name:${n}}`] = ['max>=0'];
  perEndpoint[`http_req_failed{name:${n}}`] = ['rate>=0'];
}

export const options = {
  scenarios: shape(),
  // Bodies are dropped (the spots list can be tens of MB); setup() reads
  // the few it needs.
  discardResponseBodies: true,
  summaryTrendStats: ['avg', 'p(50)', 'p(95)', 'p(99)', 'max', 'count'],
  thresholds: {
    'http_req_failed': ['rate<0.01'],
    'http_req_duration{kind:app}': ['p(95)<500'],
    'http_req_duration{kind:panel}': ['p(95)<1500'],
    ...perEndpoint,
  },
};

const pick = (a) => a[Math.floor(Math.random() * a.length)];
const regions = [[6.9271, 79.8612], [7.2906, 80.6337], [6.0535, 80.221], [5.9483, 80.4589], [6.8667, 81.0466], [7.957, 80.7603], [6.8404, 81.836]];
const words = ['coffee', 'beach', 'surf', 'kottu', 'yoga', 'hotel', 'bar', 'temple', 'hike', 'curry'];
const occasions = ['occ_drinks', 'occ_date_night', 'occ_family_meal', 'occ_work_cafe', 'occ_live_music'];

// Each user comes from its own address, as real phones do, so the per-IP
// limiter treats them separately (the API trusts X-Forwarded-For from
// loopback and private peers only).
function ipFor(n) {
  return `10.${(n >> 16) & 255}.${(n >> 8) & 255}.${n & 255}`;
}

function user(list) {
  const n = Math.floor(Math.random() * list.length);
  return { acct: list[n], ip: ipFor(n) };
}

function params(u, name, body, kind = 'app') {
  return {
    headers: {
      Authorization: `Bearer ${u.acct.token}`,
      'X-Forwarded-For': u.ip,
      'X-Spotto-Client': 'loadtest',
      'Accept-Encoding': 'gzip',
      ...(body ? { 'Content-Type': 'application/json' } : {}),
    },
    tags: { name, kind },
    timeout: '30s',
  };
}

function req(method, path, u, name, body, kind = 'app') {
  const p = params(u, name, body, kind);
  const res = body ? http.request(method, BASE + path, JSON.stringify(body), p) : http.request(method, BASE + path, null, p);
  const ok = check(res, { [`${name} ok`]: (r) => r.status >= 200 && r.status < 400 });
  errors.add(!ok, { name });
  return res;
}

// Several calls at once, as the app makes them (the map's tiles).
function batchReq(reqs, name) {
  for (const res of http.batch(reqs)) {
    const ok = check(res, { [`${name} ok`]: (r) => r.status >= 200 && r.status < 400 });
    errors.add(!ok, { name });
  }
}

function where(u) {
  if (u.acct.lat && u.acct.lng) return [u.acct.lat, u.acct.lng];
  const r = pick(regions);
  return [r[0] + (Math.random() - 0.5) * 0.2, r[1] + (Math.random() - 0.5) * 0.2];
}

const think = () => sleep(THINK_MIN + Math.random() * (THINK_MAX - THINK_MIN));

// A few hundred spot ids for detail screens, read once.
export function setup() {
  const u = { acct: T.travellers[0], ip: '10.255.255.1' };
  const r = http.get(`${BASE}/places?lat=6.9271&lng=79.8612&limit=500`, {
    headers: { Authorization: `Bearer ${u.acct.token}`, 'X-Forwarded-For': u.ip }, responseType: 'text', timeout: '60s',
  });
  let ids = [];
  try { ids = r.json().map((p) => p.id); } catch (e) { /* fall back below */ }
  if (!ids.length) ids = Array.from({ length: 500 }, (_, i) => 'lt_v_' + (i + 1));
  return { placeIDs: ids };
}

// One app screen, weighted by how often the app makes each call.
export function travellerScreen(data) {
  const placeIDs = data.placeIDs;
  const u = user(T.travellers);
  const [lat, lng] = where(u);
  const roll = Math.random() * 100;
  if (roll < 10) {
    // App launch: config, profile, the spots list, discovery, ads.
    group('app open', () => {
      req('GET', '/config', u, 'GET /config');
      req('GET', '/me', u, 'GET /me');
      // The paged app (PAGED=1, the default) asks for one page; the app
      // before the fix asked for every spot.
      req('GET', `/places?lat=${lat}&lng=${lng}${PAGED ? '&limit=30' : ''}`, u, 'GET /places (first load)');
      req('GET', '/api/v1/discovery', u, 'GET /api/v1/discovery');
      req('GET', `/ads?placement=spots_feed&limit=3&lat=${lat}&lng=${lng}`, u, 'GET /ads');
    });
  } else if (PAGED && roll < 20) {
    // Map settles: the paged app asks for the 3x3 tiles around where it
    // looks, at a random zoom between a city (12) and a street (16).
    const z = 12 + Math.floor(Math.random() * 5);
    const n = 2 ** z;
    const x = Math.floor(((lng + 180) / 360) * n);
    const r = (lat * Math.PI) / 180;
    const y = Math.floor(((1 - Math.log(Math.tan(r) + 1 / Math.cos(r)) / Math.PI) / 2) * n);
    group('map view', () => {
      const reqs = [];
      for (let dx = -1; dx <= 1; dx++) {
        for (let dy = -1; dy <= 1; dy++) {
          reqs.push(['GET', `${BASE}/places/tile?z=${z}&x=${x + dx}&y=${y + dy}`, null, params(u, 'GET /places/tile')]);
        }
      }
      batchReq(reqs, 'GET /places/tile');
    });
  } else if (roll < 30) {
    req('GET', `/places?lat=${lat}&lng=${lng}&offset=${30 * (1 + Math.floor(Math.random() * 5))}&limit=30`, u, 'GET /places (scroll)');
  } else if (roll < 55) {
    const id = pick(placeIDs);
    group('spot detail', () => {
      req('GET', `/places/${id}`, u, 'GET /places/{id}');
      req('GET', `/places/${id}/reviews`, u, 'GET /places/{id}/reviews');
    });
  } else if (roll < 67) {
    req('POST', '/api/v1/match', u, 'POST /api/v1/match', { lat: +lat.toFixed(3), lng: +lng.toFixed(3), occasion: pick(occasions) });
  } else if (roll < 77) {
    req('GET', `/search?q=${pick(words)}&lat=${lat}&lng=${lng}`, u, 'GET /search');
  } else if (roll < 83) {
    req('GET', '/me/quest', u, 'GET /me/quest');
  } else if (roll < 88) {
    req('GET', '/me/trip', u, 'GET /me/trip');
  } else if (roll < 93) {
    req('GET', '/me/trips', u, 'GET /me/trips');
  } else if (roll < 97) {
    req('GET', '/me/saved-places', u, 'GET /me/saved-places');
  } else {
    req('POST', '/analytics/events', u, 'POST /analytics/events', {
      events: placeIDs.slice(0, 10).map((id) => ({ placeId: id, kind: 'impression', source: 'list', at: new Date().toISOString() })),
    });
  }
}

export function travellerLoop(data) {
  travellerScreen(data);
  think();
}

export function vendorScreen() {
  const u = user(T.vendors);
  const roll = Math.random() * 100;
  if (roll < 40) req('GET', '/vendor/dashboard', u, 'GET /vendor/dashboard', null, 'panel');
  else if (roll < 60) req('GET', '/vendor/business', u, 'GET /vendor/business', null, 'panel');
  else if (roll < 80) req('GET', '/vendor/offers', u, 'GET /vendor/offers', null, 'panel');
  else req('GET', '/vendor/redemptions', u, 'GET /vendor/redemptions', null, 'panel');
}

export function adminScreen() {
  const u = user(T.admins);
  const roll = Math.random() * 100;
  if (roll < 20) req('GET', '/admin/analytics', u, 'GET /admin/analytics', null, 'panel');
  else if (roll < 35) req('GET', '/admin/metrics/overview', u, 'GET /admin/metrics/overview', null, 'panel');
  else if (roll < 50) req('GET', '/admin/vendors', u, 'GET /admin/vendors', null, 'panel');
  else if (roll < 65) req('GET', `/admin/users?q=lt${Math.floor(Math.random() * 999)}`, u, 'GET /admin/users?q=', null, 'panel');
  else if (roll < 80) req('GET', '/admin/places', u, 'GET /admin/places', null, 'panel');
  else if (roll < 90) req('GET', '/admin/finance/summary', u, 'GET /admin/finance/summary', null, 'panel');
  else req('GET', '/admin/growth?granularity=day', u, 'GET /admin/growth', null, 'panel');
}

// Prints one line per endpoint (requests/s, p50, p95, p99, errors) and
// writes the same table to SUMMARY_FILE (default loadtest-summary.md).
export function handleSummary(data) {
  const m = data.metrics;
  const secs = (data.state.testRunDurationMs || 1) / 1000;
  const ms = (v) => (v === undefined ? '-' : v >= 1000 ? `${(v / 1000).toFixed(2)} s` : `${Math.round(v)} ms`);
  const rows = [];
  for (const n of ENDPOINTS) {
    const d = m[`http_req_duration{name:${n}}`];
    if (!d || !d.values.count) continue;
    const f = m[`http_req_failed{name:${n}}`];
    rows.push(`| ${n} | ${(d.values.count / secs).toFixed(1)} | ${ms(d.values['p(50)'])} | ${ms(d.values['p(95)'])} | ${ms(d.values['p(99)'])} | ${f ? (100 * f.values.rate).toFixed(1) : '0.0'}% |`);
  }
  const all = m.http_req_duration.values;
  const failed = m.http_req_failed ? (100 * m.http_req_failed.values.rate).toFixed(2) : '0';
  const head = [
    `Profile ${PROFILE}${PROFILE === 'peak' ? `, ${ACTIVE} active users` : PROFILE === 'ramp' ? `, up to ${RAMP_TO} screens/s` : ''}, ${secs.toFixed(0)} s`,
    `All requests: ${(all.count / secs).toFixed(1)}/s, p50 ${ms(all['p(50)'])}, p95 ${ms(all['p(95)'])}, p99 ${ms(all['p(99)'])}, failed ${failed}%`,
    `Dropped screens (k6 had no free VU, i.e. the API was too slow): ${m.dropped_iterations ? m.dropped_iterations.values.count : 0}`,
    '',
    '| Endpoint | req/s | p50 | p95 | p99 | failed |',
    '|---|---|---|---|---|---|',
  ];
  const md = head.concat(rows).join('\n') + '\n';
  return { stdout: md, [__ENV.SUMMARY_FILE || 'loadtest-summary.md']: md };
}
