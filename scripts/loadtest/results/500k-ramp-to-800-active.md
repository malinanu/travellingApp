Profile ramp, up to 80 screens/s, 440 s
All requests: 108.4/s, p50 6 ms, p95 34 ms, p99 52 ms, failed 0.00%
Dropped screens (k6 had no free VU, i.e. the API was too slow): 0

| Endpoint | req/s | p50 | p95 | p99 | failed |
|---|---|---|---|---|---|
| GET /ads | 4.5 | 1 ms | 5 ms | 12 ms | 0.0% |
| GET /api/v1/discovery | 4.5 | 1 ms | 2 ms | 5 ms | 0.0% |
| GET /config | 4.5 | 1 ms | 9 ms | 12 ms | 0.0% |
| GET /me | 4.5 | 2 ms | 4 ms | 8 ms | 0.0% |
| GET /me/quest | 2.5 | 2 ms | 11 ms | 17 ms | 0.0% |
| GET /me/saved-places | 1.7 | 2 ms | 9 ms | 13 ms | 0.0% |
| GET /me/trip | 2.4 | 2 ms | 9 ms | 14 ms | 0.0% |
| GET /me/trips | 2.2 | 2 ms | 10 ms | 14 ms | 0.0% |
| GET /places (first load) | 4.5 | 20 ms | 28 ms | 43 ms | 0.0% |
| GET /places (scroll) | 4.4 | 22 ms | 34 ms | 46 ms | 0.0% |
| GET /places/tile | 40.2 | 10 ms | 21 ms | 31 ms | 0.0% |
| GET /places/{id} | 10.8 | 3 ms | 11 ms | 17 ms | 0.0% |
| GET /places/{id}/reviews | 10.8 | 1 ms | 2 ms | 5 ms | 0.0% |
| GET /search | 4.4 | 4 ms | 37 ms | 47 ms | 0.0% |
| POST /analytics/events | 1.3 | 5 ms | 15 ms | 20 ms | 0.0% |
| POST /api/v1/match | 5.2 | 42 ms | 68 ms | 239 ms | 0.0% |
