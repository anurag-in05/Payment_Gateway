package models_test

import (
	"strings"
	"testing"

	"github.com/anurag/payment-gateway/internal/models"
)

// ── CreatePaymentRequest.Validate ────────────────────────────────────────────

func TestValidate_ValidRequest(t *testing.T) {
	req := &models.CreatePaymentRequest{UserID: "u1", Amount: 10.0, Currency: "USD"}
	if errs := req.Validate(); errs != nil {
		t.Errorf("expected no errors, got %v", errs)
	}
}

func TestValidate_MissingUserID(t *testing.T) {
	req := &models.CreatePaymentRequest{Amount: 10.0, Currency: "USD"}
	errs := req.Validate()
	if errs == nil {
		t.Fatal("expected validation error for missing user_id")
	}
	if _, ok := errs["user_id"]; !ok {
		t.Errorf("expected user_id error, got %v", errs)
	}
}

func TestValidate_ZeroAmount(t *testing.T) {
	req := &models.CreatePaymentRequest{UserID: "u1", Amount: 0, Currency: "USD"}
	errs := req.Validate()
	if errs == nil {
		t.Fatal("expected validation error for zero amount")
	}
	if _, ok := errs["amount"]; !ok {
		t.Errorf("expected amount error, got %v", errs)
	}
}

func TestValidate_NegativeAmount(t *testing.T) {
	req := &models.CreatePaymentRequest{UserID: "u1", Amount: -5, Currency: "USD"}
	errs := req.Validate()
	if errs == nil || errs["amount"] == "" {
		t.Errorf("expected amount error for negative amount, got %v", errs)
	}
}

func TestValidate_InvalidCurrencyLength(t *testing.T) {
	req := &models.CreatePaymentRequest{UserID: "u1", Amount: 10.0, Currency: "US"}
	errs := req.Validate()
	if errs == nil {
		t.Fatal("expected validation error for 2-letter currency")
	}
	if _, ok := errs["currency"]; !ok {
		t.Errorf("expected currency error, got %v", errs)
	}
}

func TestValidate_EmptyCurrency(t *testing.T) {
	req := &models.CreatePaymentRequest{UserID: "u1", Amount: 10.0, Currency: ""}
	errs := req.Validate()
	if errs == nil || errs["currency"] == "" {
		t.Errorf("expected currency error, got %v", errs)
	}
}

func TestValidate_MultipleErrors(t *testing.T) {
	req := &models.CreatePaymentRequest{}
	errs := req.Validate()
	if len(errs) < 3 {
		t.Errorf("expected 3 validation errors, got %d: %v", len(errs), errs)
	}
}

// ── HashRequest ───────────────────────────────────────────────────────────────

func TestHashRequest_Deterministic(t *testing.T) {
	body := []byte(`{"user_id":"u1","amount":100}`)
	h1 := models.HashRequest(body)
	h2 := models.HashRequest(body)
	if h1 != h2 {
		t.Errorf("hash is not deterministic: %q != %q", h1, h2)
	}
}

func TestHashRequest_DifferentInputsDifferentHashes(t *testing.T) {
	h1 := models.HashRequest([]byte(`{"amount":100}`))
	h2 := models.HashRequest([]byte(`{"amount":200}`))
	if h1 == h2 {
		t.Error("different inputs produced the same hash")
	}
}

func TestHashRequest_IsHex(t *testing.T) {
	h := models.HashRequest([]byte("test"))
	for _, c := range h {
		if !strings.ContainsRune("0123456789abcdef", c) {
			t.Errorf("hash contains non-hex character: %q", h)
			break
		}
	}
}

// ── NewUUID / IsValidUUID ─────────────────────────────────────────────────────

func TestNewUUID_Format(t *testing.T) {
	id := models.NewUUID()
	if !models.IsValidUUID(id) {
		t.Errorf("NewUUID produced invalid UUID: %q", id)
	}
}

func TestNewUUID_Uniqueness(t *testing.T) {
	ids := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		id := models.NewUUID()
		if _, seen := ids[id]; seen {
			t.Fatalf("duplicate UUID generated: %q", id)
		}
		ids[id] = struct{}{}
	}
}

func TestIsValidUUID_Valid(t *testing.T) {
	if !models.IsValidUUID("550e8400-e29b-41d4-a716-446655440000") {
		t.Error("expected valid UUID to pass")
	}
}

func TestIsValidUUID_TooShort(t *testing.T) {
	if models.IsValidUUID("550e8400-e29b-41d4") {
		t.Error("expected short string to fail UUID validation")
	}
}

func TestIsValidUUID_WrongDashPosition(t *testing.T) {
	if models.IsValidUUID("550e8400ae29b-41d4-a716-446655440000") {
		t.Error("expected UUID with wrong dash position to fail")
	}
}
