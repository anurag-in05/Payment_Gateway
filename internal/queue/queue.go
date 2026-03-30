package queue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// JobQueue is the interface that Queue satisfies — allows faking in unit tests.
type JobQueue interface {
	Enqueue(ctx context.Context, paymentID string) error
}

// jobsKey is the Redis list used as the payment job queue.
const jobsKey = "queue:payments"

// Queue is a Redis-backed FIFO job queue.
// Producers call Enqueue; workers call Dequeue (blocking).
type Queue struct {
	client *redis.Client
}

// NewQueue creates a Queue backed by the provided Redis client.
func NewQueue(client *redis.Client) *Queue {
	return &Queue{client: client}
}

// Enqueue pushes a paymentID onto the head of the Redis list (LPUSH).
// Workers pop from the tail (BRPOP), giving FIFO order.
func (q *Queue) Enqueue(ctx context.Context, paymentID string) error {
	if err := q.client.LPush(ctx, jobsKey, paymentID).Err(); err != nil {
		return fmt.Errorf("enqueue payment %s: %w", paymentID, err)
	}
	return nil
}

// Dequeue blocks up to timeout waiting for a job (BRPOP).
// Returns ("", nil) when timeout expires with no job — callers should just loop.
// Returns ("", ctx.Err()) when the context is cancelled.
func (q *Queue) Dequeue(ctx context.Context, timeout time.Duration) (string, error) {
	result, err := q.client.BRPop(ctx, timeout, jobsKey).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", nil // normal timeout, no job available
		}
		return "", fmt.Errorf("dequeue: %w", err)
	}
	// BRPop returns [key, value]; we want value at index 1.
	return result[1], nil
}

// Len returns the current number of jobs waiting in the queue.
// Used for health checks and metrics.
func (q *Queue) Len(ctx context.Context) (int64, error) {
	n, err := q.client.LLen(ctx, jobsKey).Result()
	if err != nil {
		return 0, fmt.Errorf("queue length: %w", err)
	}
	return n, nil
}
