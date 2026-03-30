-- 002_create_idempotency_keys.sql
-- Stores idempotency records to prevent duplicate payment processing.

CREATE TABLE IF NOT EXISTS idempotency_keys (
    key          VARCHAR(255) PRIMARY KEY,
    request_hash VARCHAR(64) NOT NULL,
    response     JSONB,
    status_code  INT,
    status       VARCHAR(20) NOT NULL DEFAULT 'pending',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- The PRIMARY KEY on `key` provides the UNIQUE constraint needed
-- for atomic insert via INSERT ... ON CONFLICT.
