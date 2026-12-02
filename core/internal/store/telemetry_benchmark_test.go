package store

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"go.opentelemetry.io/otel"
)

// Exercise a complete query round trip with the production pgx hooks and an
// asynchronous OTLP exporter. Count trace bytes received, including final flush.
func BenchmarkTracedPostgresRoundTrip(b *testing.B) {
	var traceBytes atomic.Int64
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			b.Error(err)
		}
		if r.URL.Path == "/v1/traces" {
			traceBytes.Add(n)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	b.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	sdk, err := telemetry.Start(b.Context(), "benchmark", "")
	if err != nil {
		b.Fatal(err)
	}
	pool, err := Connect(b.Context(), testdb.New(b))
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	tracer := otel.Tracer("vmcp/benchmark")
	b.ReportAllocs()
	for b.Loop() {
		ctx, span := tracer.Start(b.Context(), "request")
		var out int
		err := pool.QueryRow(ctx, "SELECT $1::int", 1).Scan(&out)
		span.End()
		if err != nil || out != 1 {
			b.Fatalf("unexpected query result %d: %v", out, err)
		}
	}
	sdk.Close()
	b.ReportMetric(float64(traceBytes.Load())/float64(b.N), "trace-bytes/op")
}
