package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/anurag/payment-gateway/internal/queue"
	"github.com/anurag/payment-gateway/internal/service"
)

// dequeueTimeout is how long each BRPOP call blocks before looping.
// Kept short so workers notice context cancellation promptly.
const dequeueTimeout = 2 * time.Second

// Pool manages a fixed number of goroutines that consume from the job queue.
type Pool struct {
	count   int
	queue   *queue.Queue
	service *service.PaymentService
	logger  *slog.Logger
}

// NewPool creates a worker Pool.
// count is the number of concurrent goroutines; it should match WORKER_COUNT from config.
func NewPool(count int, q *queue.Queue, svc *service.PaymentService, logger *slog.Logger) *Pool {
	return &Pool{
		count:   count,
		queue:   q,
		service: svc,
		logger:  logger,
	}
}

// Start spawns count goroutines and blocks until all of them exit.
// Call it in a goroutine from main so the HTTP server can start concurrently.
// Cancel ctx to trigger a graceful shutdown — workers finish their current job
// then stop.
func (p *Pool) Start(ctx context.Context) {
	p.logger.Info("starting worker pool", slog.Int("workers", p.count))

	var wg sync.WaitGroup
	for i := range p.count {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			p.runWorker(ctx, id)
		}(i)
	}

	wg.Wait()
	p.logger.Info("worker pool stopped")
}

// runWorker is the main loop for a single worker goroutine.
// It blocks on Dequeue, processes jobs, and exits when ctx is cancelled.
func (p *Pool) runWorker(ctx context.Context, id int) {
	p.logger.Info("worker started", slog.Int("worker_id", id))

	for {
		// Check for shutdown before attempting a blocking dequeue.
		select {
		case <-ctx.Done():
			p.logger.Info("worker shutting down", slog.Int("worker_id", id))
			return
		default:
		}

		paymentID, err := p.queue.Dequeue(ctx, dequeueTimeout)
		if err != nil {
			// Context was cancelled while blocked in BRPOP — clean exit.
			if ctx.Err() != nil {
				p.logger.Info("worker shutting down", slog.Int("worker_id", id))
				return
			}
			p.logger.Error("dequeue error",
				slog.Int("worker_id", id),
				slog.String("error", err.Error()),
			)
			continue
		}

		// Timeout — no job available, loop and check ctx again.
		if paymentID == "" {
			continue
		}

		p.logger.Info("worker picked up job",
			slog.Int("worker_id", id),
			slog.String("payment_id", paymentID),
		)

		// ProcessPayment acquires the Redis lock internally, transitions state,
		// and releases the lock when done.
		if err := p.service.ProcessPayment(ctx, paymentID); err != nil {
			p.logger.Error("process payment failed",
				slog.Int("worker_id", id),
				slog.String("payment_id", paymentID),
				slog.String("error", err.Error()),
			)
		}
	}
}
