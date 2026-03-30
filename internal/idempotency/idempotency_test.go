package idempotency_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anurag/payment-gateway/internal/idempotency"
	"github.com/anurag/payment-gateway/internal/models"
)

// newTestService returns an idempotency.Service backed by the in-memory repo.
func newTestService() *idempotency.Service {
	return idempotency.NewService(idempotency.NewInMemoryRepository(), slog.Default())
}

// okHandler always responds 201 with a fixed JSON body.
var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(`{"payment_id":"abc","status":"CREATED"}`))
})

// ── No idempotency key ────────────────────────────────────────────────────────

func TestMiddleware_NoKey_PassesThrough(t *testing.T) {
	svc := newTestService()
	handler := svc.Middleware(okHandler)

	req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d", w.Code)
	}
	if w.Header().Get("X-Idempotent-Replayed") != "" {
		t.Error("expected no replay header when no idempotency key")
	}
}

// ── First request with new key ────────────────────────────────────────────────

func TestMiddleware_NewKey_RunsHandler(t *testing.T) {
	svc := newTestService()
	handler := svc.Middleware(okHandler)

	req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"user_id":"u1"}`))
	req.Header.Set("Idempotency-Key", "key-001")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("expected 201, got %d", w.Code)
	}
}

// ── Duplicate request — same key + same body ──────────────────────────────────

func TestMiddleware_DuplicateKey_ReplaysResponse(t *testing.T) {
	svc := newTestService()
	handler := svc.Middleware(okHandler)
	body := `{"user_id":"u1"}`

	// First request
	req1 := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(body))
	req1.Header.Set("Idempotency-Key", "key-002")
	w1 := httptest.NewRecorder()
	handler.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("first request: expected 201, got %d", w1.Code)
	}

	// Second request — same key, same body
	req2 := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(body))
	req2.Header.Set("Idempotency-Key", "key-002")
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, req2)

	if w2.Code != http.StatusCreated {
		t.Errorf("replay: expected 201, got %d", w2.Code)
	}
	if w2.Header().Get("X-Idempotent-Replayed") != "true" {
		t.Errorf("expected X-Idempotent-Replayed: true on replay response")
	}
	if w1.Body.String() != w2.Body.String() {
		t.Errorf("replayed body mismatch:\norig: %s\nreplay: %s", w1.Body, w2.Body)
	}
}

// ── Same key, different body → 422 ───────────────────────────────────────────

func TestMiddleware_SameKeyDifferentBody_Returns422(t *testing.T) {
	svc := newTestService()
	handler := svc.Middleware(okHandler)

	// First request
	req1 := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"user_id":"u1"}`))
	req1.Header.Set("Idempotency-Key", "key-003")
	handler.ServeHTTP(httptest.NewRecorder(), req1)

	// Second request — same key, different body
	req2 := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(`{"user_id":"u2","amount":999}`))
	req2.Header.Set("Idempotency-Key", "key-003")
	w2 := httptest.NewRecorder()
	handler.ServeHTTP(w2, req2)

	if w2.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for key reuse with different body, got %d", w2.Code)
	}
	assertErrorBody(t, w2.Body)
}

// ── Pending key (in-flight) → 409 ────────────────────────────────────────────
// We plant a pending record directly in the repo to simulate an in-flight request.

func TestMiddleware_PendingKey_Returns409(t *testing.T) {
	repo := idempotency.NewInMemoryRepository()
	svc := idempotency.NewService(repo, slog.Default())

	body := []byte(`{"user_id":"u1"}`)
	record := &models.IdempotencyRecord{
		Key:         "key-pending",
		RequestHash: models.HashRequest(body),
		Status:      models.IdempotencyPending,
	}
	// Insert a pending record — simulates an in-flight first request.
	repo.AtomicInsert(nil, record) //nolint:errcheck — expected nil, nil

	handler := svc.Middleware(okHandler)
	req := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(string(body)))
	req.Header.Set("Idempotency-Key", "key-pending")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("expected 409 for pending key, got %d", w.Code)
	}
	assertErrorBody(t, w.Body)
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func assertErrorBody(t *testing.T, body io.Reader) {
	t.Helper()
	var m map[string]string
	if err := json.NewDecoder(body).Decode(&m); err != nil {
		t.Errorf("expected JSON error body, decode failed: %v", err)
		return
	}
	if m["error"] == "" {
		t.Error("expected non-empty 'error' field in response body")
	}
}
