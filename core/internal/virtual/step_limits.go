package virtual

import (
	"context"
	"errors"

	"time"
)

type invocationLimits struct {
	Timeout time.Duration
	Bytes   int
}

func (l invocationLimits) valid() bool {
	return l.Timeout > 0 && l.Timeout <= time.Minute && l.Bytes > 0 && l.Bytes <= 16<<20
}

// Bound individual guest messages as well as the aggregate exchange.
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
