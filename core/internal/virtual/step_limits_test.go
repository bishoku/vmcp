package virtual

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/redis/go-redis/v9"
)

func TestTargetAdmission(t *testing.T) {
	h := &Handler{Limiter: ratelimit.NewLocal()}
	ctx := context.Background()
	limits := composite.Quota{Concurrent: 1, PerMinute: 2}
	release, err := h.admitTarget(ctx, "a", "id", limits)
	if err != nil {
		t.Fatal(err)
	}
	// Concurrent denials must not consume rate tokens or another tenant's slot.
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			free, err := h.admitTarget(ctx, "a", "id", limits)
			if free != nil {
				free()
				t.Error("overcommitted target")
			}
			var limited *stepLimitError
			if !errors.As(err, &limited) || limited.status != http.StatusTooManyRequests || limited.retry != 0 {
				t.Errorf("unexpected denial %v", err)
			}
		})
	}
	wg.Wait()
	other, err := h.admitTarget(ctx, "b", "id", limits)
	if err != nil {
		t.Fatal(err)
	}
	other()
	release()
	release()
	again, err := h.admitTarget(ctx, "a", "id", limits)
	if err != nil {
		t.Fatal(err)
	}
	again()
	_, err = h.admitTarget(ctx, "a", "id", limits)
	var limited *stepLimitError
	if !errors.As(err, &limited) || limited.retry <= 0 || len(h.budgets) != 0 {
		t.Fatalf("rate denial %v, leaked slots %v", err, h.budgets)
	}
}

type unavailableQuota struct{}

func (unavailableQuota) Allow(context.Context, string, int) (bool, time.Duration, error) {
	return false, 0, errors.New("offline")
}

func TestTargetRejectsSharedQuotaFailure(t *testing.T) {
	f := &ratelimit.FailOpen{Primary: unavailableQuota{}, Fallback: ratelimit.NewLocal()}
	h := &Handler{Limiter: f}
	_, err := h.admitTarget(context.Background(), "tenant", "id", composite.Quota{Concurrent: 1, PerMinute: 1})
	var limited *stepLimitError
	if !errors.As(err, &limited) || limited.status != http.StatusServiceUnavailable || len(h.budgets) != 0 || !f.Degraded.Load() {
		t.Fatalf("shared quota failure %v", err)
	}
	if ok, _, err := f.Allow(context.Background(), "ordinary", 1); !ok || err != nil {
		t.Fatal("ordinary limiter lost its configured fallback")
	}
}

func TestMessageBudget(t *testing.T) {
	b := messageBudget(300 << 10)
	if b.take(t.Context(), 256<<10+1) == nil || b.take(t.Context(), 256<<10) != nil || b.take(t.Context(), 44<<10) != nil || b.take(t.Context(), 1) == nil {
		t.Fatal("message or aggregate boundary")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(b.take(ctx, 0), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}

func TestSharedTargetQuota(t *testing.T) {
	url := os.Getenv("VMCP_TEST_REDIS_URL")
	if url == "" {
		if os.Getenv("VMCP_REQUIRE_INTEGRATION") == "1" {
			t.Fatal("missing Redis URL")
		}
		t.Skip("set VMCP_TEST_REDIS_URL")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "vmcp:test:step:" + time.Now().Format("150405.000000000") + ":"
	node := func() *Handler {
		client := redis.NewClient(opt)
		t.Cleanup(func() { client.Close() })
		return &Handler{Limiter: &ratelimit.FailOpen{Primary: &ratelimit.Redis{Client: client, Prefix: prefix, Timeout: time.Second}, Fallback: ratelimit.NewLocal()}}
	}
	a, b := node(), node()
	limits := composite.Quota{Concurrent: 1, PerMinute: 1}
	release, err := a.admitTarget(t.Context(), "tenant", "one", limits)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, err = b.admitTarget(t.Context(), "tenant", "one", limits)
	var limited *stepLimitError
	if !errors.As(err, &limited) || limited.status != http.StatusTooManyRequests || limited.retry <= 0 {
		t.Fatalf("shared target escaped quota: %v", err)
	}
	release, err = b.admitTarget(t.Context(), "tenant", "two", limits)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestQuotaChangeKeepsActiveSlotsAndConsumedTokens(t *testing.T) {
	h := &Handler{Limiter: ratelimit.NewLocal()}
	first, err := h.admitTarget(t.Context(), "tenant", "provider", composite.Quota{Concurrent: 2, PerMinute: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	// A new snapshot has a smaller concurrency cap and a higher refill rate.
	// It must see work admitted under the old policy and cannot mint a fresh bucket.
	next := composite.Quota{Concurrent: 1, PerMinute: 2}
	for _, busy := range []bool{true, false} {
		if !busy {
			first()
		}
		_, err = h.admitTarget(t.Context(), "tenant", "provider", next)
		var limited *stepLimitError
		if !errors.As(err, &limited) || limited.status != http.StatusTooManyRequests || (limited.retry == 0) != busy {
			t.Fatalf("busy=%v denial=%v", busy, err)
		}
	}
}
