package models

import "time"

// DLQJob represents a payment that exhausted all retries and was parked in the
// Dead Letter Queue for manual inspection or replay.
type DLQJob struct {
	ID         string    `json:"id"`
	PaymentID  string    `json:"payment_id"`
	Reason     string    `json:"reason"`
	RetryCount int       `json:"retry_count"`
	Payload    []byte    `json:"payload"` // JSON-encoded Payment snapshot
	CreatedAt  time.Time `json:"created_at"`
}
