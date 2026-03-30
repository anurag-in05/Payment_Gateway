# Idempotent Payment Gateway

A production-grade payment processing backend built in Go, demonstrating distributed systems patterns including idempotency, distributed locking, async worker pools, state machines, and fault-tolerant retry logic.

## Architecture Overview

```
┌─────────────────────────────────────────────────────────────┐
│                        HTTP Layer                           │
│  POST /payments · GET /payments/{id} · POST /replay/{id}    │
└────────────────┬────────────────────────────────────────────┘
                 │
                 ▼
┌────────────────────────────┐
│   Idempotency Middleware   │  ← SHA-256 request hashing
│   INSERT … ON CONFLICT     │    atomic DB-level dedup
└────────────────┬───────────┘
                 │
                 ▼
┌────────────────────────────┐     ┌──────────────────────┐
│      Payment Service       │────▶│   Redis Job Queue    │
│   CreatePayment            │     │   LPUSH / BRPOP FIFO │
│   ProcessPayment           │     └──────────┬───────────┘
│   GetPayment               │                │
└────────────────────────────┘                ▼
                                  ┌──────────────────────┐
┌────────────────────────────┐    │    Worker Pool       │
│    State Machine           │    │  N goroutines        │
│  CREATED → PROCESSING      │◀───│  context-aware drain │
│  PROCESSING → SUCCESS      │    └──────────────────────┘
│  PROCESSING → FAILED       │
│  FAILED → CREATED (replay) │    ┌──────────────────────┐
└────────────────────────────┘    │  Distributed Lock    │
                                  │  Redis SET NX EX     │
┌────────────────────────────┐    │  30s TTL auto-expiry │
│   Postgres (pgx/v5)        │    └──────────────────────┘
│   payments                 │
│   idempotency_keys         │    ┌──────────────────────┐
│   dlq_jobs                 │    │  Dead Letter Queue   │
└────────────────────────────┘    │  exhausted retries   │
                                  │  parked in dlq_jobs  │
                                  └──────────────────────┘
```

## Key Design Decisions

### Idempotency via atomic DB insert
Duplicate detection uses `INSERT … ON CONFLICT DO NOTHING` with a SHA-256 hash of the request body. If `RowsAffected == 0`, the key already existed — the stored response is replayed verbatim. Race-safe without application-level locking.

### Distributed locking with Redis SET NX
Before any worker touches a payment, it acquires a Redis lock (`SET key 1 NX EX 30`). If another worker already holds it, the current worker skips gracefully. The lock auto-expires after 30s, preventing deadlocks on worker crashes.

### State machine enforcement
All status transitions are validated through a single `statemachine.Validate(from, to)` call before any DB write. Invalid transitions (e.g. `SUCCESS → CREATED`) are rejected at the service layer.

### Exponential backoff inside workers
Failed payments sleep `2^(retry_count-1)` seconds before re-attempting, using `select { time.After(…) | ctx.Done() }` so graceful shutdown is never blocked by a sleeping worker.

### DLQ as a Postgres table
Exhausted payments (exceeded `MAX_RETRIES`) are written to `dlq_jobs` with their full serialized payload. Makes inspection and replay via `POST /replay/{id}` straightforward without an external message broker.

## Project Structure

```
.
├── cmd/server/main.go                   # Wires all dependencies, starts HTTP + workers
├── internal/
│   ├── api/
│   │   ├── handler.go                   # CreatePayment, GetPayment, ReplayPayment
│   │   ├── router.go                    # Route registration + global middleware
│   │   └── middleware.go                # Request logger, panic recovery
│   ├── idempotency/
│   │   ├── idempotency.go               # HTTP middleware — dedup + response replay
│   │   └── repository.go               # Postgres + in-memory implementations
│   ├── service/
│   │   └── payment_service.go           # Core business logic
│   ├── statemachine/
│   │   └── statemachine.go              # Valid transition map + Validate()
│   ├── worker/
│   │   └── worker.go                    # Goroutine pool with graceful drain
│   ├── queue/
│   │   └── queue.go                     # Redis LPUSH/BRPOP FIFO queue
│   ├── lock/
│   │   └── lock.go                      # Redis SET NX distributed lock
│   ├── replay/
│   │   └── replay.go                    # FAILED → CREATED re-enqueue logic
│   ├── repository/
│   │   ├── payment_repository.go        # PaymentRepository interface + in-memory impl
│   │   ├── postgres_payment_repository.go
│   │   └── dlq_repository.go            # DLQRepository + both implementations
│   ├── models/                          # Payment, DLQJob, IdempotencyRecord structs
│   ├── db/postgres.go                   # pgxpool setup + ping
│   └── redis/redis.go                   # go-redis client setup + ping
├── migrations/
│   ├── 001_create_payments.sql
│   ├── 002_create_idempotency_keys.sql
│   └── 003_create_dlq_jobs.sql
└── pkg/configs/config.go                # Env-based config with .env fallback
```

## API Reference

### Create Payment
```http
POST /payments
Content-Type: application/json
Idempotency-Key: <unique-client-key>   # optional but recommended

{
  "user_id":  "user_123",
  "amount":   99.99,
  "currency": "USD"
}
```
```json
{ "payment_id": "3f2b1c4d-...", "status": "CREATED" }
```

### Get Payment
```http
GET /payments/{payment_id}
```
```json
{
  "id": "3f2b1c4d-...",
  "user_id": "user_123",
  "amount": 99.99,
  "currency": "USD",
  "status": "SUCCESS",
  "retry_count": 0,
  "created_at": "2026-03-30T12:00:00Z",
  "updated_at": "2026-03-30T12:00:01Z"
}
```

### Replay Failed Payment
```http
POST /replay/{payment_id}
```
```json
{ "payment_id": "3f2b1c4d-...", "status": "queued for replay" }
```
Returns `409 Conflict` if the payment is not in `FAILED` status.

### Health Check
```http
GET /health
```

## Payment Lifecycle

```
               ┌─────────┐
   POST        │         │
  /payments ──▶│ CREATED │────────────────────────────┐
               │         │                            │
               └────┬────┘                            │ replay
                    │ worker picks up                 │ POST /replay/{id}
                    ▼                                 │
               ┌────────────┐                         │
               │ PROCESSING │                         │
               └──────┬─────┘                         │
                      │                               │
           ┌──────────┴──────────┐                    │
           ▼                     ▼                    │
      ┌─────────┐          ┌────────┐  retry++        │
      │ SUCCESS │          │ FAILED │─── < max ───────┘
      │(terminal)│         │        │
      └─────────┘          └───┬────┘
                               │ >= MAX_RETRIES
                               ▼
                         ┌──────────┐
                         │ dlq_jobs │
                         └──────────┘
```

## Idempotency Flow

```
Request + Idempotency-Key header
         │
         ▼
  SHA-256 hash of request body
         │
         ▼
  INSERT … ON CONFLICT DO NOTHING
         │
   ┌─────┴────────────┐
   │ rows=1           │ rows=0 (key exists)
   │ (we own it)      │
   ▼                  ▼
Run handler      Hash match?
Save response    ├── No  → 422 (body changed, same key = client bug)
                 ├── Yes + complete → replay cached response + X-Idempotent-Replayed: true
                 └── Yes + pending  → 409 (another request still in-flight)
```

## Setup

### Prerequisites
- Go 1.21+
- PostgreSQL
- Redis

### Running locally

```bash
# 1. Start dependencies
docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=postgres postgres:16
docker run -d -p 6379:6379 redis:7

# 2. Create database and apply migrations
psql postgres://postgres:postgres@localhost:5432/postgres -c "CREATE DATABASE payment_gateway;"
psql postgres://postgres:postgres@localhost:5432/payment_gateway \
  -f migrations/001_create_payments.sql \
  -f migrations/002_create_idempotency_keys.sql \
  -f migrations/003_create_dlq_jobs.sql

# 3. Set config (or create a .env file)
export DB_DSN="postgres://postgres:postgres@localhost:5432/payment_gateway?sslmode=disable"
export REDIS_ADDR="localhost:6379"

# 4. Run
go run ./cmd/server
```

### Configuration

| Variable       | Default        | Description                            |
|----------------|----------------|----------------------------------------|
| `SERVER_PORT`  | `8080`         | HTTP listen port                       |
| `DB_DSN`       | *(see config)* | Postgres connection string             |
| `REDIS_ADDR`   | `localhost:6379` | Redis address                        |
| `WORKER_COUNT` | `4`            | Background worker goroutines           |
| `MAX_RETRIES`  | `3`            | Attempts before a payment goes to DLQ  |
| `LOG_LEVEL`    | `debug`        | Log verbosity                          |

## Tests

Tests use in-memory repository and queue fakes — no Postgres or Redis required.

```bash
go test ./...
```

| Package         | What's tested                                                    |
|-----------------|------------------------------------------------------------------|
| `statemachine`  | All valid/invalid transitions, terminal state, unknown status    |
| `models`        | Validation rules, SHA-256 hashing, UUID generation + uniqueness  |
| `idempotency`   | No-key passthrough, new key, replay, hash mismatch 422, pending 409 |
| `service`       | Create, process success, lock skip, concurrency (10 workers → 1 wins) |
| `replay`        | FAILED→CREATED+retry reset, non-FAILED rejection, invalid UUID   |

## Database Schema

**payments**
```sql
id           UUID PRIMARY KEY
user_id      VARCHAR(255) NOT NULL
amount       DECIMAL(15,2) NOT NULL
currency     VARCHAR(3) NOT NULL
status       VARCHAR(20) NOT NULL DEFAULT 'CREATED'
retry_count  INT NOT NULL DEFAULT 0
created_at   TIMESTAMPTZ NOT NULL
updated_at   TIMESTAMPTZ NOT NULL
```

**idempotency_keys**
```sql
key          VARCHAR(255) PRIMARY KEY
request_hash VARCHAR(64) NOT NULL       -- SHA-256 of request body
response     JSONB                      -- cached HTTP response
status_code  INT
status       VARCHAR(20) DEFAULT 'pending'
created_at   TIMESTAMPTZ NOT NULL
```

**dlq_jobs**
```sql
id           UUID PRIMARY KEY DEFAULT gen_random_uuid()
payment_id   UUID REFERENCES payments(id)
reason       TEXT NOT NULL
retry_count  INT NOT NULL
payload      JSONB NOT NULL             -- full payment snapshot at time of failure
created_at   TIMESTAMPTZ NOT NULL
```

## Tech Stack

| Concern    | Choice                                              |
|------------|-----------------------------------------------------|
| Language   | Go 1.25                                             |
| Database   | PostgreSQL via `pgx/v5` with connection pooling     |
| Cache/Queue| Redis via `go-redis/v9`                             |
| Logging    | `log/slog` structured JSON                          |
| HTTP       | `net/http` stdlib ServeMux (Go 1.22 path patterns)  |
| Testing    | `testing` stdlib + `net/http/httptest`              |
