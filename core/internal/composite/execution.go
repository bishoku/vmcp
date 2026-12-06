package composite

import (
	"context"
	"encoding/json"
	"errors"
)

var (
	ErrUnavailable = errors.New("composite runtime unavailable")
	ErrBusy        = errors.New("composite runtime at capacity")
	ErrRejected    = errors.New("composite invocation rejected")
)

type Call struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}
type Batch func(context.Context, []Call) ([]json.RawMessage, error)

// Invoker implementations are stable pointers for a continuous publication.
// Dispatch compares identity again before releasing results or issuing steps.
type Invoker interface {
	Invoke(context.Context, json.RawMessage, Batch) (json.RawMessage, error)
}
