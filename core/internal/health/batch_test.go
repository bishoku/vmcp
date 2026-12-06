package health

import (
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestHealthBatch(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	p, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	rows, err := p.Query(ctx, `INSERT INTO upstreams(tenant_id,slug,name,url,transport)
 SELECT t.id,'probe'||i,'Probe','https://example.com','streamable_http' FROM tenants t CROSS JOIN generate_series(1,64) i RETURNING id::text`)
	if err != nil {
		t.Fatal(err)
	}
	var batch []observation
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		batch = append(batch, observation{id: id, state: "healthy", breaker: "closed"})
	}
	if rows.Err() != nil || len(batch) != 64 {
		t.Fatal(len(batch), rows.Err())
	}
	c := Checker{Pool: p, Node: "node"}
	before := p.Stat().AcquireCount()
	c.record(ctx, batch)
	if p.Stat().AcquireCount()-before != 1 {
		t.Fatal("expected one write")
	}
	msg := "offline"
	batch[0].message = &msg
	batch[0].state = "unhealthy"
	if _, err := p.Exec(ctx, "DELETE FROM upstreams WHERE id=$1", batch[1].id); err != nil {
		t.Fatal(err)
	}
	c.record(ctx, batch)
	var n, failed int
	if err := p.QueryRow(ctx, "SELECT count(*),count(*) FILTER(WHERE state='unhealthy' AND error='offline') FROM upstream_health WHERE node='node'").Scan(&n, &failed); err != nil || n != 63 || failed != 1 {
		t.Fatal(n, failed, err)
	}
}
