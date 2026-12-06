package contract

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/tetratelabs/wazero/api"
)

// Exchange belongs to a single invocation, including reactor initialization.
type Exchange struct {
	Input            json.RawMessage
	Limit, BytesUsed int
	Batch            func(context.Context, []Call) ([]json.RawMessage, error)
	output           json.RawMessage
	started          bool
	err              error
}
type key struct{}

func (s *Exchange) Bind(ctx context.Context) context.Context { return context.WithValue(ctx, key{}, s) }
func (s *Exchange) Execute(ctx context.Context, run api.Function) (json.RawMessage, error) {
	_, err := run.Call(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.err != nil {
		return nil, s.err
	}
	if err != nil {
		return nil, err
	}
	if s.output == nil {
		return nil, errors.New("missing result")
	}
	return s.output, nil
}

// Only one guest thread enters exchange. Parallel targets never touch guest memory.
func Transfer(ctx context.Context, m api.Module, op, ptr, n, out, capacity uint32) uint32 {
	s := ctx.Value(key{}).(*Exchange)
	if s.err != nil {
		return ^uint32(0)
	}
	result, err := s.handle(ctx, m.Memory(), op, ptr, n, out, capacity)
	if err != nil {
		s.err = err
		return ^uint32(0)
	}
	return result
}
func (s *Exchange) handle(ctx context.Context, mem api.Memory, op, ptr, n, out, capacity uint32) (uint32, error) {
	bad := errors.New("invalid exchange or byte budget exceeded")
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if s.output != nil || n > MaxMessage || capacity > MaxMessage {
		return 0, bad
	}
	b, ok := mem.Read(ptr, n)
	if !ok {
		return 0, bad
	}
	if _, ok = mem.Read(out, capacity); !ok {
		return 0, bad
	}
	s.BytesUsed += len(b)
	if s.BytesUsed > s.Limit {
		return 0, bad
	}
	var reply []byte
	switch {
	case op == 0 && !s.started && n == 0:
		s.started = true
		reply = s.Input
	case op == 1 && s.started:
		var calls []Call
		if err := Decode(b, &calls); err != nil {
			return 0, err
		}
		results, err := s.Batch(ctx, calls)
		if err != nil {
			return 0, err
		}
		reply, err = json.Marshal(results)
		if err != nil {
			return 0, err
		}
	case op == 2 && s.started && json.Valid(b):
		s.output = append([]byte(nil), b...)
		return 0, nil
	default:
		return 0, bad
	}
	s.BytesUsed += len(reply)
	if s.BytesUsed > s.Limit || len(reply) > int(capacity) || !mem.Write(out, reply) {
		return 0, bad
	}
	return uint32(len(reply)), nil
}
