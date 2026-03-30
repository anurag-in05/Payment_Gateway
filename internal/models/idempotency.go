package models

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// IdempotencyStatus represents the state of an idempotency record.
type IdempotencyStatus string

const (
	IdempotencyPending  IdempotencyStatus = "pending"
	IdempotencyComplete IdempotencyStatus = "complete"
)

// IdempotencyRecord stores the mapping between an idempotency key and its response.
type IdempotencyRecord struct {
	Key         string            `json:"key"`
	RequestHash string            `json:"request_hash"`
	Response    []byte            `json:"response,omitempty"`  // Raw JSON response
	StatusCode  int               `json:"status_code,omitempty"`
	Status      IdempotencyStatus `json:"status"`
	CreatedAt   time.Time         `json:"created_at"`
}

// HashRequest computes a SHA-256 hash of the request body.
// This is used to detect if the same idempotency key is being used
// with a different request payload (which is an error).
func HashRequest(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}
