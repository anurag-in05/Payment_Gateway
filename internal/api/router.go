package api

import (
	"log/slog"
	"net/http"

	"github.com/anurag/payment-gateway/internal/idempotency"
)

// NewRouter creates and configures the HTTP router with all routes and middleware.
// Uses Go 1.22+ enhanced ServeMux with pattern matching.
// idempSvc is applied only to mutating endpoints (POST /payments).
func NewRouter(handler *PaymentHandler, idempSvc *idempotency.Service, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	// Health check — no idempotency needed.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	})

	// POST /payments — wrapped with idempotency middleware so duplicate requests
	// with the same Idempotency-Key are detected and replayed without re-processing.
	mux.Handle("POST /payments",
		idempSvc.Middleware(http.HandlerFunc(handler.CreatePayment)))

	// GET is idempotent by nature — no extra middleware needed.
	mux.HandleFunc("GET /payments/{id}", handler.GetPayment)

	// POST /replay/{id} — re-enqueues a FAILED payment; idempotency not applied
	// since replay is an explicit operator action (not a retried client request).
	mux.HandleFunc("POST /replay/{id}", handler.ReplayPayment)

	// Global middleware chain: recovery → logging → router.
	var h http.Handler = mux
	h = RequestLogger(logger)(h)
	h = RecoveryMiddleware(logger)(h)

	return h
}
