package lock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// DefaultTTL is how long a lock lives before Redis auto-expires it.
	// Long enough for normal payment processing, short enough to self-heal
	// if the holder crashes before calling Release.
	DefaultTTL = 30 * time.Second

	// keyPrefix namespaces all lock keys in Redis.
	keyPrefix = "lock:payment:"
)

// ErrLockNotAcquired is returned when another process already holds the lock.
var ErrLockNotAcquired = errors.New("lock not acquired: already held by another process")

// Lock is the interface that Locker satisfies — allows faking in unit tests.
type Lock interface {
	Acquire(ctx context.Context, paymentID string) error
	Release(ctx context.Context, paymentID string) error
}

// Locker manages distributed locks backed by Redis SET NX.
type Locker struct {
	client *redis.Client
	ttl    time.Duration
}

// NewLocker creates a Locker using the provided Redis client.
// Pass a custom ttl to override DefaultTTL (0 → DefaultTTL).
func NewLocker(client *redis.Client, ttl time.Duration) *Locker {
	if ttl == 0 {
		ttl = DefaultTTL
	}
	return &Locker{client: client, ttl: ttl}
}

// Acquire attempts to claim the lock for the given paymentID.
// Uses SET NX EX — atomic "set if not exists with expiry".
// Returns ErrLockNotAcquired (not an error worth retrying) if another holder exists.
// Returns a wrapped error for Redis connectivity problems.
func (l *Locker) Acquire(ctx context.Context, paymentID string) error {
	key := keyPrefix + paymentID

	// SET key value NX EX ttl — returns true only when the key was newly set.
	ok, err := l.client.SetNX(ctx, key, "1", l.ttl).Result()
	if err != nil {
		return fmt.Errorf("redis SetNX: %w", err)
	}
	if !ok {
		return ErrLockNotAcquired
	}
	return nil
}

// Release deletes the lock key so the next worker can claim it.
// Safe to call even if the key has already expired — Redis DEL is idempotent.
func (l *Locker) Release(ctx context.Context, paymentID string) error {
	key := keyPrefix + paymentID
	if err := l.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("redis Del: %w", err)
	}
	return nil
}

// IsLocked reports whether a lock currently exists for the given paymentID.
// Useful for health checks and debugging; not a substitute for Acquire.
func (l *Locker) IsLocked(ctx context.Context, paymentID string) (bool, error) {
	key := keyPrefix + paymentID
	n, err := l.client.Exists(ctx, key).Result()
	if err != nil {
		return false, fmt.Errorf("redis Exists: %w", err)
	}
	return n > 0, nil
}
