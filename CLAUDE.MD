# Idempotent Payment Gateway — Task Tracker

## Phase 1: Project Setup
- [ ] Initialize Go module
- [ ] Create directory structure (clean architecture)
- [ ] Setup structured logging (JSON)
- [ ] Setup env-based configuration
- [ ] Setup Postgres DB connection + migration

## Phase 2: Basic Payment API
- [ ] Create `POST /payments` endpoint
- [ ] Request validation (user_id, amount, currency)
- [ ] Generate UUID payment_id, store with status=CREATED
- [ ] Return payment_id + status

## Phase 3: Idempotency Layer
- [ ] Idempotency-Key header support
- [ ] Idempotency table + migration
- [ ] Request body hashing
- [ ] Atomic insert with DB-level uniqueness
- [ ] Store & return cached responses

## Phase 4: Distributed Locking (Redis)
- [ ] Redis SET NX with expiry
- [ ] Lock acquisition before processing
- [ ] Lock release after processing
- [ ] Handle lock expiry / deadlocks

## Phase 5: Async Processing
- [ ] Job queue (Redis or channel)
- [ ] Worker pool with goroutines
- [ ] State transitions: CREATED → PROCESSING → SUCCESS/FAILED

## Phase 6: Payment State Machine
- [ ] Define valid transitions
- [ ] Enforce transition rules, reject invalid

## Phase 7: Retry + Failure Handling]
- [ ] Exponential backoff retries
- [ ] Max retry count (configurable)
- [ ] Dead Letter Queue (DLQ)

## Phase 8: Replay Failed Jobs
- [ ] `POST /replay/{payment_id}` endpoint
- [ ] Validate eligibility (FAILED only)
- [ ] Re-enqueue with reset metadata
- [ ] Respect idempotency rules

## Phase 9: Database Design
- [ ] payments table
- [ ] idempotency_keys table
- [ ] dlq_jobs table

## Phase 10: Observability
- [ ] Structured JSON logging
- [ ] Metrics (counters, latency)

## Phase 11: Testing
- [ ] Unit tests (idempotency, hashing)
- [ ] Concurrency tests
- [ ] Retry → DLQ tests
- [ ] Replay tests
