package workerwire

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/toolschema"
)

const receiptHeader = "Vmcp-Receipt"

// Backend prepares code outside the invocation path. Close must cancel and
// drain in-flight calls before returning the publication's resources.
type Backend interface {
	Open(context.Context, Spec, []byte) (Publication, error)
}
type Publication interface {
	Run(context.Context, json.RawMessage, Batch) (json.RawMessage, error)
	Close() error
}
type loaded struct {
	spec    Spec
	receipt string
	pub     Publication
	expires time.Time
	timer   *time.Timer
}
type service struct {
	backend   Backend
	preparing chan struct{}
	streams   chan struct{}
	mu        sync.RWMutex
	entries   map[string]*loaded
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.ProtoMajor != 2 || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.Method != "POST" || r.URL.RawQuery != "" {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == prefix+"status" {
		s.status(w)
		return
	}
	key := r.Header.Get(keyHeader)
	if !validID(key) {
		w.WriteHeader(400)
		return
	}
	w.Header().Set(keyHeader, key)
	ctl := http.NewResponseController(w)
	deadline := time.Now().Add(maxDuration)
	if ctl.SetReadDeadline(deadline) != nil || ctl.SetWriteDeadline(deadline) != nil {
		w.WriteHeader(500)
		return
	}
	if r.URL.Path == prefix+"prepare" {
		s.prepare(w, r, key)
		return
	}
	s.mu.RLock()
	entry := s.entries[key]
	expired := entry == nil || !time.Now().Before(entry.expires)
	s.mu.RUnlock()
	if expired || entry.receipt != r.Header.Get(receiptHeader) {
		w.WriteHeader(409)
		return
	}
	w.Header().Set(receiptHeader, entry.receipt)
	switch r.URL.Path {
	case prefix + "renew":
		if !s.renew(key, entry) {
			w.WriteHeader(409)
			return
		}
		w.WriteHeader(204)
	case prefix + "release":
		s.mu.Lock()
		if s.entries[key] != entry {
			s.mu.Unlock()
			w.WriteHeader(409)
			return
		}
		entry.timer.Stop()
		delete(s.entries, key)
		s.mu.Unlock()
		if entry.pub.Close() != nil {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(204)
	case prefix + "invoke":
		select {
		case s.streams <- struct{}{}:
			defer func() { <-s.streams }()
		default:
			w.WriteHeader(429)
			return
		}
		serveCall(w, r, entry, ctl)
	default:
		w.WriteHeader(404)
	}
}

func (s *service) prepare(w http.ResponseWriter, r *http.Request, key string) {
	select {
	case s.preparing <- struct{}{}:
		defer func() { <-s.preparing }()
	default:
		w.WriteHeader(429)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), maxDuration)
	defer cancel()
	var n uint32
	if binary.Read(r.Body, binary.BigEndian, &n) != nil || n == 0 || n > maxMetadata {
		w.WriteHeader(400)
		return
	}
	meta := make([]byte, n)
	var spec Spec
	if _, err := io.ReadFull(r.Body, meta); err != nil || !toolschema.UnambiguousJSON(meta) || strict(meta, &spec) != nil || spec.Key != key || !validID(spec.Digest) {
		w.WriteHeader(400)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxPackage+1))
	if err != nil || len(raw) == 0 || len(raw) > maxPackage || Digest(raw) != spec.Digest {
		w.WriteHeader(400)
		return
	}
	s.mu.RLock()
	entry := s.entries[key]
	s.mu.RUnlock()
	if entry != nil {
		if !reflect.DeepEqual(entry.spec, spec) || !s.renew(key, entry) {
			w.WriteHeader(409)
			return
		}
	} else {
		pub, err := s.backend.Open(ctx, spec, raw)
		if errors.Is(err, ErrBusy) {
			if errors.Is(err, ErrMemory) {
				w.Header().Set("Vmcp-Capacity", "memory")
			}
			w.WriteHeader(429)
			return
		}
		if err != nil {
			w.WriteHeader(422)
			return
		}
		if ctx.Err() != nil {
			_ = pub.Close()
			w.WriteHeader(408)
			return
		}
		entry = &loaded{spec: spec, receipt: randomID(), pub: pub}
		s.mu.Lock()
		if s.entries == nil {
			s.entries = map[string]*loaded{}
		}
		s.entries[key] = entry
		entry.expires = time.Now().Add(leaseDuration)
		entry.timer = time.AfterFunc(leaseDuration, func() { s.expire(key, entry) })
		s.mu.Unlock()
	}
	w.Header().Set(receiptHeader, entry.receipt)
	w.WriteHeader(204)
}

// An abandoned gateway cannot pin worker memory indefinitely. A timer may
// race renewal or replacement, so check identity and expiry under the lock.
const leaseDuration = 90 * time.Second

func (s *service) renew(key string, e *loaded) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[key] != e || !time.Now().Before(e.expires) {
		return false
	}
	e.expires = time.Now().Add(leaseDuration)
	return true
}
func (s *service) expire(key string, e *loaded) {
	s.mu.Lock()
	if s.entries[key] != e {
		s.mu.Unlock()
		return
	}
	if remaining := time.Until(e.expires); remaining > 0 {
		e.timer.Reset(remaining)
		s.mu.Unlock()
		return
	}
	delete(s.entries, key)
	s.mu.Unlock()
	_ = e.pub.Close()
}

func serveCall(w http.ResponseWriter, r *http.Request, e *loaded, ctl *http.ResponseController) {
	id := r.Header.Get(callHeader)
	ms, err := strconv.Atoi(r.Header.Get(timeoutHeader))
	limits := e.spec.Settings
	if !validID(id) || err != nil || ms < 1 || ms > limits.TimeoutMS || ms > 60000 {
		w.WriteHeader(400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(ms)*time.Millisecond)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if ctl.SetReadDeadline(deadline) != nil || ctl.SetWriteDeadline(deadline) != nil {
		w.WriteHeader(500)
		return
	}
	first, err := readFrame(r.Body)
	b := budget{limits.Bytes, limits.Calls}
	if err != nil || first.kind != start || first.seq != 0 || !b.take(first.data) {
		w.WriteHeader(400)
		return
	}
	w.Header().Set(callHeader, id)
	w.Header().Set("Content-Type", "application/octet-stream")
	seq := uint32(0)
	// The reactor issues batches serially. Parallel work stays at the gateway.
	batch := func(step context.Context, calls []Call) ([]json.RawMessage, error) {
		if step.Err() != nil || ctx.Err() != nil || len(calls) == 0 || len(calls) > b.calls {
			return nil, ErrRejected
		}
		b.calls -= len(calls)
		raw, err := json.Marshal(calls)
		if err != nil || !b.take(raw) {
			return nil, ErrRejected
		}
		seq++
		// Publication retirement must also interrupt a blocked stream read.
		body := r.Body
		stop := context.AfterFunc(step, func() { _ = body.Close() })
		defer stop()
		if writeFrame(w, frame{steps, seq, raw}) != nil || ctl.Flush() != nil {
			return nil, ErrUnavailable
		}
		f, err := readFrame(r.Body)
		var results []json.RawMessage
		if err != nil || f.kind != answers || f.seq != seq || !b.take(f.data) || strict(f.data, &results) != nil || len(results) != len(calls) {
			return nil, ErrProtocol
		}
		return results, nil
	}
	result, err := e.pub.Run(ctx, first.data, batch)
	if err != nil || ctx.Err() != nil || !b.take(result) {
		if seq == 0 {
			if errors.Is(err, ErrBusy) {
				w.WriteHeader(429)
			} else {
				w.WriteHeader(422)
			}
		}
		return // EOF without a terminal frame is always a failure.
	}
	_ = writeFrame(w, frame{finish, seq + 1, result})
}
