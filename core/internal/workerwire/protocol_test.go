package workerwire

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestInvalidStream(t *testing.T) {
	for _, tc := range []struct {
		name    string
		frames  []frame
		waiting bool
	}{
		{"no terminal", nil, true},
		{"skipped sequence", []frame{{finish, 2, []byte("{}")}}, true},
		{"after terminal", []frame{{finish, 1, []byte("{}")}, {steps, 2, []byte("[]")}}, true},
		{"unsolicited", []frame{{steps, 1, []byte("[]")}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			for _, f := range tc.frames {
				if err := writeFrame(&buf, f); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			var waiting atomic.Bool
			waiting.Store(tc.waiting)
			if _, ok := <-receive(ctx, cancel, &buf, &waiting); ok || !errors.Is(context.Cause(ctx), ErrProtocol) {
				t.Fatal("accepted invalid stream")
			}
		})
	}
}
func TestBounds(t *testing.T) {
	if _, err := readFrame(bytes.NewReader([]byte{steps, 0, 0, 0, 1, 255, 255, 255, 255})); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	for _, raw := range []string{`[]`, `[{"name":"a"}]`, `[{"name":"a","args":{},"url":"https://example.org"}]`, `[{"name":"a","args":{}},{"name":"b","args":{}}]`} {
		b := budget{1024, 1}
		if _, err := b.batch([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	b := budget{3, 1}
	if !b.take([]byte("{}")) || b.take([]byte("{}")) {
		t.Fatal("cumulative byte limit")
	}
}

func TestTruncatedStreamCannotReturnPartialResult(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, frame{finish, 1, []byte(`{"ok":true}`)}); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < buf.Len(); n++ {
		ctx, cancel := context.WithCancelCause(t.Context())
		var waiting atomic.Bool
		waiting.Store(true)
		_, ok := <-receive(ctx, cancel, bytes.NewReader(buf.Bytes()[:n]), &waiting)
		cause := context.Cause(ctx)
		cancel(nil)
		if ok || !errors.Is(cause, ErrUnavailable) {
			t.Fatalf("cut at %d: %v", n, cause)
		}
	}
}
