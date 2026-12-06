package audit

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Compare one statement per event in a pipeline with a single bulk append.
func provenancePipelineReference(ctx context.Context, pool *pgxpool.Pool, batch []*persistReq) error {
	statements := &pgx.Batch{}
	for _, r := range batch {
		sql, args, err := journalStatement([]Event{r.event}, true)
		if err != nil {
			return err
		}
		statements.Queue(sql, args...)
	}
	return pool.SendBatch(ctx, statements).Close()
}

func BenchmarkProvenanceBatch(b *testing.B) {
	pool := batchDatabase(b)
	ctx := context.Background()
	resource, err := NewID()
	if err != nil {
		b.Fatal(err)
	}
	var epoch string
	if err := pool.QueryRow(ctx, `INSERT INTO audit_resource_epochs(resource_kind,resource_id,start_revision) VALUES('virtual_server',$1,1) RETURNING epoch_id::text`, resource).Scan(&epoch); err != nil {
		b.Fatal(err)
	}
	access := &AccessContext{Tenant: "default", Classification: "resource", Origin: "virtual", Revision: 1, Domains: []AccessDomain{{Kind: "consumer", ResourceKind: "virtual_server", ResourceID: resource, EpochID: epoch}}}
	for _, method := range []string{"pipeline", "bulk"} {
		b.Run(method, func(b *testing.B) {
			b.ReportAllocs()
			b.ReportMetric(64, "events/batch")
			for b.Loop() {
				b.StopTimer()
				batch := batchEvents(b, 64)
				for _, r := range batch {
					r.event.Access = access
				}
				b.StartTimer()
				var err error
				if method == "pipeline" {
					err = provenancePipelineReference(ctx, pool, batch)
				} else {
					err = persistBatch(ctx, pool, batch)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
