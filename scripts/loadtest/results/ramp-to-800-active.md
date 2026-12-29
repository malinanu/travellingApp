Profile ramp, up to 80 screens/s, 472 s
All requests: 58.7/s, p50 268 ms, p95 30.00 s, p99 30.01 s, failed 18.26%
Dropped screens (k6 had no free VU, i.e. the API was too slow): 2531

| Endpoint | req/s | p50 | p95 | p99 | failed |
|---|---|---|---|---|---|
| GET /ads | 3.6 | 144 ms | 548 ms | 749 ms | 0.0% |
| GET /api/v1/discovery | 3.6 | 90 ms | 282 ms | 430 ms | 0.0% |
| GET /config | 3.6 | 103 ms | 318 ms | 484 ms | 0.0% |
| GET /me | 3.6 | 182 ms | 535 ms | 683 ms | 0.0% |
| GET /me/quest | 2.1 | 195 ms | 600 ms | 829 ms | 0.0% |
| GET /me/saved-places | 1.4 | 197 ms | 555 ms | 713 ms | 0.0% |
| GET /me/trip | 1.9 | 193 ms | 562 ms | 688 ms | 0.0% |
| GET /me/trips | 1.8 | 187 ms | 504 ms | 666 ms | 0.0% |
| GET /places (first load) | 3.6 | 30.00 s | 30.01 s | 30.02 s | 73.5% |
| GET /places (scroll) | 7.0 | 30.00 s | 30.00 s | 30.02 s | 73.4% |
| GET /places/{id} | 8.9 | 217 ms | 792 ms | 1.07 s | 0.0% |
| GET /places/{id}/reviews | 8.9 | 153 ms | 501 ms | 686 ms | 0.0% |
| GET /search | 3.6 | 514 ms | 973 ms | 1.17 s | 0.0% |
| POST /analytics/events | 1.1 | 427 ms | 1.10 s | 1.39 s | 0.0% |
| POST /api/v1/match | 4.1 | 30.00 s | 30.00 s | 30.02 s | 72.6% |
