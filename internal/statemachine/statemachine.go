package statemachine

import (
	"errors"
	"fmt"

	"github.com/anurag/payment-gateway/internal/models"
)

// ErrInvalidTransition is returned when a caller attempts a forbidden state change.
var ErrInvalidTransition = errors.New("invalid state transition")

// validTransitions is the single source of truth for the payment lifecycle.
// Only edges listed here are permitted; everything else is rejected.
var validTransitions = map[models.PaymentStatus][]models.PaymentStatus{
	models.StatusCreated:    {models.StatusProcessing},
	models.StatusProcessing: {models.StatusSuccess, models.StatusFailed},
	models.StatusFailed:     {models.StatusCreated}, // re-queue on replay (Phase 8)
	models.StatusSuccess:    {},                      // terminal — no further transitions
}

// Validate checks whether transitioning from → to is permitted.
// Returns ErrInvalidTransition (wrapping details) on failure so callers can
// use errors.Is without losing the human-readable message.
func Validate(from, to models.PaymentStatus) error {
	allowed, exists := validTransitions[from]
	if !exists {
		return fmt.Errorf("%w: unknown source status %q", ErrInvalidTransition, from)
	}
	for _, s := range allowed {
		if s == to {
			return nil
		}
	}
	return fmt.Errorf("%w: %s → %s is not allowed", ErrInvalidTransition, from, to)
}

// AllowedFrom returns the set of statuses reachable from the given status.
// Useful for building error messages and docs.
func AllowedFrom(from models.PaymentStatus) []models.PaymentStatus {
	return validTransitions[from]
}
