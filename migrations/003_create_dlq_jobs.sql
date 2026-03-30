-- 003_create_dlq_jobs.sql
-- Stores payments that exhausted all retries so they can be inspected and replayed.

CREATE TABLE IF NOT EXISTS dlq_jobs (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id   UUID NOT NULL REFERENCES payments(id),
    reason       TEXT NOT NULL,
    retry_count  INT NOT NULL DEFAULT 0,
    payload      JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Fast lookup by payment_id when checking replay eligibility.
CREATE INDEX IF NOT EXISTS idx_dlq_jobs_payment_id ON dlq_jobs (payment_id);
