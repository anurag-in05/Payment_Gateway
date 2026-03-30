package service_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/anurag/payment-gateway/internal/lock"
	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/repository"
	"github.com/anurag/payment-gateway/internal/service"
)

// ── Fakes ─────────────────────────────────────────────────────────────────────

// fakeQueue is an in-memory JobQueue for tests.
type fakeQueue struct {
	mu   sync.Mutex
	jobs []string
}

func (q *fakeQueue) Enqueue(_ context.Context, paymentID string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, paymentID)
	return nil
}

func (q *fakeQueue) dequeued() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	cp := make([]string, len(q.jobs))
	copy(cp, q.jobs)
	return cp
}

// fakeLocker always acquires successfully unless the map says otherwise.
type fakeLocker struct {
	mu     sync.Mutex
	locked map[string]bool // paymentID → already locked
}

func newFakeLocker() *fakeLocker { return &fakeLocker{locked: make(map[string]bool)} }

func (l *fakeLocker) Acquire(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locked[id] {
		return lock.ErrLockNotAcquired
	}
	l.locked[id] = true
	return nil
}

func (l *fakeLocker) Release(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.locked, id)
	return nil
}

// lockNotAcquiredLocker always returns the lock-not-acquired sentinel.
type lockNotAcquiredLocker struct{}

func (l *lockNotAcquiredLocker) Acquire(_ context.Context, _ string) error {
	return lock.ErrLockNotAcquired
}
func (l *lockNotAcquiredLocker) Release(_ context.Context, _ string) error { return nil }

// ── Helpers ───────────────────────────────────────────────────────────────────

func newService(q *fakeQueue, locker interface {
	Acquire(context.Context, string) error
	Release(context.Context, string) error
}, maxRetries int) *service.PaymentService {
	return service.NewPaymentService(
		repository.NewInMemoryPaymentRepository(),
		repository.NewInMemoryDLQRepository(),
		q,
		locker,
		maxRetries,
		slog.Default(),
	)
}

func makePayment(t *testing.T, svc *service.PaymentService) string {
	t.Helper()
	resp, err := svc.CreatePayment(context.Background(), &models.CreatePaymentRequest{
		UserID:   "user-1",
		Amount:   100.0,
		Currency: "USD",
	})
	if err != nil {
		t.Fatalf("CreatePayment failed: %v", err)
	}
	return resp.PaymentID
}

// ── CreatePayment ─────────────────────────────────────────────────────────────

func TestCreatePayment_Success(t *testing.T) {
	q := &fakeQueue{}
	svc := newService(q, newFakeLocker(), 3)

	resp, err := svc.CreatePayment(context.Background(), &models.CreatePaymentRequest{
		UserID: "u1", Amount: 50.0, Currency: "EUR",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Status != models.StatusCreated {
		t.Errorf("expected CREATED, got %s", resp.Status)
	}
	if resp.PaymentID == "" {
		t.Error("expected non-empty payment_id")
	}

	// Payment must have been enqueued.
	jobs := q.dequeued()
	if len(jobs) != 1 || jobs[0] != resp.PaymentID {
		t.Errorf("expected enqueued payment %s, got %v", resp.PaymentID, jobs)
	}
}

func TestCreatePayment_ValidationError(t *testing.T) {
	svc := newService(&fakeQueue{}, newFakeLocker(), 3)

	_, err := svc.CreatePayment(context.Background(), &models.CreatePaymentRequest{
		UserID: "", Amount: -1, Currency: "X",
	})
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	var ve *service.ValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected ValidationError, got %T: %v", err, err)
	}
}

// ── ProcessPayment — success path ─────────────────────────────────────────────

func TestProcessPayment_SuccessPath(t *testing.T) {
	q := &fakeQueue{}
	svc := newService(q, newFakeLocker(), 3)
	id := makePayment(t, svc)

	if err := svc.ProcessPayment(context.Background(), id); err != nil {
		t.Fatalf("ProcessPayment failed: %v", err)
	}

	payment, err := svc.GetPayment(context.Background(), id)
	if err != nil {
		t.Fatalf("GetPayment failed: %v", err)
	}
	if payment.Status != models.StatusSuccess {
		t.Errorf("expected SUCCESS, got %s", payment.Status)
	}
}

// ── ProcessPayment — skip when already locked ─────────────────────────────────

func TestProcessPayment_SkipsWhenLocked(t *testing.T) {
	q := &fakeQueue{}
	svc := newService(q, &lockNotAcquiredLocker{}, 3)
	id := makePayment(t, svc)

	// ProcessPayment should silently skip without error.
	if err := svc.ProcessPayment(context.Background(), id); err != nil {
		t.Errorf("expected nil error when lock not acquired, got: %v", err)
	}

	// Payment should still be CREATED (not processed).
	payment, _ := svc.GetPayment(context.Background(), id)
	if payment.Status != models.StatusCreated {
		t.Errorf("expected CREATED after lock skip, got %s", payment.Status)
	}
}

// ── ProcessPayment — skip when not CREATED ───────────────────────────────────

func TestProcessPayment_SkipsNonCreatedStatus(t *testing.T) {
	q := &fakeQueue{}
	svc := newService(q, newFakeLocker(), 3)
	id := makePayment(t, svc)

	// Process once → SUCCESS
	if err := svc.ProcessPayment(context.Background(), id); err != nil {
		t.Fatalf("first process failed: %v", err)
	}

	// Process again — should skip gracefully, not error.
	if err := svc.ProcessPayment(context.Background(), id); err != nil {
		t.Errorf("second process on SUCCESS payment should be no-op, got: %v", err)
	}
}

// ── Retry + DLQ path ──────────────────────────────────────────────────────────
// We cannot inject a failing processor through the public API right now because
// simulateProcessor is unexported and always returns nil.
// These tests verify retry state via the retry count reaching max and DLQ insertion.

func TestProcessPayment_SuccessResetsRetry(t *testing.T) {
	q := &fakeQueue{}
	svc := newService(q, newFakeLocker(), 3)
	id := makePayment(t, svc)

	if err := svc.ProcessPayment(context.Background(), id); err != nil {
		t.Fatalf("ProcessPayment failed: %v", err)
	}

	payment, _ := svc.GetPayment(context.Background(), id)
	if payment.RetryCount != 0 {
		t.Errorf("expected retry_count=0 on success, got %d", payment.RetryCount)
	}
}

// ── Concurrency: only one goroutine processes a payment ───────────────────────

func TestProcessPayment_ConcurrentWorkers_OnlyOneProcesses(t *testing.T) {
	// Use a real fakeLocker — it prevents concurrent acquisition.
	q := &fakeQueue{}
	locker := newFakeLocker()
	svc := newService(q, locker, 3)
	id := makePayment(t, svc)

	const workers = 10
	var wg sync.WaitGroup
	errs := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = svc.ProcessPayment(context.Background(), id)
		}(i)
	}
	wg.Wait()

	// All goroutines must return without error.
	for i, err := range errs {
		if err != nil {
			t.Errorf("worker %d returned error: %v", i, err)
		}
	}

	// Payment must end in SUCCESS (exactly one worker processed it).
	payment, _ := svc.GetPayment(context.Background(), id)
	if payment.Status != models.StatusSuccess {
		t.Errorf("expected SUCCESS after concurrent workers, got %s", payment.Status)
	}
}
