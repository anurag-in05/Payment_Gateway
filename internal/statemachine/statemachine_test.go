package statemachine_test

import (
	"errors"
	"testing"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/statemachine"
)

func TestValidate_AllowedTransitions(t *testing.T) {
	cases := []struct {
		from models.PaymentStatus
		to   models.PaymentStatus
	}{
		{models.StatusCreated, models.StatusProcessing},
		{models.StatusProcessing, models.StatusSuccess},
		{models.StatusProcessing, models.StatusFailed},
		{models.StatusFailed, models.StatusCreated}, // replay path
	}

	for _, tc := range cases {
		if err := statemachine.Validate(tc.from, tc.to); err != nil {
			t.Errorf("expected %s → %s to be valid, got error: %v", tc.from, tc.to, err)
		}
	}
}

func TestValidate_ForbiddenTransitions(t *testing.T) {
	cases := []struct {
		from models.PaymentStatus
		to   models.PaymentStatus
	}{
		{models.StatusCreated, models.StatusSuccess},
		{models.StatusCreated, models.StatusFailed},
		{models.StatusCreated, models.StatusCreated},
		{models.StatusProcessing, models.StatusCreated},
		{models.StatusProcessing, models.StatusProcessing},
		{models.StatusSuccess, models.StatusCreated},
		{models.StatusSuccess, models.StatusProcessing},
		{models.StatusSuccess, models.StatusFailed},
		{models.StatusFailed, models.StatusProcessing},
		{models.StatusFailed, models.StatusSuccess},
		{models.StatusFailed, models.StatusFailed},
	}

	for _, tc := range cases {
		err := statemachine.Validate(tc.from, tc.to)
		if err == nil {
			t.Errorf("expected %s → %s to be invalid, got nil", tc.from, tc.to)
			continue
		}
		if !errors.Is(err, statemachine.ErrInvalidTransition) {
			t.Errorf("expected ErrInvalidTransition for %s → %s, got: %v", tc.from, tc.to, err)
		}
	}
}

func TestValidate_UnknownSourceStatus(t *testing.T) {
	err := statemachine.Validate("UNKNOWN", models.StatusCreated)
	if err == nil {
		t.Fatal("expected error for unknown source status")
	}
	if !errors.Is(err, statemachine.ErrInvalidTransition) {
		t.Errorf("expected ErrInvalidTransition, got: %v", err)
	}
}

func TestAllowedFrom_TerminalState(t *testing.T) {
	allowed := statemachine.AllowedFrom(models.StatusSuccess)
	if len(allowed) != 0 {
		t.Errorf("SUCCESS is terminal — expected no allowed transitions, got %v", allowed)
	}
}

func TestAllowedFrom_Created(t *testing.T) {
	allowed := statemachine.AllowedFrom(models.StatusCreated)
	if len(allowed) != 1 || allowed[0] != models.StatusProcessing {
		t.Errorf("expected [PROCESSING] from CREATED, got %v", allowed)
	}
}
