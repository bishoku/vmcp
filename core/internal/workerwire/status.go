package workerwire

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// PublicationLimit is the shared pilot ceiling used for placement and admission.
const PublicationLimit = 2

// Capacity is a process sample, independent of any publication or caller.
// Keep it available while another stream is compiling or waiting for a slot.
type Capacity struct {
	Publications     int  `json:"publications"`
	PublicationLimit int  `json:"publicationLimit"`
	Modules          int  `json:"compiledModules"`
	ReservedMiB      int  `json:"reservedMiB"`
	MemoryMiB        int  `json:"memoryLimitMiB"`
	Active           int  `json:"active"`
	ActiveLimit      int  `json:"activeLimit"`
	Waiting          int  `json:"waiting"`
	WaitingLimit     int  `json:"waitingLimit"`
	Preparing        bool `json:"preparing"`
	// These counts belong to this worker process and reset independently of the gateway.
	InitFailures      uint64 `json:"initFailures"`
	ExecutionFailures uint64 `json:"executionFailures"`
	OutputFailures    uint64 `json:"outputFailures"`
}

func (s *service) status(w http.ResponseWriter) {
	source, ok := s.backend.(interface{ Capacity() Capacity })
	if !ok {
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	sample := source.Capacity()
	sample.Preparing = len(s.preparing) > 0
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sample)
}

func (c *Client) Capacity(ctx context.Context) (Capacity, error) {
	var zero, sample Capacity
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+prefix+"status", nil)
	if err != nil {
		return zero, ErrUnavailable
	}
	res, err := c.http.Do(req)
	if err != nil {
		return zero, transportFailure(ctx, err)
	}
	defer res.Body.Close()
	if res.ProtoMajor != 2 || res.StatusCode != 200 {
		return zero, ErrProtocol
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxMetadata+1))
	if err != nil {
		return zero, transportFailure(ctx, err)
	}
	if len(raw) > maxMetadata || strict(raw, &sample) != nil || !sample.valid() {
		return zero, ErrProtocol
	}
	return sample, nil
}
func (s Capacity) valid() bool {
	return s.PublicationLimit > 0 && s.Publications >= 0 && s.Publications <= s.PublicationLimit && s.Modules >= 0 && s.Modules <= s.Publications &&
		s.MemoryMiB > 0 && s.ReservedMiB >= 0 && s.ReservedMiB <= s.MemoryMiB && s.ActiveLimit > 0 && s.Active >= 0 && s.Active <= s.ActiveLimit &&
		s.WaitingLimit >= 0 && s.Waiting >= 0 && s.Waiting <= s.WaitingLimit
}

// Wrap availability errors so the gateway still returns its normal 503.
var (
	ErrIdentity = errors.Join(ErrUnavailable, errors.New("worker TLS identity"))
	ErrReceipt  = errors.Join(ErrUnavailable, errors.New("worker receipt lost"))
	ErrMemory   = errors.Join(ErrBusy, errors.New("worker memory capacity"))
)

func transportFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var verification *tls.CertificateVerificationError
	var alert tls.AlertError
	if errors.As(err, &verification) || errors.As(err, &alert) || errors.Is(err, ErrIdentity) {
		return ErrIdentity
	}
	return ErrUnavailable
}

// Only fixed outcome names enter logs, readiness and metric names. A callback
// error may contain upstream details and is deliberately grouped.
var outcomes = [...]struct {
	name string
	err  error
}{
	{"ok", nil}, {"timeout", context.DeadlineExceeded}, {"canceled", context.Canceled},
	// Match specific wrapped errors before their general availability classes.
	{"tls", ErrIdentity}, {"receipt", ErrReceipt}, {"memory", ErrMemory},
	{"busy", ErrBusy}, {"unavailable", ErrUnavailable}, {"rejected", ErrRejected}, {"protocol", ErrProtocol}, {"other", nil},
}

func outcome(err error) int {
	for i, o := range outcomes {
		if errors.Is(err, o.err) {
			return i
		}
	}
	return len(outcomes) - 1
}
func Reason(err error) string { return outcomes[outcome(err)].name }

type counters struct {
	counts  [len(outcomes)]atomic.Uint64
	elapsed atomic.Uint64
}

func (c *counters) record(start time.Time, err error) {
	c.counts[outcome(err)].Add(1)
	c.elapsed.Add(uint64(time.Since(start)))
}
func (c *counters) appendTo(g map[string]float64, prefix string) {
	for i, o := range outcomes {
		g[prefix+o.name+"_total"] = float64(c.counts[i].Load())
	}
	g[prefix+"seconds_total"] = float64(c.elapsed.Load()) / float64(time.Second)
}
func (c *Client) AppendTo(g map[string]float64) {
	c.calls.appendTo(g, "composite_invoke_")
	c.renewals.appendTo(g, "composite_renew_")
}
