package replay

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/queue"
	"github.com/anurag/payment-gateway/internal/repository"
	"github.com/anurag/payment-gateway/internal/statemachine"
)

// ErrNotEligible is returned when the payment is not in FAILED status.
var ErrNotEligible = fmt.Errorf("payment is not eligible for replay: must be in FAILED status")

// Service handles replaying failed payments.
type Service struct {
	repo   repository.PaymentRepository
	dlq    repository.DLQRepository
	queue  queue.JobQueue
	logger *slog.Logger
}

// NewService creates a new replay Service with injected dependencies.
func NewService(repo repository.PaymentRepository, dlq repository.DLQRepository, q queue.JobQueue, logger *slog.Logger) *Service {
	return &Service{repo: repo, dlq: dlq, queue: q, logger: logger}
}

// Replay validates that the payment is FAILED, transitions it back to CREATED,
// resets its retry_count to 0, and re-enqueues it for processing.
func (s *Service) Replay(ctx context.Context, paymentID string) error {
	// ── Validate UUID ─────────────────────────────────────────────────────────
	if !models.IsValidUUID(paymentID) {
		return fmt.Errorf("invalid payment id: %s", paymentID)
	}

	// ── Fetch current state ───────────────────────────────────────────────────
	payment, err := s.repo.GetByID(ctx, paymentID)
	if err != nil {
		return fmt.Errorf("get payment: %w", err)
	}

	// ── Eligibility check: only FAILED payments can be replayed ──────────────
	if payment.Status != models.StatusFailed {
		s.logger.Info("replay rejected: payment not in FAILED state",
			slog.String("payment_id", paymentID),
			slog.String("status", string(payment.Status)),
		)
		return ErrNotEligible
	}

	// ── State transition: FAILED → CREATED ───────────────────────────────────
	// statemachine.Validate enforces this edge is allowed.
	if err := statemachine.Validate(payment.Status, models.StatusCreated); err != nil {
		return fmt.Errorf("state machine: %w", err)
	}
	if err := s.repo.UpdateStatus(ctx, paymentID, models.StatusCreated); err != nil {
		return fmt.Errorf("update status FAILED→CREATED: %w", err)
	}
	payment.Status = models.StatusCreated

	// ── Reset retry count so the full retry budget is available again ─────────
	if err := s.repo.ResetRetryCount(ctx, paymentID); err != nil {
		return fmt.Errorf("reset retry count: %w", err)
	}

	// ── Re-enqueue ────────────────────────────────────────────────────────────
	if err := s.queue.Enqueue(ctx, paymentID); err != nil {
		return fmt.Errorf("re-enqueue payment: %w", err)
	}

	s.logger.Info("payment replayed",
		slog.String("payment_id", paymentID),
	)
	return nil
}
