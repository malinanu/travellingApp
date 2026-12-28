Profile peak, 100 active users, 62 s
All requests: 25.4/s, p50 5 ms, p95 37 ms, p99 212 ms, failed 2.73%
Dropped screens (k6 had no free VU, i.e. the API was too slow): 0

| Endpoint | req/s | p50 | p95 | p99 | failed |
|---|---|---|---|---|---|
| GET /admin/analytics | 0.1 | 68 ms | 87 ms | 88 ms | 0.0% |
| GET /admin/finance/summary | 0.1 | 3 ms | 4 ms | 4 ms | 100.0% |
| GET /admin/growth | 0.1 | 1.61 s | 1.89 s | 1.91 s | 0.0% |
| GET /admin/metrics/overview | 0.1 | 2 ms | 3 ms | 3 ms | 100.0% |
| GET /admin/places | 0.2 | 2 ms | 9 ms | 12 ms | 100.0% |
| GET /admin/users?q= | 0.1 | 2 ms | 9 ms | 12 ms | 100.0% |
| GET /admin/vendors | 0.1 | 2 ms | 4 ms | 5 ms | 100.0% |
| GET /ads | 1.0 | 3 ms | 5 ms | 10 ms | 0.0% |
| GET /api/v1/discovery | 1.0 | 1 ms | 1 ms | 1 ms | 0.0% |
| GET /config | 1.0 | 1 ms | 2 ms | 6 ms | 0.0% |
| GET /me | 1.0 | 3 ms | 4 ms | 4 ms | 0.0% |
| GET /me/quest | 0.7 | 3 ms | 6 ms | 10 ms | 0.0% |
| GET /me/saved-places | 0.4 | 3 ms | 4 ms | 9 ms | 0.0% |
| GET /me/trip | 0.4 | 3 ms | 4 ms | 4 ms | 0.0% |
| GET /me/trips | 0.5 | 3 ms | 5 ms | 8 ms | 0.0% |
| GET /places (first load) | 1.0 | 20 ms | 25 ms | 27 ms | 0.0% |
| GET /places (scroll) | 1.1 | 23 ms | 29 ms | 35 ms | 0.0% |
| GET /places/tile | 8.3 | 10 ms | 26 ms | 37 ms | 0.0% |
| GET /places/{id} | 2.4 | 4 ms | 6 ms | 12 ms | 0.0% |
| GET /places/{id}/reviews | 2.4 | 1 ms | 3 ms | 3 ms | 0.0% |
| GET /search | 1.1 | 6 ms | 37 ms | 51 ms | 0.0% |
| GET /vendor/business | 0.2 | 3 ms | 5 ms | 5 ms | 0.0% |
| GET /vendor/dashboard | 0.4 | 8 ms | 16 ms | 20 ms | 0.0% |
| GET /vendor/offers | 0.2 | 5 ms | 10 ms | 11 ms | 0.0% |
| GET /vendor/redemptions | 0.1 | 5 ms | 8 ms | 8 ms | 0.0% |
| POST /analytics/events | 0.3 | 7 ms | 10 ms | 10 ms | 0.0% |
| POST /api/v1/match | 1.0 | 124 ms | 262 ms | 304 ms | 0.0% |
