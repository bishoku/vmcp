package virtual

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bishoku/vmcp/core/internal/ratelimit"
)

// The snapshot supplies one policy per target across all composite publications.
// These quotas are independent of the already admitted caller and server.
type targetLimits struct{ Concurrent, PerMinute int }
type invocationLimits struct {
	Timeout time.Duration
	Bytes   int
}

func (l targetLimits) valid() bool { return l.Concurrent > 0 && l.PerMinute > 0 }
func (l invocationLimits) valid() bool {
	return l.Timeout > 0 && l.Timeout <= time.Minute && l.Bytes > 0 && l.Bytes <= 16<<20
}

type stepLimitError struct {
	status int
	retry  time.Duration
}

func (e *stepLimitError) Error() string {
	if e.status == http.StatusServiceUnavailable {
		return "dependency quota unavailable"
	}
	return "dependency quota exceeded"
}
func (h *Handler) admitTarget(ctx context.Context, tenant, id string, l targetLimits) (func(), error) {
	unavailable := &stepLimitError{status: http.StatusServiceUnavailable}
	if !l.valid() || h.Limiter == nil {
		return nil, unavailable
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	key := "dependency:" + strconv.Itoa(len(tenant)) + ":" + tenant + ":" + id
	release, ok := h.acquireBudgets([]string{key}, []int{l.Concurrent})
	if !ok {
		return nil, &stepLimitError{status: http.StatusTooManyRequests}
	}
	allowed, retry, err := ratelimit.AllowRequired(ctx, h.Limiter, key, l.PerMinute)
	if err != nil || !allowed {
		release()
		if err != nil {
			return nil, unavailable
		}
		return nil, &stepLimitError{status: http.StatusTooManyRequests, retry: retry}
	}
	return release, nil
}

// C1 admits exactly one call. Bound every guest message and their aggregate.
// The worker enforces its own wire framing and process limits separately.
const maxGuestMessage = 256 << 10

type messageBudget int

func (b *messageBudget) take(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n < 0 || n > maxGuestMessage || n > int(*b) {
		return errors.New("composite message budget exceeded")
	}
	*b -= messageBudget(n)
	return nil
}
