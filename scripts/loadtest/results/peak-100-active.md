Profile peak, 100 active users, 15 s
All requests: 12.6/s, p50 7 ms, p95 826 ms, p99 3.69 s, failed 0.00%
Dropped screens (k6 had no free VU, i.e. the API was too slow): 0

| Endpoint | req/s | p50 | p95 | p99 | failed |
|---|---|---|---|---|---|
| GET /admin/analytics | 0.1 | 150 ms | 150 ms | 150 ms | 0.0% |
| GET /admin/finance/summary | 0.1 | 9 ms | 9 ms | 9 ms | 0.0% |
| GET /admin/growth | 0.2 | 3.99 s | 4.15 s | 4.16 s | 0.0% |
| GET /admin/metrics/overview | 0.1 | 10 ms | 16 ms | 17 ms | 0.0% |
| GET /admin/places | 0.1 | 20 ms | 20 ms | 20 ms | 0.0% |
| GET /admin/users?q= | 0.1 | 7 ms | 7 ms | 7 ms | 0.0% |
| GET /admin/vendors | 0.1 | 57 ms | 62 ms | 63 ms | 0.0% |
| GET /ads | 0.7 | 3 ms | 5 ms | 6 ms | 0.0% |
| GET /api/v1/discovery | 0.7 | 1 ms | 2 ms | 2 ms | 0.0% |
| GET /config | 0.7 | 1 ms | 4 ms | 5 ms | 0.0% |
| GET /me | 0.7 | 2 ms | 3 ms | 3 ms | 0.0% |
| GET /me/quest | 0.3 | 15 ms | 39 ms | 42 ms | 0.0% |
| GET /me/saved-places | 0.2 | 3 ms | 6 ms | 6 ms | 0.0% |
| GET /me/trip | 0.4 | 9 ms | 27 ms | 29 ms | 0.0% |
| GET /me/trips | 0.3 | 3 ms | 85 ms | 100 ms | 0.0% |
| GET /places (first load) | 0.7 | 925 ms | 1.03 s | 1.04 s | 0.0% |
| GET /places (scroll) | 1.4 | 83 ms | 236 ms | 248 ms | 0.0% |
| GET /places/{id} | 1.4 | 5 ms | 12 ms | 21 ms | 0.0% |
| GET /places/{id}/reviews | 1.4 | 2 ms | 7 ms | 10 ms | 0.0% |
| GET /search | 0.8 | 131 ms | 153 ms | 157 ms | 0.0% |
| GET /vendor/business | 0.1 | 3 ms | 4 ms | 4 ms | 0.0% |
| GET /vendor/dashboard | 0.3 | 14 ms | 20 ms | 21 ms | 0.0% |
| GET /vendor/offers | 0.1 | 58 ms | 104 ms | 108 ms | 0.0% |
| GET /vendor/redemptions | 0.1 | 7 ms | 7 ms | 7 ms | 0.0% |
| POST /analytics/events | 0.1 | 12 ms | 15 ms | 15 ms | 0.0% |
| POST /api/v1/match | 1.3 | 341 ms | 384 ms | 444 ms | 0.0% |
