# Event streaming (Kafka / Redpanda)

Spotto records domain events (bookings, billing, analytics) in a transactional
outbox table in Postgres. A relay in the worker can publish them to a
Kafka-compatible broker, so separate services can react to them without
touching the API.

## Current state: off

No broker runs in `docker-compose.yml`. Redpanda was removed in December 2026
because nothing consumed its events and it held up to 768 MB of RAM.

All the code is still in place and switched off while `KAFKA_BROKERS` is empty:

| Piece | Where | With `KAFKA_BROKERS` empty |
|---|---|---|
| Outbox writes | `server/internal/store/postgres/outbox.go` | Still written in the same transaction as the change |
| Publisher | `server/internal/events/publisher.go` | `NoopPublisher`, never dials a broker |
| Relay | `server/cmd/worker/main.go`, `server/internal/events/relay.go` | Not started |
| Retention | `server/internal/http/outbox.go` (River job `outbox_retention`, hourly) | Pending events older than 7 days are deleted, so the table stays small |
| Admin view | `GET /admin/system/outbox` | Reports `relayEnabled: false` |
| Example consumer | `server/cmd/event-consumer` | Not built or deployed |

Topics: `spotto.bookings`, `spotto.billing`, `spotto.analytics`
(`server/internal/domain/outbox.go`).

Turning a broker on within 7 days of an event still publishes that event.
Anything older has already been pruned.

## Turning it back on

### 1. Add the broker to `docker-compose.yml`

Put this under `services:` (it is the service that was removed):

```yaml
  # Lightweight Kafka-compatible event broker for decoupled microservices.
  # Conservative memory limits suitable for arm64 hosts.
  redpanda:
    image: redpandadata/redpanda:v24.2.11
    restart: unless-stopped
    command:
      - redpanda
      - start
      - --kafka-addr internal://0.0.0.0:9092,external://0.0.0.0:19092
      - --advertise-kafka-addr internal://redpanda:9092,external://localhost:19092
      - --smp 1
      - --memory 512M
      - --reserve-memory 0M
      - --overprovisioned
      - --node-id 0
      - --check=false
    mem_limit: 768m
    ports:
      # Host access for local Kafka tools only; no auth, so never public.
      - "127.0.0.1:19092:19092"
    volumes:
      - redpanda_data:/var/lib/redpanda/data
    networks: [ spotto ]
```

and this top-level block above `networks:`:

```yaml
volumes:
  redpanda_data:
```

Add `redpanda` to the `worker` service's `depends_on` (`depends_on: [ api, redpanda ]`).
While the broker is unreachable the relay retries each event with backoff, and
after 10 failed tries marks it `failed`. Failed events can be requeued from
`POST /admin/system/outbox/requeue`.

### 2. Set the environment

In Portainer (stack environment) or `.env`:

```env
KAFKA_BROKERS=redpanda:9092
# Optional, the defaults are fine:
# KAFKA_CLIENT_ID=spotto-api        (the worker overrides this to spotto-worker)
```

`KAFKA_BROKERS` is comma-separated, so a managed Kafka cluster works too
(`broker1:9092,broker2:9092`). The client has no SASL/TLS, so a managed
cluster must be reachable on a private network.

### 3. Create the topics

The publisher asks for topic auto-creation, but Redpanda has it off unless you
enable it. Create them once after the container starts:

```sh
docker compose exec redpanda rpk topic create spotto.bookings spotto.billing spotto.analytics
```

### 4. Redeploy and check

Redeploy the stack. The worker log should show:

```
worker: outbox relay enabled (brokers=[redpanda:9092])
```

`GET /admin/system/outbox` should report `relayEnabled: true` and the pending count
should drop to zero.

To watch events from your machine, port-forward or SSH to the host and run the
example consumer:

```sh
cd server
KAFKA_BROKERS=localhost:19092 go run ./cmd/event-consumer
```

## Turning it off again

Set `KAFKA_BROKERS=` (empty), remove the `redpanda` service and volume, and
redeploy. Then remove the old data on the host:

```sh
docker volume ls | grep redpanda_data
docker volume rm <stack>_redpanda_data
```
