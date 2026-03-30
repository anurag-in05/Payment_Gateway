package idempotency

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrKeyExists is returned when an idempotency key already exists in the store.
var ErrKeyExists = errors.New("idempotency key already exists")

// Repository defines the data-access interface for idempotency records.
type Repository interface {
	// AtomicInsert attempts to insert a new record. If the key already exists,
	// it returns ErrKeyExists along with the existing record.
	// This MUST be atomic — no "check-then-insert" allowed.
	AtomicInsert(ctx context.Context, record *models.IdempotencyRecord) (*models.IdempotencyRecord, error)

	// FindByKey retrieves an idempotency record by its key.
	FindByKey(ctx context.Context, key string) (*models.IdempotencyRecord, error)

	// UpdateResponse updates the stored response and marks the record as complete.
	UpdateResponse(ctx context.Context, key string, response []byte, statusCode int) error
}

// ─── Postgres Implementation ──────────────────────────────────────────────────

type postgresIdempotencyRepo struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository creates an idempotency Repository backed by Postgres.
func NewPostgresRepository(pool *pgxpool.Pool) Repository {
	return &postgresIdempotencyRepo{pool: pool}
}

// AtomicInsert uses INSERT ... ON CONFLICT DO NOTHING to guarantee one winner
// across concurrent requests. RowsAffected==0 means key already existed.
func (r *postgresIdempotencyRepo) AtomicInsert(ctx context.Context, record *models.IdempotencyRecord) (*models.IdempotencyRecord, error) {
	record.CreatedAt = time.Now().UTC()

	tag, err := r.pool.Exec(ctx, `
		INSERT INTO idempotency_keys (key, request_hash, status, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (key) DO NOTHING`,
		record.Key, record.RequestHash, string(models.IdempotencyPending), record.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("atomic insert idempotency key: %w", err)
	}

	// We inserted it — we own the lock.
	if tag.RowsAffected() == 1 {
		return nil, nil
	}

	// Someone beat us — fetch and return the existing record.
	existing, err := r.FindByKey(ctx, record.Key)
	if err != nil {
		return nil, err
	}
	return existing, ErrKeyExists
}

// FindByKey fetches a record; returns nil, nil if not found.
func (r *postgresIdempotencyRepo) FindByKey(ctx context.Context, key string) (*models.IdempotencyRecord, error) {
	var rec models.IdempotencyRecord
	var statusCode *int // nullable until response is saved
	var response []byte // nullable JSONB

	err := r.pool.QueryRow(ctx, `
		SELECT key, request_hash, response, status_code, status, created_at
		FROM idempotency_keys WHERE key = $1`, key).
		Scan(&rec.Key, &rec.RequestHash, &response, &statusCode, &rec.Status, &rec.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("find idempotency key: %w", err)
	}

	rec.Response = response
	if statusCode != nil {
		rec.StatusCode = *statusCode
	}
	return &rec, nil
}

// UpdateResponse saves the captured HTTP response and marks the key as complete.
func (r *postgresIdempotencyRepo) UpdateResponse(ctx context.Context, key string, response []byte, statusCode int) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE idempotency_keys
		SET response = $1, status_code = $2, status = $3
		WHERE key = $4`,
		response, statusCode, string(models.IdempotencyComplete), key,
	)
	if err != nil {
		return fmt.Errorf("update idempotency response: %w", err)
	}
	return nil
}

// ─── In-Memory Implementation ────────────────────────────────────────────────
// Thread-safe fallback for tests and local dev without Postgres.

type inMemoryIdempotencyRepo struct {
	mu      sync.Mutex // Full mutex (not RWMutex) — AtomicInsert needs exclusive access
	records map[string]*models.IdempotencyRecord
}

// NewInMemoryRepository creates a new in-memory idempotency repository.
func NewInMemoryRepository() Repository {
	return &inMemoryIdempotencyRepo{
		records: make(map[string]*models.IdempotencyRecord),
	}
}

func (r *inMemoryIdempotencyRepo) AtomicInsert(ctx context.Context, record *models.IdempotencyRecord) (*models.IdempotencyRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Simulate UNIQUE constraint: return existing + ErrKeyExists on collision.
	if existing, exists := r.records[record.Key]; exists {
		copied := *existing
		return &copied, ErrKeyExists
	}

	record.CreatedAt = time.Now().UTC()
	stored := *record
	r.records[record.Key] = &stored
	return nil, nil
}

func (r *inMemoryIdempotencyRepo) FindByKey(ctx context.Context, key string) (*models.IdempotencyRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, exists := r.records[key]
	if !exists {
		return nil, fmt.Errorf("idempotency key not found: %s", key)
	}

	copied := *rec
	return &copied, nil
}

func (r *inMemoryIdempotencyRepo) UpdateResponse(ctx context.Context, key string, response []byte, statusCode int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, exists := r.records[key]
	if !exists {
		return fmt.Errorf("idempotency key not found: %s", key)
	}

	rec.Response = make([]byte, len(response))
	copy(rec.Response, response)
	rec.StatusCode = statusCode
	rec.Status = models.IdempotencyComplete
	return nil
}
