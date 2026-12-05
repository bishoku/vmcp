package store

import (
	"context"
	"errors"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPoolConfigurationAndAcquisitionDeadline(t *testing.T) {
	t.Setenv("VMCP_DB_MAX_CONNS", "4")
	t.Setenv("VMCP_DB_MIN_CONNS", "2")
	t.Setenv("VMCP_DB_ACQUIRE_TIMEOUT", "10ms")
	cfg, err := poolConfig("postgres://localhost/test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 4 || cfg.MinConns != 2 {
		t.Fatal("pool settings ignored")
	}
	tracer := cfg.ConnConfig.Tracer.(*acquireDeadline)
	ctx := tracer.TraceAcquireStart(context.Background(), nil, pgxpool.TraceAcquireStartData{})
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("acquisition timeout missing")
	}
	tracer.TraceAcquireEnd(ctx, nil, pgxpool.TraceAcquireEndData{})
	t.Setenv("VMCP_DB_MIN_CONNS", "5")
	if _, err := poolConfig("postgres://localhost/test"); err == nil {
		t.Fatal("invalid pool accepted")
	}
}

func TestSaturatedPoolFailsWithinAcquisitionBudget(t *testing.T) {
	t.Setenv("VMCP_DB_MAX_CONNS", "2")
	t.Setenv("VMCP_DB_MIN_CONNS", "0")
	t.Setenv("VMCP_DB_ACQUIRE_TIMEOUT", "5s")
	pool, err := Connect(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	a, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Release()
	b, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	// Allow connection setup to finish before testing the saturated pool's budget.
	pool.Config().ConnConfig.Tracer.(*acquireDeadline).timeout = 25 * time.Millisecond
	start := time.Now()
	if conn, err := pool.Acquire(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		if conn != nil {
			conn.Release()
		}
		t.Fatalf("saturated pool: expected acquisition deadline, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("acquisition exceeded budget")
	}
}

func TestViewKeepsExportReadsOnOneSnapshot(t *testing.T) {
	url := testdb.New(t)
	ctx := context.Background()
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &Store{Pool: pool}
	if err := s.View(ctx, func(tx *Tx) error {
		first, err := tx.Revision(ctx)
		if err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, `UPDATE config_revision SET revision=revision+1`); err != nil {
			return err
		}
		second, err := tx.Revision(ctx)
		if first != second {
			t.Fatal("export mixed database snapshots")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDatabaseSpansForRequest(t *testing.T) {
	pool, err := Connect(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	recorder := tracetest.NewSpanRecorder()
	old := otel.GetTracerProvider()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(old)
	ctx, parent := provider.Tracer("test").Start(context.Background(), "request")
	defer parent.End()
	var result string
	if err := pool.QueryRow(ctx, "select $1::text", "private-value").Scan(&result); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, span := range recorder.Ended() {
		if span.Parent().SpanID() != parent.SpanContext().SpanID() {
			continue
		}
		seen[span.Name()] = true
		for _, a := range span.Attributes() {
			if a.Key == "db.query.text" && a.Value.AsString() == "select $1::text" {
				seen["sql"] = true
				continue
			}
			if a.Key != "db.system.name" {
				t.Fatalf("unexpected database attribute %s", a.Key)
			}
		}
	}
	if !seen["sql"] || !seen["postgresql query"] || !seen["postgresql pool acquire"] {
		t.Fatalf("missing spans: %v", seen)
	}
}

func TestBoundOwnershipSQLAndBatchTelemetry(t *testing.T) {
	ctx := WithAccess(t.Context(), Access{Role: "team", Issuer: "issuer's id", Groups: []string{"private-group", "second"}})
	args := queryArgs{"cursor"}
	predicate := args.ownerPredicate(ctx, "p.owner_team_id")
	if strings.Contains(predicate, "private-group") || strings.Contains(predicate, "issuer's id") || !strings.Contains(predicate, "issuer=$2") || !strings.Contains(predicate, "ANY($3::text[])") || len(args) != 3 || args[1] != "issuer's id" || !reflect.DeepEqual(args[2], []string{"private-group", "second"}) {
		t.Fatalf("unexpected parameter binding: %s", predicate)
	}
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(old)
	pool, err := Connect(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, parent := tp.Tracer("test").Start(ctx, "request")
	defer parent.End()
	success := &pgx.Batch{}
	const readSQL = "SELECT $1::text"
	success.Queue(readSQL, "private-value")
	if err := pool.SendBatch(ctx, success).Close(); err != nil {
		t.Fatal(err)
	}
	const sql = "SELECT $1::int"
	batch := &pgx.Batch{}
	batch.Queue(sql, "private-value")
	results := pool.SendBatch(ctx, batch)
	if err := results.Close(); err == nil {
		t.Fatal("expected SQLSTATE 22P02")
	}
	sawTemplate, sawError := false, false
	for _, s := range recorder.Ended() {
		if s.Name() != "postgresql batch" {
			continue
		}
		attrs := attribute.NewSet(s.Attributes()...)
		code, _ := attrs.Value("db.response.status_code")
		if s.Status().Code == codes.Error {
			if code.AsString() != "22P02" {
				t.Fatalf("unexpected SQLSTATE %v", code)
			}
			sawError = true
		}
		if s.Parent().SpanID() != parent.SpanContext().SpanID() {
			t.Fatal("missing batch error or parent")
		}
		for _, event := range s.Events() {
			for _, a := range event.Attributes {
				if a.Key == "db.query.text" && a.Value.AsString() == readSQL {
					sawTemplate = true
					continue
				}
				if a.Key != "db.query.text" || a.Value.AsString() != sql {
					t.Fatal("batch did not retain the parameterized statement")
				}
			}
		}
	}
	if !sawTemplate || !sawError {
		t.Fatalf("batch template=%v, SQLSTATE=%v", sawTemplate, sawError)
	}
}

func TestDataPoolIsolation(t *testing.T) {
	url := testdb.New(t)
	t.Setenv("VMCP_DB_MAX_CONNS", "3")
	t.Setenv("VMCP_DB_MIN_CONNS", "2")
	t.Setenv("VMCP_DB_AUDIT_CONNS", "2")
	if _, _, err := DataPools(t.Context(), url); err == nil {
		t.Fatal("oversubscribed budget")
	}
	t.Setenv("VMCP_DB_AUDIT_CONNS", "1")
	main, writer, err := DataPools(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	defer writer.Close()
	if main.Stat().MaxConns() != 2 || writer.Stat().MaxConns() != 1 || main.Config().MinConns+writer.Config().MinConns != 2 {
		t.Fatal("connection budget changed")
	}
	for range 2 {
		c, err := main.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Release()
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := writer.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}
