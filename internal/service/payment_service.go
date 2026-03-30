package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/anurag/payment-gateway/internal/lock"
	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/queue"
	"github.com/anurag/payment-gateway/internal/repository"
	"github.com/anurag/payment-gateway/internal/statemachine"
)

// PaymentService handles payment business logic.
type PaymentService struct {
	repo       repository.PaymentRepository
	dlq        repository.DLQRepository
	queue      queue.JobQueue
	locker     lock.Lock
	maxRetries int
	logger     *slog.Logger
}

// NewPaymentService creates a new PaymentService with injected dependencies.
func NewPaymentService(
	repo repository.PaymentRepository,
	dlq repository.DLQRepository,
	q queue.JobQueue,
	locker lock.Lock,
	maxRetries int,
	logger *slog.Logger,
) *PaymentService {
	return &PaymentService{
		repo:       repo,
		dlq:        dlq,
		queue:      q,
		locker:     locker,
		maxRetries: maxRetries,
		logger:     logger,
	}
}

// CreatePayment validates the request, generates a payment ID, and stores it with status CREATED.
func (s *PaymentService) CreatePayment(ctx context.Context, req *models.CreatePaymentRequest) (*models.CreatePaymentResponse, error) {
	// Validate input
	if errs := req.Validate(); errs != nil {
		return nil, &ValidationError{Fields: errs}
	}

	// Generate unique payment ID
	paymentID := models.NewUUID()

	payment := &models.Payment{
		ID:       paymentID,
		UserID:   req.UserID,
		Amount:   req.Amount,
		Currency: req.Currency,
		Status:   models.StatusCreated,
	}

	s.logger.Info("creating payment",
		slog.String("payment_id", paymentID),
		slog.String("user_id", req.UserID),
		slog.Float64("amount", req.Amount),
		slog.String("currency", req.Currency),
	)

	if err := s.repo.Create(ctx, payment); err != nil {
		s.logger.Error("failed to create payment",
			slog.String("payment_id", paymentID),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("create payment: %w", err)
	}

	// Enqueue for async processing. If this fails the payment row exists in DB
	// with CREATED status — it can be retried or replayed later.
	if err := s.queue.Enqueue(ctx, paymentID); err != nil {
		s.logger.Error("failed to enqueue payment",
			slog.String("payment_id", paymentID),
			slog.String("error", err.Error()),
		)
		return nil, fmt.Errorf("enqueue payment: %w", err)
	}

	s.logger.Info("payment created and enqueued",
		slog.String("payment_id", paymentID),
	)

	return &models.CreatePaymentResponse{
		PaymentID: paymentID,
		Status:    models.StatusCreated,
	}, nil
}

// ProcessPayment transitions a payment from CREATED → PROCESSING → SUCCESS/FAILED.
// It acquires a distributed Redis lock before touching the payment so that
// concurrent workers cannot double-process the same record.
func (s *PaymentService) ProcessPayment(ctx context.Context, paymentID string) error {
	// ── Acquire distributed lock ──────────────────────────────────────────
	// If another worker already holds the lock, skip gracefully — it will finish.
	if err := s.locker.Acquire(ctx, paymentID); err != nil {
		if errors.Is(err, lock.ErrLockNotAcquired) {
			s.logger.Info("payment already being processed, skipping",
				slog.String("payment_id", paymentID),
			)
			return nil
		}
		return fmt.Errorf("acquire lock: %w", err)
	}
	// Always release, even on error paths — defer runs before the function returns.
	defer func() {
		if err := s.locker.Release(ctx, paymentID); err != nil {
			s.logger.Error("failed to release lock",
				slog.String("payment_id", paymentID),
				slog.String("error", err.Error()),
			)
		}
	}()

	// ── Fetch current state ───────────────────────────────────────────────
	payment, err := s.repo.GetByID(ctx, paymentID)
	if err != nil {
		return fmt.Errorf("get payment: %w", err)
	}

	// ── Guard: only process CREATED payments ─────────────────────────────
	// Stale queue entries (already processed or replayed) are skipped gracefully.
	if payment.Status != models.StatusCreated {
		s.logger.Info("payment not in CREATED state, skipping",
			slog.String("payment_id", paymentID),
			slog.String("status", string(payment.Status)),
		)
		return nil
	}

	// ── Exponential backoff delay ─────────────────────────────────────────
	// Each retry waits 2^(retry_count-1) seconds before re-attempting.
	// retry_count=0 (first attempt) → no sleep.
	// retry_count=1 → 1 s, retry_count=2 → 2 s, retry_count=3 → 4 s …
	if payment.RetryCount > 0 {
		backoff := time.Duration(math.Pow(2, float64(payment.RetryCount-1))) * time.Second
		s.logger.Info("backing off before retry",
			slog.String("payment_id", paymentID),
			slog.Int("retry_count", payment.RetryCount),
			slog.Duration("backoff", backoff),
		)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// ── CREATED → PROCESSING ──────────────────────────────────────────────
	if err := s.transitionTo(ctx, payment, models.StatusProcessing); err != nil {
		return err
	}
	s.logger.Info("payment processing started",
		slog.String("payment_id", paymentID),
		slog.Int("attempt", payment.RetryCount+1),
	)

	// ── Call processor ────────────────────────────────────────────────────
	// TODO: replace with real processor (Stripe, bank API, etc.) in future phases.
	processingErr := simulateProcessor(payment)

	// ── Success path ──────────────────────────────────────────────────────
	if processingErr == nil {
		if err := s.transitionTo(ctx, payment, models.StatusSuccess); err != nil {
			return err
		}
		s.logger.Info("payment succeeded", slog.String("payment_id", paymentID))
		return nil
	}

	// ── Failure path: increment retry count, then retry or DLQ ───────────
	s.logger.Error("processor returned error",
		slog.String("payment_id", paymentID),
		slog.String("error", processingErr.Error()),
	)

	// Always transition to FAILED first (PROCESSING → FAILED is always valid).
	if err := s.transitionTo(ctx, payment, models.StatusFailed); err != nil {
		return err
	}

	newCount, err := s.repo.IncrementRetryCount(ctx, paymentID)
	if err != nil {
		return fmt.Errorf("increment retry count: %w", err)
	}
	payment.RetryCount = newCount

	if newCount >= s.maxRetries {
		// ── Exhausted — park in DLQ ───────────────────────────────────────
		s.logger.Error("payment exceeded max retries, moving to DLQ",
			slog.String("payment_id", paymentID),
			slog.Int("retry_count", newCount),
		)
		payload, _ := json.Marshal(payment)
		if dlqErr := s.dlq.Insert(ctx, paymentID, processingErr.Error(), newCount, payload); dlqErr != nil {
			s.logger.Error("failed to insert DLQ job",
				slog.String("payment_id", paymentID),
				slog.String("error", dlqErr.Error()),
			)
		}
		return processingErr
	}

	// ── Still have retries — reset to CREATED and re-enqueue ─────────────
	s.logger.Info("scheduling retry",
		slog.String("payment_id", paymentID),
		slog.Int("retry_count", newCount),
		slog.Int("max_retries", s.maxRetries),
	)
	if err := s.transitionTo(ctx, payment, models.StatusCreated); err != nil {
		return err
	}
	if err := s.queue.Enqueue(ctx, paymentID); err != nil {
		return fmt.Errorf("re-enqueue for retry: %w", err)
	}
	return nil
}

// transitionTo validates the from→to edge via the state machine, then persists
// the new status. It updates payment.Status on success so callers stay in sync.
func (s *PaymentService) transitionTo(ctx context.Context, payment *models.Payment, to models.PaymentStatus) error {
	if err := statemachine.Validate(payment.Status, to); err != nil {
		s.logger.Error("invalid state transition",
			slog.String("payment_id", payment.ID),
			slog.String("from", string(payment.Status)),
			slog.String("to", string(to)),
			slog.String("error", err.Error()),
		)
		return err
	}
	if err := s.repo.UpdateStatus(ctx, payment.ID, to); err != nil {
		return fmt.Errorf("update status %s→%s: %w", payment.Status, to, err)
	}
	payment.Status = to // keep the in-memory copy consistent
	return nil
}

// simulateProcessor is a stand-in for a real external payment call.
// Replaced by actual processor integration in a future phase.
func simulateProcessor(_ *models.Payment) error {
	return nil
}

// GetPayment retrieves a payment by its ID.
func (s *PaymentService) GetPayment(ctx context.Context, id string) (*models.Payment, error) {
	return s.repo.GetByID(ctx, id)
}

// ValidationError holds field-level validation errors.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("validation failed: %v", e.Fields)
}
