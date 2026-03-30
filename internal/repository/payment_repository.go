package repository

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/anurag/payment-gateway/internal/models"
)

// PaymentRepository defines the data-access interface for payments.
// This abstraction allows swapping between in-memory (dev) and Postgres (prod) implementations.
type PaymentRepository interface {
	Create(ctx context.Context, payment *models.Payment) error
	GetByID(ctx context.Context, id string) (*models.Payment, error)
	UpdateStatus(ctx context.Context, id string, status models.PaymentStatus) error
	GetByStatus(ctx context.Context, status models.PaymentStatus) ([]*models.Payment, error)
	// IncrementRetryCount atomically bumps retry_count by 1 and returns the new value.
	IncrementRetryCount(ctx context.Context, id string) (int, error)
	// ResetRetryCount sets retry_count back to 0 (used by replay).
	ResetRetryCount(ctx context.Context, id string) error
}

// ─── In-Memory Implementation ────────────────────────────────────────────────
// Used for development and testing. Replace with PostgresPaymentRepository
// when database/sql + Postgres driver is available.

type inMemoryPaymentRepo struct {
	mu       sync.RWMutex
	payments map[string]*models.Payment
}

// NewInMemoryPaymentRepository creates a new in-memory payment repository.
func NewInMemoryPaymentRepository() PaymentRepository {
	return &inMemoryPaymentRepo{
		payments: make(map[string]*models.Payment),
	}
}

func (r *inMemoryPaymentRepo) Create(ctx context.Context, payment *models.Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.payments[payment.ID]; exists {
		return fmt.Errorf("payment with id %s already exists", payment.ID)
	}

	now := time.Now().UTC()
	payment.CreatedAt = now
	payment.UpdatedAt = now

	// Store a copy to prevent external mutation
	stored := *payment
	r.payments[payment.ID] = &stored
	return nil
}

func (r *inMemoryPaymentRepo) GetByID(ctx context.Context, id string) (*models.Payment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, exists := r.payments[id]
	if !exists {
		return nil, fmt.Errorf("payment not found: %s", id)
	}

	// Return a copy
	result := *p
	return &result, nil
}

func (r *inMemoryPaymentRepo) UpdateStatus(ctx context.Context, id string, status models.PaymentStatus) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	p, exists := r.payments[id]
	if !exists {
		return fmt.Errorf("payment not found: %s", id)
	}

	p.Status = status
	p.UpdatedAt = time.Now().UTC()
	return nil
}

func (r *inMemoryPaymentRepo) IncrementRetryCount(_ context.Context, id string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, exists := r.payments[id]
	if !exists {
		return 0, fmt.Errorf("payment not found: %s", id)
	}
	p.RetryCount++
	p.UpdatedAt = time.Now().UTC()
	return p.RetryCount, nil
}

func (r *inMemoryPaymentRepo) ResetRetryCount(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, exists := r.payments[id]
	if !exists {
		return fmt.Errorf("payment not found: %s", id)
	}
	p.RetryCount = 0
	p.UpdatedAt = time.Now().UTC()
	return nil
}

func (r *inMemoryPaymentRepo) GetByStatus(ctx context.Context, status models.PaymentStatus) ([]*models.Payment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*models.Payment
	for _, p := range r.payments {
		if p.Status == status {
			copied := *p
			result = append(result, &copied)
		}
	}
	return result, nil
}
