package workerwire

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Client struct {
	base            string
	http            *http.Client
	calls, renewals counters
	recheck         chan struct{}
}
type Remote struct {
	client                *Client
	life                  context.Context
	retire                context.CancelFunc
	key, receipt          string
	calls, bytes, timeout int
}

func NewClient(address string, id Identity) (*Client, error) {
	host, port, err := net.SplitHostPort(address)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || portErr != nil || number == 0 || strings.ContainsAny(host, "/@?#") {
		return nil, ErrUnavailable
	}
	cfg, err := id.config(false)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{TLSClientConfig: cfg, Protocols: h2(), HTTP2: linkTimeouts(), TLSHandshakeTimeout: 5 * time.Second, IdleConnTimeout: 90 * time.Second, MaxResponseHeaderBytes: 8192, DisableCompression: true}
	return &Client{recheck: make(chan struct{}, 1), base: "https://" + address, http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) send(ctx context.Context, method, key, receipt, id string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+prefix+method, body)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set(keyHeader, key)
	req.Header.Set("Content-Type", "application/octet-stream")
	if receipt != "" {
		req.Header.Set(receiptHeader, receipt)
	}
	if id != "" {
		deadline, _ := ctx.Deadline()
		req.Header.Set(timeoutHeader, strconv.FormatInt(max(1, time.Until(deadline).Milliseconds()), 10))
		req.Header.Set(callHeader, id)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, transportFailure(ctx, err)
	}
	if res.StatusCode != 200 && req.Body != nil {
		_ = req.Body.Close()
	}
	if res.StatusCode == 409 && receipt != "" {
		res.Body.Close()
		return nil, ErrReceipt
	}
	if res.StatusCode == 429 {
		if res.Header.Get("Vmcp-Capacity") == "memory" {
			res.Body.Close()
			return nil, ErrMemory
		}
		res.Body.Close()
		return nil, ErrBusy
	}
	if res.StatusCode == 422 {
		res.Body.Close()
		return nil, ErrRejected
	}
	want := 204
	if id != "" {
		want = 200
	}
	if res.ProtoMajor != 2 || res.StatusCode != want || res.Header.Get(keyHeader) != key || res.Header.Get(callHeader) != id || !validID(res.Header.Get(receiptHeader)) || receipt != "" && res.Header.Get(receiptHeader) != receipt {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		res.Body.Close()
		return nil, ErrUnavailable
	}
	return res, nil
}

// Prepare is the only operation that transfers artifact bytes. The returned
// receipt cannot invoke a replacement publication, even after worker restart.
func (c *Client) Prepare(ctx context.Context, s Spec, raw []byte) (*Remote, error) {
	if !validID(s.Key) || len(raw) == 0 || len(raw) > maxPackage || Digest(raw) != s.Digest {
		return nil, ErrProtocol
	}
	meta, err := json.Marshal(s)
	if err != nil || len(meta) > maxMetadata {
		return nil, ErrProtocol
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(meta)))
	ctx, cancel := context.WithTimeout(ctx, maxDuration)
	defer cancel()
	res, err := c.send(ctx, "prepare", s.Key, "", "", io.MultiReader(bytes.NewReader(size[:]), bytes.NewReader(meta), bytes.NewReader(raw)))
	if err != nil {
		return nil, err
	}
	res.Body.Close()
	r := &Remote{client: c, key: s.Key, receipt: res.Header.Get(receiptHeader), calls: s.Settings.Calls, bytes: s.Settings.Bytes, timeout: s.Settings.TimeoutMS}
	return r.fresh(), nil
}

// Recheck coalesces transport failures. Only background renewal decides
// whether to withdraw a publication. Never replay a failed invocation.
func (c *Client) Recheck() <-chan struct{} { return c.recheck }

// Retire permanently disables this local handle, including blocked callbacks.
// The opaque receipt can still be checked or released over the control channel.
func (r *Remote) Retire() { r.retire() }
func (r Remote) fresh() *Remote {
	r.life, r.retire = context.WithCancel(context.Background())
	return &r
}
func (r *Remote) Recover(ctx context.Context) (*Remote, error) {
	if err := r.Renew(ctx); err != nil {
		return nil, err
	}
	return r.fresh(), nil
}

func (r *Remote) Renew(ctx context.Context) error {
	start := time.Now()
	err := r.control(ctx, "renew")
	r.client.renewals.record(start, err)
	return err
}
func (r *Remote) Release(ctx context.Context) error { return r.control(ctx, "release") }
func (r *Remote) control(ctx context.Context, method string) error {
	ctx, cancel := context.WithTimeout(ctx, maxDuration)
	defer cancel()
	res, err := r.client.send(ctx, method, r.key, r.receipt, "", nil)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// Keep reading while the gateway is inside a REST callback. A dropped worker
// cancels that callback. Unsolicited frames cannot queue a second dispatch.
func receive(ctx context.Context, cancel context.CancelCauseFunc, body io.Reader, waiting *atomic.Bool) <-chan frame {
	ch := make(chan frame)
	go func() {
		defer close(ch)
		for seq := uint32(1); ; seq++ {
			f, err := readFrame(body)
			if err != nil && !errors.Is(err, ErrProtocol) && !errors.Is(err, io.EOF) {
				cancel(ErrUnavailable)
				return
			}
			if err != nil || f.seq != seq || !waiting.CompareAndSwap(true, false) {
				cancel(ErrProtocol)
				return
			}
			switch f.kind {
			case finish:
				var extra [1]byte
				n, err := io.ReadFull(body, extra[:])
				if n == 0 && err != io.EOF {
					cancel(ErrUnavailable)
					return
				}
				if n != 0 {
					cancel(ErrProtocol)
					return
				}
			case steps:
			default:
				cancel(ErrProtocol)
				return
			}
			select {
			case ch <- f:
			case <-ctx.Done():
				return
			}
			if f.kind == finish {
				return
			}
		}
	}()
	return ch
}

func (r *Remote) Invoke(parent context.Context, input json.RawMessage, batch Batch) (result json.RawMessage, failure error) {
	began := time.Now()
	defer func() {
		r.client.calls.record(began, failure)
		if errors.Is(failure, ErrUnavailable) && r.life.Err() == nil {
			select {
			case r.client.recheck <- struct{}{}:
			default:
			}
		}
	}()
	if r.life.Err() != nil {
		return nil, ErrUnavailable
	}
	b := budget{r.bytes, r.calls}
	if batch == nil || !b.take(input) {
		return nil, ErrProtocol
	}
	deadline, stop := context.WithTimeout(parent, time.Duration(r.timeout)*time.Millisecond)
	defer stop()
	ctx, cancel := context.WithCancelCause(deadline)
	defer cancel(nil)
	detach := context.AfterFunc(r.life, func() { cancel(ErrUnavailable) })
	defer detach()
	if r.life.Err() != nil {
		return nil, ErrUnavailable
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	unblock := context.AfterFunc(ctx, func() { _ = reader.CloseWithError(context.Cause(ctx)) })
	defer unblock()
	var first bytes.Buffer
	if err := writeFrame(&first, frame{start, 0, input}); err != nil {
		return nil, err
	}
	res, err := r.client.send(ctx, "invoke", r.key, r.receipt, randomID(), struct {
		io.Reader
		io.Closer
	}{io.MultiReader(&first, reader), reader})
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		return nil, err
	}
	// HTTP/2 response Close waits for the request writer. End the pipe first,
	// including when a gateway callback rejects a step.
	defer func() { cancel(nil); _ = writer.Close(); _ = res.Body.Close() }()
	var waiting atomic.Bool
	waiting.Store(true)
	for f := range receive(ctx, cancel, res.Body, &waiting) {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if f.kind == finish {
			if !b.take(f.data) {
				return nil, ErrProtocol
			}
			return f.data, nil
		}
		calls, err := b.batch(f.data)
		if err != nil {
			return nil, err
		}
		results, err := batch(ctx, calls)
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(results)
		if err != nil || len(results) != len(calls) || !b.take(raw) {
			return nil, ErrProtocol
		}
		waiting.Store(true)
		if writeFrame(writer, frame{answers, f.seq, raw}) != nil {
			if cause := context.Cause(ctx); cause != nil {
				return nil, cause
			}
			return nil, ErrUnavailable
		}
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	return nil, ErrProtocol
}
