// Package telemetry exports bounded, payload-free operational measurements.
package telemetry

import (
	"context"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var bounds = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60, 90}

type Registry struct {
	operations         map[Operation]*operationSeries
	operationOverflows uint64
	operationsPruned   time.Time
	mu                 sync.Mutex
	started            time.Time
	gaugeMu            sync.RWMutex
	gauges             func() map[string]float64
	handler            http.Handler
	mcpRequests        metric.Int64Counter
	httpActive         metric.Int64UpDownCounter
	httpErrors         metric.Int64Counter
	httpDuration       metric.Float64Histogram
	background         metric.Int64Counter
}

func (r *Registry) SetGauges(read func() map[string]float64) {
	r.gaugeMu.Lock()
	defer r.gaugeMu.Unlock()
	r.gauges = read
}

func route(path string) string {
	switch {
	case strings.HasPrefix(path, "/mcp/"):
		return "mcp"
	case strings.HasPrefix(path, "/internal/omni/"):
		return "internal_omni"
	case strings.HasPrefix(path, "/.well-known/"):
		return "well_known"
	case strings.HasPrefix(path, "/api/"):
		return "api"
	case path == "/healthz" || path == "/readyz":
		return "probe"
	default:
		return "other"
	}
}

type writer struct {
	http.ResponseWriter
	status int
}

func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *writer) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.ResponseWriter.WriteHeader(code)
	}
}
func (w *writer) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}

type requestIDKey struct{}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func (r *Registry) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/metrics" {
			r.ServeHTTP(w, req)
			return
		}
		class := route(req.URL.Path)
		attrs := metric.WithAttributes(attribute.String("route", class))

		start := time.Now()
		ctx := req.Context()
		var span trace.Span
		method := req.Method
		switch method {
		case "GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "HEAD", "TRACE", "CONNECT":
		default:
			method = "_OTHER"
		}
		if class == "probe" {
			// Do not let an inbound parent cause pgx to trace readiness queries.
			ctx = trace.ContextWithSpanContext(ctx, trace.SpanContext{})
			span = trace.SpanFromContext(ctx)
		} else {
			ctx = propagation.TraceContext{}.Extract(ctx, propagation.HeaderCarrier(req.Header))
			ctx, span = otel.Tracer("vmcp/http").Start(ctx, class, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attribute.String("vmcp.route_class", class), attribute.String("http.request.method", method)))
			defer span.End()
		}
		r.httpActive.Add(ctx, 1, attrs)
		id := uuid.NewString()
		ctx = context.WithValue(ctx, requestIDKey{}, id)
		w.Header().Set("X-Request-Id", id)
		span.SetAttributes(attribute.String("vmcp.request_id", id))
		var completion *atomic.Pointer[ToolCompletion]
		if class == "mcp" && method == "POST" {
			completion = new(atomic.Pointer[ToolCompletion])
			ctx = context.WithValue(ctx, toolCompletionKey{}, completion)
		}
		rw := &writer{ResponseWriter: w}
		traced := req.WithContext(ctx)
		defer func() {
			elapsed := time.Since(start).Seconds()
			code := rw.status
			if code == 0 {
				code = 200
			}
			if span.IsRecording() && traced.Pattern != "" {
				_, pattern, ok := strings.Cut(traced.Pattern, " ")
				if !ok {
					pattern = traced.Pattern
				}
				span.SetAttributes(attribute.String("http.route", pattern))
				if class == "mcp" || class == "api" {
					span.SetName(method + " " + pattern)
				}
			}
			span.SetAttributes(attribute.Int("http.response.status_code", code))
			r.httpActive.Add(ctx, -1, attrs)
			var failed int64
			if code >= 400 {
				failed = 1
			}
			r.httpErrors.Add(ctx, failed, attrs)
			r.httpDuration.Record(ctx, elapsed, attrs)
			level := slog.LevelInfo
			if class == "probe" {
				level = slog.LevelDebug
				if code >= 400 {
					level = slog.LevelWarn
				}
			}
			if code >= 500 {
				level = slog.LevelError
				span.SetStatus(codes.Error, "server error")
				span.SetAttributes(attribute.String("error.type", strconv.Itoa(code)))
			}
			ms := time.Since(start).Milliseconds()
			if completion != nil {
				if call := completion.Load(); call != nil {
					call.log(ctx, level, class, code, ms)
					return
				}
			}
			slog.Log(ctx, level, "HTTP request completed", "route", class, "status", code, "duration_ms", ms)
		}()
		traced.Header = req.Header.Clone()
		if class == "probe" {
			traced.Header.Del("Traceparent")
			traced.Header.Del("Tracestate")
		} else {
			propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(traced.Header))
		}
		next.ServeHTTP(rw, traced)

	})
}
func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.handler.ServeHTTP(w, req)
}

func (w *writer) Flush() {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}
