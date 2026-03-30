-- 001_create_payments.sql
-- Creates the payments table for storing payment records.

CREATE TABLE IF NOT EXISTS payments (
    id          UUID PRIMARY KEY,
    user_id     VARCHAR(255) NOT NULL,
    amount      DECIMAL(15, 2) NOT NULL,
    currency    VARCHAR(3) NOT NULL,
    status      VARCHAR(20) NOT NULL DEFAULT 'CREATED',
    retry_count INT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Index for querying payments by user
CREATE INDEX IF NOT EXISTS idx_payments_user_id ON payments (user_id);

-- Index for querying payments by status (useful for worker/retry queries)
CREATE INDEX IF NOT EXISTS idx_payments_status ON payments (status);
