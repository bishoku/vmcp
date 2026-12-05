package virtual

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

type targetLimitError struct {
	status int
	retry  time.Duration
}

func (e *targetLimitError) Error() string {
	if e.status == http.StatusServiceUnavailable {
		return "REST target quota unavailable"
	}
	return "REST target quota exceeded"
}

func (h *Handler) admitTarget(ctx context.Context, tenant, id string, l restapi.Quota) (func(), error) {
	unavailable := &targetLimitError{status: http.StatusServiceUnavailable}
	if !l.Valid() || (l.PerMinute > 0 && h.Limiter == nil) {
		return nil, unavailable
	}

	key := "rest-target:" + strconv.Itoa(len(tenant)) + ":" + tenant + ":" + id
	release := func() {}
	if l.Concurrent > 0 {
		var ok bool
		release, ok = h.acquireBudgets([]string{key}, []int{l.Concurrent})
		if !ok {
			return nil, &targetLimitError{status: http.StatusTooManyRequests}
		}
	}
	if l.PerMinute == 0 {
		return release, nil
	}
	allowed, retry, err := ratelimit.AllowRequired(ctx, h.Limiter, key, l.PerMinute)
	if err != nil || !allowed {
		release()
		if err != nil {
			return nil, unavailable
		}
		return nil, &targetLimitError{status: http.StatusTooManyRequests, retry: retry}
	}
	return release, nil
}
