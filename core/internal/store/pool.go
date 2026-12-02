package store

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func poolConfig(databaseURL string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	for _, v := range []struct {
		name     string
		target   *int32
		fallback int
	}{
		{"VMCP_DB_MAX_CONNS", &cfg.MaxConns, 64}, {"VMCP_DB_MIN_CONNS", &cfg.MinConns, 4},
	} {
		n := v.fallback
		if raw := os.Getenv(v.name); raw != "" {
			n, err = strconv.Atoi(raw)
			if err != nil {
				return nil, fmt.Errorf("%s must be an integer", v.name)
			}
		}
		if n < 0 || n > 1000 {
			return nil, fmt.Errorf("%s must be between 0 and 1000", v.name)
		}
		*v.target = int32(n)
	}
	if os.Getenv("VMCP_DB_MIN_CONNS") == "" && cfg.MinConns > cfg.MaxConns {
		cfg.MinConns = cfg.MaxConns
	}
	if cfg.MaxConns < 2 || cfg.MinConns > cfg.MaxConns {
		return nil, fmt.Errorf("pool requires max >= 2 and min <= max")
	}
	timeout := 2 * time.Second
	if raw := os.Getenv("VMCP_DB_ACQUIRE_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 || timeout > 30*time.Second {
			return nil, fmt.Errorf("VMCP_DB_ACQUIRE_TIMEOUT must be positive and at most 30s")
		}
	}
	duration, err := otel.Meter("vmcp/postgres").Float64Histogram("db.client.operation.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.001, .005, .01, .05, .1, .5, 1, 5, 10))
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.Tracer = &acquireDeadline{timeout: timeout, duration: duration}
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 5 * time.Minute
	return cfg, nil
}

type acquireDeadline struct {
	timeout  time.Duration
	duration metric.Float64Histogram
}
type acquireCancelKey struct{}

type queryStartKey struct{}

func (a *acquireDeadline) startOperation(ctx context.Context, name string) context.Context {
	if a.duration.Enabled(ctx) {
		ctx = context.WithValue(ctx, queryStartKey{}, time.Now())
	}
	if trace.SpanContextFromContext(ctx).IsValid() {
		ctx, _ = otel.Tracer("vmcp/postgres").Start(ctx, name, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(semconv.DBSystemNamePostgreSQL))
	}
	return ctx
}

// The application binds runtime values before calling pgx. Only cap the wire
// template size here, including multi-row audit statements.
func queryText(sql string) attribute.KeyValue {
	const limit = 4096
	if len(sql) > limit {
		n := limit
		for n > 0 && !utf8.RuneStart(sql[n]) {
			n--
		}
		sql = strings.Clone(sql[:n])
	}
	return semconv.DBQueryText(sql)
}
func (a *acquireDeadline) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx = a.startOperation(ctx, "postgresql query")
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(queryText(data.SQL))
	}
	return ctx
}

var dbMetricAttrs = metric.WithAttributeSet(attribute.NewSet(semconv.DBSystemNamePostgreSQL))

func (a *acquireDeadline) endOperation(ctx context.Context, err error) {
	if start, ok := ctx.Value(queryStartKey{}).(time.Time); ok {
		a.duration.Record(ctx, time.Since(start).Seconds(), dbMetricAttrs)
	}
	endDBSpan(ctx, err)
}
func (a *acquireDeadline) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	a.endOperation(ctx, data.Err)
}
func (a *acquireDeadline) TraceBatchStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	ctx = a.startOperation(ctx, "postgresql batch")
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(semconv.DBOperationBatchSize(data.Batch.Len()))
	}
	return ctx
}
func (a *acquireDeadline) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.AddEvent("postgresql query", trace.WithAttributes(queryText(data.SQL)))
	}
}
func (a *acquireDeadline) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	a.endOperation(ctx, data.Err)
}

func endDBSpan(ctx context.Context, err error) {
	span := trace.SpanFromContext(ctx)
	if err != nil && span.IsRecording() {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			span.SetAttributes(semconv.DBResponseStatusCode(pgErr.Code), semconv.ErrorTypeKey.String(pgErr.Code))
		} else {
			span.SetAttributes(semconv.ErrorTypeKey.String("_OTHER"))
		}
		span.SetStatus(codes.Error, "database operation failed")
	}
	span.End()
}
func (a *acquireDeadline) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	if trace.SpanContextFromContext(ctx).IsValid() {
		ctx, _ = otel.Tracer("vmcp/postgres").Start(ctx, "postgresql pool acquire", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(semconv.DBSystemNamePostgreSQL))
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	return context.WithValue(ctx, acquireCancelKey{}, cancel)
}
func (a *acquireDeadline) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	endDBSpan(ctx, data.Err)
	if cancel, ok := ctx.Value(acquireCancelKey{}).(context.CancelFunc); ok {
		cancel()
	}
}
