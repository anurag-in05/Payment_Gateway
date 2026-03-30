package idempotency

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"

	"github.com/anurag/payment-gateway/internal/models"
)

// Service wraps the Repository and exposes the HTTP middleware.
type Service struct {
	repo   Repository
	logger *slog.Logger
}

// NewService creates a new idempotency Service.
func NewService(repo Repository, logger *slog.Logger) *Service {
	return &Service{repo: repo, logger: logger}
}

// Middleware intercepts requests that carry an Idempotency-Key header.
// Flow:
//  1. No header → pass through unchanged.
//  2. Buffer body, compute SHA-256 hash.
//  3. AtomicInsert into DB:
//     - Inserted (we own it) → run handler, capture response, persist to DB.
//     - Conflict + complete  → replay cached response (200/201/etc).
//     - Conflict + pending   → 409 (another goroutine is still processing).
//     - Conflict + hash mismatch → 422 (same key, different body).
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			// No idempotency key — let the request through normally.
			next.ServeHTTP(w, r)
			return
		}

		// Buffer the body so we can (a) hash it and (b) let the handler read it.
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, `{"error":"failed to read request body"}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		requestHash := models.HashRequest(bodyBytes)

		record := &models.IdempotencyRecord{
			Key:         key,
			RequestHash: requestHash,
			Status:      models.IdempotencyPending,
		}

		// Atomic insert — exactly one request wins, the rest get the existing record.
		existing, err := s.repo.AtomicInsert(r.Context(), record)
		if err != nil && err != ErrKeyExists {
			s.logger.Error("idempotency atomic insert failed",
				slog.String("key", key),
				slog.String("error", err.Error()),
			)
			writeJSON(w, http.StatusInternalServerError, `{"error":"internal server error"}`)
			return
		}

		if err == ErrKeyExists {
			// Same key, different body — client bug, reject loudly.
			if existing.RequestHash != requestHash {
				writeJSON(w, http.StatusUnprocessableEntity,
					`{"error":"idempotency key reused with a different request body"}`)
				return
			}

			if existing.Status == models.IdempotencyComplete {
				// Replay the stored response exactly as it was originally sent.
				s.logger.Info("replaying idempotent response",
					slog.String("key", key),
					slog.Int("status_code", existing.StatusCode),
				)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Idempotent-Replayed", "true")
				w.WriteHeader(existing.StatusCode)
				w.Write(existing.Response)
				return
			}

			// Key exists but still pending — another request is in-flight.
			writeJSON(w, http.StatusConflict, `{"error":"request with this idempotency key is already being processed"}`)
			return
		}

		// We own the key — run the handler and capture its response.
		rec := newResponseRecorder(w)
		next.ServeHTTP(rec, r)

		// Persist the captured response so future duplicates get replayed.
		if saveErr := s.repo.UpdateResponse(r.Context(), key, rec.body.Bytes(), rec.statusCode); saveErr != nil {
			s.logger.Error("failed to save idempotency response",
				slog.String("key", key),
				slog.String("error", saveErr.Error()),
			)
			// The real response already went to the client — don't return an error here.
		}
	})
}

// ─── Response Recorder ───────────────────────────────────────────────────────

// responseRecorder captures the status code and body while still forwarding
// everything to the real http.ResponseWriter.
type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       bytes.Buffer
}

func newResponseRecorder(w http.ResponseWriter) *responseRecorder {
	return &responseRecorder{ResponseWriter: w, statusCode: http.StatusOK}
}

// WriteHeader captures the status code and forwards it downstream.
func (rr *responseRecorder) WriteHeader(code int) {
	rr.statusCode = code
	rr.ResponseWriter.WriteHeader(code)
}

// Write tees the response body into both the buffer and the real writer.
func (rr *responseRecorder) Write(b []byte) (int, error) {
	rr.body.Write(b)
	return rr.ResponseWriter.Write(b)
}

// ─── Helper ──────────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(body))
}
