Profile ramp, up to 250 screens/s, 451 s
All requests: 328.8/s, p50 14 ms, p95 192 ms, p99 375 ms, failed 0.00%
Dropped screens (k6 had no free VU, i.e. the API was too slow): 65

| Endpoint | req/s | p50 | p95 | p99 | failed |
|---|---|---|---|---|---|
| GET /ads | 13.6 | 4 ms | 147 ms | 222 ms | 0.0% |
| GET /api/v1/discovery | 13.6 | 1 ms | 25 ms | 46 ms | 0.0% |
| GET /config | 13.6 | 3 ms | 37 ms | 58 ms | 0.0% |
| GET /me | 13.6 | 4 ms | 138 ms | 216 ms | 0.0% |
| GET /me/quest | 8.1 | 6 ms | 141 ms | 214 ms | 0.0% |
| GET /me/saved-places | 5.4 | 6 ms | 102 ms | 155 ms | 0.0% |
| GET /me/trip | 6.6 | 5 ms | 106 ms | 163 ms | 0.0% |
| GET /me/trips | 6.6 | 6 ms | 106 ms | 169 ms | 0.0% |
| GET /places (first load) | 13.6 | 32 ms | 369 ms | 548 ms | 0.0% |
| GET /places (scroll) | 13.3 | 37 ms | 374 ms | 552 ms | 0.0% |
| GET /places/tile | 121.5 | 18 ms | 193 ms | 289 ms | 0.0% |
| GET /places/{id} | 33.2 | 8 ms | 263 ms | 404 ms | 0.0% |
| GET /places/{id}/reviews | 33.2 | 2 ms | 100 ms | 165 ms | 0.0% |
| GET /search | 13.3 | 19 ms | 206 ms | 306 ms | 0.0% |
| POST /analytics/events | 4.1 | 14 ms | 178 ms | 246 ms | 0.0% |
| POST /api/v1/match | 15.5 | 69 ms | 611 ms | 874 ms | 0.0% |
