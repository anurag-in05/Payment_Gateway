package replay_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/anurag/payment-gateway/internal/models"
	"github.com/anurag/payment-gateway/internal/replay"
	"github.com/anurag/payment-gateway/internal/repository"
)

// fakeQueue satisfies queue.JobQueue for tests.
type fakeQueue struct{ jobs []string }

func (q *fakeQueue) Enqueue(_ context.Context, id string) error {
	q.jobs = append(q.jobs, id)
	return nil
}

// seedPayment creates a payment with a given status and returns its ID.
func seedPayment(t *testing.T, repo repository.PaymentRepository, status models.PaymentStatus) string {
	t.Helper()
	id := models.NewUUID()
	p := &models.Payment{
		ID:       id,
		UserID:   "u1",
		Amount:   50.0,
		Currency: "USD",
		Status:   models.StatusCreated,
	}
	if err := repo.Create(context.Background(), p); err != nil {
		t.Fatalf("seed Create: %v", err)
	}
	if status != models.StatusCreated {
		if err := repo.UpdateStatus(context.Background(), id, status); err != nil {
			t.Fatalf("seed UpdateStatus: %v", err)
		}
	}
	return id
}

func newReplayService(repo repository.PaymentRepository, q *fakeQueue) *replay.Service {
	return replay.NewService(repo, repository.NewInMemoryDLQRepository(), q, slog.Default())
}

// ── FAILED payment → success ──────────────────────────────────────────────────

func TestReplay_FailedPayment_RequeuesAndResetsRetry(t *testing.T) {
	paymentRepo := repository.NewInMemoryPaymentRepository()
	q := &fakeQueue{}
	svc := newReplayService(paymentRepo, q)

	id := seedPayment(t, paymentRepo, models.StatusFailed)

	// Set a non-zero retry count so we can verify reset.
	paymentRepo.IncrementRetryCount(context.Background(), id)
	paymentRepo.IncrementRetryCount(context.Background(), id)

	if err := svc.Replay(context.Background(), id); err != nil {
		t.Fatalf("Replay failed: %v", err)
	}

	payment, err := paymentRepo.GetByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if payment.Status != models.StatusCreated {
		t.Errorf("expected CREATED after replay, got %s", payment.Status)
	}
	if payment.RetryCount != 0 {
		t.Errorf("expected retry_count=0 after replay, got %d", payment.RetryCount)
	}

	// Must be re-enqueued.
	if len(q.jobs) != 1 || q.jobs[0] != id {
		t.Errorf("expected job %s in queue, got %v", id, q.jobs)
	}
}

// ── Non-FAILED status → ErrNotEligible ───────────────────────────────────────

func TestReplay_NonFailedStatus_ReturnsErrNotEligible(t *testing.T) {
	for _, status := range []models.PaymentStatus{
		models.StatusCreated, models.StatusProcessing, models.StatusSuccess,
	} {
		t.Run(string(status), func(t *testing.T) {
			repo := repository.NewInMemoryPaymentRepository()
			svc := newReplayService(repo, &fakeQueue{})
			id := seedPayment(t, repo, status)

			err := svc.Replay(context.Background(), id)
			if err == nil {
				t.Fatalf("expected ErrNotEligible for status %s, got nil", status)
			}
			if !errors.Is(err, replay.ErrNotEligible) {
				t.Errorf("expected ErrNotEligible, got %T: %v", err, err)
			}
		})
	}
}

// ── Invalid UUID → error ──────────────────────────────────────────────────────

func TestReplay_InvalidUUID_ReturnsError(t *testing.T) {
	repo := repository.NewInMemoryPaymentRepository()
	svc := newReplayService(repo, &fakeQueue{})

	if err := svc.Replay(context.Background(), "not-a-uuid"); err == nil {
		t.Error("expected error for invalid UUID, got nil")
	}
}

// ── Payment not found → error ─────────────────────────────────────────────────

func TestReplay_PaymentNotFound_ReturnsError(t *testing.T) {
	repo := repository.NewInMemoryPaymentRepository()
	svc := newReplayService(repo, &fakeQueue{})

	if err := svc.Replay(context.Background(), models.NewUUID()); err == nil {
		t.Error("expected error for non-existent payment, got nil")
	}
}
