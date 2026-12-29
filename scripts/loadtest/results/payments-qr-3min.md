Payments and QR, 180 s. All requests p95 14 ms, server errors 0.
Plans paid 360 (71 paid twice at once), boosts paid 668, bookings paid 126, bookings refused as full 1674, coupons redeemed 1397, loyalty scans counted 1638.
Must be 0: coupon redeemed twice 0, loyalty QR used twice 0, same email registered twice 0, paid plan not active 0.

| Endpoint | req/s | p50 | p95 | p99 |
|---|---|---|---|---|
| POST /auth/register | 2.2 | 85 ms | 102 ms | 108 ms |
| POST /vendor/billing/checkout | 2.4 | 2 ms | 3 ms | 4 ms |
| POST /billing/payhere/notify | 7.2 | 6 ms | 12 ms | 16 ms |
| GET /vendor/billing | 2.0 | 1 ms | 2 ms | 3 ms |
| POST /vendor/promotions/boost | 3.9 | 4 ms | 19 ms | 21 ms |
| POST /purchases/payhere/notify | 7.4 | 6 ms | 14 ms | 19 ms |
| POST /bookings | 10.0 | 4 ms | 18 ms | 20 ms |
| POST /bookings/{id}/checkout | 0.8 | 2 ms | 3 ms | 8 ms |
| POST /payments/payhere/notify | 1.6 | 7 ms | 14 ms | 26 ms |
| GET /bookings/{id}/status | 0.7 | 1 ms | 2 ms | 5 ms |
| POST /claims | 20.0 | 4 ms | 10 ms | 16 ms |
| GET /claims/{code}/status | 7.8 | 1 ms | 1 ms | 3 ms |
| POST /vendor/validate (deal) | 15.5 | 5 ms | 9 ms | 12 ms |
| POST /me/loyalty/{placeId}/qr | 10.0 | 4 ms | 16 ms | 19 ms |
| POST /vendor/validate (loyalty) | 18.2 | 4 ms | 9 ms | 12 ms |

Database checks after the run (payments-verify.sql):

- Vendor plans paid: 360 vendors, 431 orders
- Must be 0, a paid vendor whose plan is not active: 0
- Must be 0, a payment written to the ledger twice: 0
- Must be 0, an order activated more than once: 0
- Must be 0, a booking confirmed more than once: 0
- Must be 0, a vendor who paid two months at once but got fewer than 2 months: 0
- Boosts paid: 668
- Must be 0, paid boosts of one vendor running at the same time: 0
- Bookings: 126 confirmed, 0 awaiting payment
- Must be 0, a slot booked past its capacity: 0
- Bookings paid twice at once: 17, each refunded once: 17
- Must be 0, a booking charged twice and not refunded: 0
- Coupons: 1397 claimed, 1397 redeemed
- Must be 0, a deal with more coupons than its limit: 0
- Loyalty QR codes issued: 1638, used: 1638
