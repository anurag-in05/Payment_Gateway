package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// postgresPaymentRepo is the production Postgres-backed implementation of PaymentRepository.
type postgresPaymentRepo struct {
	pool *pgxpool.Pool
}

// NewPostgresPaymentRepository creates a PaymentRepository backed by Postgres.
func NewPostgresPaymentRepository(pool *pgxpool.Pool) PaymentRepository {
	return &postgresPaymentRepo{pool: pool}
}

// Create inserts a new payment row, stamping created_at and updated_at.
func (r *postgresPaymentRepo) Create(ctx context.Context, payment *models.Payment) error {
	now := time.Now().UTC()
	payment.CreatedAt = now
	payment.UpdatedAt = now

	_, err := r.pool.Exec(ctx, `
		INSERT INTO payments (id, user_id, amount, currency, status, retry_count, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		payment.ID, payment.UserID, payment.Amount, payment.Currency,
		string(payment.Status), payment.RetryCount, payment.CreatedAt, payment.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}
	return nil
}

// GetByID fetches a single payment by its UUID; returns error if not found.
func (r *postgresPaymentRepo) GetByID(ctx context.Context, id string) (*models.Payment, error) {
	var p models.Payment
	var status string

	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, amount, currency, status, retry_count, created_at, updated_at
		FROM payments WHERE id = $1`, id).
		Scan(&p.ID, &p.UserID, &p.Amount, &p.Currency, &status,
			&p.RetryCount, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("payment not found: %s", id)
		}
		return nil, fmt.Errorf("get payment: %w", err)
	}
	p.Status = models.PaymentStatus(status)
	return &p, nil
}

// UpdateStatus sets a new status and bumps updated_at for the given payment.
func (r *postgresPaymentRepo) UpdateStatus(ctx context.Context, id string, status models.PaymentStatus) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE payments SET status = $1, updated_at = $2 WHERE id = $3`,
		string(status), time.Now().UTC(), id,
	)
	return err
}

// IncrementRetryCount atomically increments retry_count by 1 and returns the new value.
func (r *postgresPaymentRepo) IncrementRetryCount(ctx context.Context, id string) (int, error) {
	var newCount int
	err := r.pool.QueryRow(ctx, `
		UPDATE payments
		SET retry_count = retry_count + 1, updated_at = $1
		WHERE id = $2
		RETURNING retry_count`,
		time.Now().UTC(), id,
	).Scan(&newCount)
	if err != nil {
		return 0, fmt.Errorf("increment retry_count: %w", err)
	}
	return newCount, nil
}

// ResetRetryCount sets retry_count back to 0 (used by replay after FAILED → CREATED).
func (r *postgresPaymentRepo) ResetRetryCount(ctx context.Context, id string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE payments SET retry_count = 0, updated_at = $1 WHERE id = $2`,
		time.Now().UTC(), id,
	)
	if err != nil {
		return fmt.Errorf("reset retry_count: %w", err)
	}
	return nil
}

// GetByStatus returns all payments in the given status, used by the worker pool.
func (r *postgresPaymentRepo) GetByStatus(ctx context.Context, status models.PaymentStatus) ([]*models.Payment, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, amount, currency, status, retry_count, created_at, updated_at
		FROM payments WHERE status = $1`, string(status))
	if err != nil {
		return nil, fmt.Errorf("query payments by status: %w", err)
	}
	defer rows.Close()

	var payments []*models.Payment
	for rows.Next() {
		var p models.Payment
		var st string
		if err := rows.Scan(&p.ID, &p.UserID, &p.Amount, &p.Currency, &st,
			&p.RetryCount, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan payment: %w", err)
		}
		p.Status = models.PaymentStatus(st)
		payments = append(payments, &p)
	}
	return payments, rows.Err()
}
