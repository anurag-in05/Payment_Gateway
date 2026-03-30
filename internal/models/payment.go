package models

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

// PaymentStatus represents the lifecycle state of a payment.
type PaymentStatus string

const (
	StatusCreated    PaymentStatus = "CREATED"
	StatusProcessing PaymentStatus = "PROCESSING"
	StatusSuccess    PaymentStatus = "SUCCESS"
	StatusFailed     PaymentStatus = "FAILED"
)

// Payment is the core domain entity.
type Payment struct {
	ID         string        `json:"id"`
	UserID     string        `json:"user_id"`
	Amount     float64       `json:"amount"`
	Currency   string        `json:"currency"`
	Status     PaymentStatus `json:"status"`
	RetryCount int           `json:"retry_count"`
	CreatedAt  time.Time     `json:"created_at"`
	UpdatedAt  time.Time     `json:"updated_at"`
}

// CreatePaymentRequest is the inbound DTO for creating a payment.
type CreatePaymentRequest struct {
	UserID   string  `json:"user_id"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// Validate checks that all required fields are present and valid.
func (r *CreatePaymentRequest) Validate() map[string]string {
	errors := make(map[string]string)

	if r.UserID == "" {
		errors["user_id"] = "user_id is required"
	}
	if r.Amount <= 0 {
		errors["amount"] = "amount must be greater than 0"
	}
	if r.Currency == "" {
		errors["currency"] = "currency is required"
	} else if len(r.Currency) != 3 {
		errors["currency"] = "currency must be a 3-letter ISO code"
	}

	if len(errors) > 0 {
		return errors
	}
	return nil
}

// CreatePaymentResponse is the outbound DTO after creating a payment.
type CreatePaymentResponse struct {
	PaymentID string        `json:"payment_id"`
	Status    PaymentStatus `json:"status"`
}

// NewUUID generates a UUID v4 string using crypto/rand.
func NewUUID() string {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	if err != nil {
		panic(fmt.Sprintf("failed to generate UUID: %v", err))
	}
	// Set version (4) and variant (RFC 4122)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// IsValidUUID validates a UUID string format.
func IsValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return false
			}
		}
	}
	return true
}
