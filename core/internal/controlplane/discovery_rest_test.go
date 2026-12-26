package controlplane

import (
	"context"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestDiscoveryQueueExcludesRESTAndFreshMCP(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `INSERT INTO upstreams(tenant_id,slug,name,url,kind,transport) SELECT t.id,x.slug,x.slug,'https://example.com',x.kind,'streamable_http' FROM tenants t CROSS JOIN (VALUES ('mcp','mcp'),('rest','rest'),('fresh','mcp')) AS x(slug,kind) WHERE t.slug='default'; INSERT INTO upstream_status(upstream_id,last_refresh_at) SELECT id,now()-interval '9 minutes' FROM upstreams WHERE slug='fresh'`)
	if err != nil {
		t.Fatal(err)
	}
	s := Server{Store: &store.Store{Pool: pool}}
	if err := s.enqueueDiscovery(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	var slug string
	if err := pool.QueryRow(ctx, `SELECT count(*),min(u.slug) FROM mcp_discovery_requests q JOIN upstreams u ON u.id=q.upstream_id`).Scan(&count, &slug); err != nil || count != 1 || slug != "mcp" {
		t.Fatalf("queued %d %s: %v", count, slug, err)
	}

	for _, tc := range []struct {
		age      string
		interval time.Duration
		want     bool
	}{
		{"11 minutes", 0, true},
		{"11 minutes", 20 * time.Minute, false},
		{"2 minutes", time.Minute, true},
	} {
		s.DiscoveryInterval = tc.interval
		if _, err := pool.Exec(ctx, `DELETE FROM mcp_discovery_requests`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE upstream_status SET last_refresh_at=now()-$1::text::interval`, tc.age); err != nil {
			t.Fatal(err)
		}
		if err := s.enqueueDiscovery(ctx); err != nil {
			t.Fatal(err)
		}
		var queued bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM mcp_discovery_requests q JOIN upstreams u ON u.id=q.upstream_id WHERE u.slug='fresh')`).Scan(&queued); err != nil || queued != tc.want {
			t.Fatalf("age=%s interval=%v queued=%v err=%v", tc.age, tc.interval, queued, err)
		}
	}
}
