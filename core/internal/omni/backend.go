package omni

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// Backend is a private interface within the same logical gateway resource.
// End-user authorization is always rechecked by the data plane.
type Backend struct {
	URL, Secret string
	Client      *http.Client
}

func NewBackend(raw, secret string) (*Backend, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(secret) < 32 {
		return nil, errors.New("valid data-plane URL and 32-character Omni secret required")
	}
	return &Backend{URL: strings.TrimRight(raw, "/"), Secret: secret, Client: &http.Client{Timeout: 70 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type HTTPError struct{ Status int }
type challengeError struct {
	*HTTPError
	Challenge string
}

func (e *challengeError) Unwrap() error { return e.HTTPError }
func (e *HTTPError) Error() string      { return fmt.Sprintf("gateway request failed (%d)", e.Status) }
func (b *Backend) Request(ctx context.Context, method, path, token, ip, parent string, body any, out any) (requestErr error) {
	ctx, span := otel.Tracer("vmcp/omni").Start(ctx, "gateway request", trace.WithSpanKind(trace.SpanKindClient))
	defer func() {
		if requestErr != nil {
			span.SetStatus(codes.Error, "gateway request failed")
		}
		span.End()
	}()
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	if ticket := auditTicket(ctx); ticket != "" && path == "/internal/omni/invoke" {
		var input map[string]json.RawMessage
		if err := json.Unmarshal(data, &input); err != nil {
			return err
		}
		input["_audit_ticket"], _ = json.Marshal(ticket)
		data, _ = json.Marshal(input)
	}

	r, err := http.NewRequestWithContext(ctx, method, b.URL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	r.Header.Set("X-VMCP-Omni-Secret", b.Secret)
	r.Header.Set("Content-Type", "application/json")

	if token != "" {
		r.Header.Set("Authorization", token)
	}
	if ip != "" {
		r.Header.Set("X-VMCP-Client-IP", ip)
	}
	if parent != "" {
		r.Header.Set("traceparent", parent)
	}
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(r.Header))
	res, err := b.Client.Do(r)
	if err != nil {
		return errors.New("gateway unavailable")
	}
	defer res.Body.Close()
	span.SetAttributes(attribute.Int("http.response.status_code", res.StatusCode))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if res.StatusCode == 401 && strings.Contains(res.Header.Get("WWW-Authenticate"), "insufficient_user_authentication") {
			return &challengeError{&HTTPError{401}, res.Header.Get("WWW-Authenticate")}
		}
		return &HTTPError{res.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(out)
}
