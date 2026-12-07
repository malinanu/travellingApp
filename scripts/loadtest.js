// k6 load test for Spotto's five busiest endpoints.
// Target: 200 requests per second with p95 latency under 300ms.
// Usage:
//   BASE_URL=https://api.spotto.dev BEARER_TOKEN=... PLACE_ID=... SERVICE_ID=... k6 run scripts/loadtest.js

import http from 'k6/http';
import { check } from 'k6';

export const options = {
  scenarios: {
    steady_200_rps: {
      executor: 'constant-arrival-rate',
      rate: 200,
      timeUnit: '1s',
      duration: '2m',
      preAllocatedVUs: 50,
      maxVUs: 250,
    },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    http_req_duration: ['p(95)<300'],
  },
};

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8881';
const TOKEN = __ENV.BEARER_TOKEN || '';
const PLACE_ID = __ENV.PLACE_ID || 'plc_1';
const SERVICE_ID = __ENV.SERVICE_ID || 'svc_1';
const DATE = __ENV.DATE || new Date().toISOString().slice(0, 10);

export default function () {
  const headers = TOKEN ? { Authorization: `Bearer ${TOKEN}` } : {};
  const params = { headers };

  const r1 = http.get(`${BASE_URL}/places?lat=5.9483&lng=80.4552&limit=30`, params);
  check(r1, { 'places 200': (r) => r.status === 200 });

  const r2 = http.get(`${BASE_URL}/places/${PLACE_ID}`, params);
  check(r2, { 'place detail 200/404': (r) => r.status === 200 || r.status === 404 });

  const r3 = http.get(`${BASE_URL}/places/${PLACE_ID}/services/${SERVICE_ID}/availability?date=${DATE}`, params);
  check(r3, { 'availability 200/404': (r) => r.status === 200 || r.status === 404 });

  const r4 = http.get(`${BASE_URL}/ads?placement=spots_feed`, params);
  check(r4, { 'ads 200': (r) => r.status === 200 });

  const r5 = http.get(`${BASE_URL}/places/search?q=coffee`, params);
  check(r5, { 'search 200': (r) => r.status === 200 });
}
