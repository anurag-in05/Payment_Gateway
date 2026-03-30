package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/replay"
	"github.com/anurag/payment-gateway/internal/service"
)

// PaymentHandler handles HTTP requests related to payments.
type PaymentHandler struct {
	service       *service.PaymentService
	replayService *replay.Service
	logger        *slog.Logger
}

// NewPaymentHandler creates a new PaymentHandler.
func NewPaymentHandler(svc *service.PaymentService, replaySvc *replay.Service, logger *slog.Logger) *PaymentHandler {
	return &PaymentHandler{
		service:       svc,
		replayService: replaySvc,
		logger:        logger,
	}
}

// CreatePayment handles POST /payments.
func (h *PaymentHandler) CreatePayment(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req models.CreatePaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	resp, err := h.service.CreatePayment(r.Context(), &req)
	if err != nil {
		var validationErr *service.ValidationError
		if errors.As(err, &validationErr) {
			h.respondJSON(w, http.StatusBadRequest, map[string]interface{}{
				"error":  "validation failed",
				"fields": validationErr.Fields,
			})
			return
		}

		h.logger.Error("failed to create payment", slog.String("error", err.Error()))
		h.respondError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	h.respondJSON(w, http.StatusCreated, resp)
}

// GetPayment handles GET /payments/{id}.
func (h *PaymentHandler) GetPayment(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Extract payment ID from URL path: /payments/{id}
	id := r.PathValue("id")
	if id == "" {
		h.respondError(w, http.StatusBadRequest, "payment id is required")
		return
	}

	if !models.IsValidUUID(id) {
		h.respondError(w, http.StatusBadRequest, "invalid payment id format")
		return
	}

	payment, err := h.service.GetPayment(r.Context(), id)
	if err != nil {
		h.logger.Error("failed to get payment",
			slog.String("payment_id", id),
			slog.String("error", err.Error()),
		)
		h.respondError(w, http.StatusNotFound, "payment not found")
		return
	}

	h.respondJSON(w, http.StatusOK, payment)
}

// ReplayPayment handles POST /replay/{id}.
// Only FAILED payments are eligible; returns 409 for any other status.
func (h *PaymentHandler) ReplayPayment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		h.respondError(w, http.StatusBadRequest, "payment id is required")
		return
	}
	if !models.IsValidUUID(id) {
		h.respondError(w, http.StatusBadRequest, "invalid payment id format")
		return
	}

	if err := h.replayService.Replay(r.Context(), id); err != nil {
		if errors.Is(err, replay.ErrNotEligible) {
			h.respondError(w, http.StatusConflict, err.Error())
			return
		}
		h.logger.Error("failed to replay payment",
			slog.String("payment_id", id),
			slog.String("error", err.Error()),
		)
		h.respondError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	h.respondJSON(w, http.StatusAccepted, map[string]string{
		"payment_id": id,
		"status":     "queued for replay",
	})
}

func (h *PaymentHandler) respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.logger.Error("failed to encode response", slog.String("error", err.Error()))
	}
}

func (h *PaymentHandler) respondError(w http.ResponseWriter, status int, message string) {
	h.respondJSON(w, status, map[string]string{"error": message})
}
