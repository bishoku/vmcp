package virtual

import (
	"errors"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/delivery"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestSessionLeaseBudgetAndFences(t *testing.T) {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	sessions := NewManager()
	defer sessions.Close()
	pg := PGSessionStore{Pool: p}
	sessions.Store = pg
	h := &Handler{Sessions: sessions, Delivery: &delivery.Store{Pool: p}}
	exec(`INSERT INTO sessions(id,virtual_server,key_slug,protocol_version,initialized) VALUES('s','v','','2025-06-18',true)`)
	exec(`INSERT INTO upstreams(tenant_id,slug,name,url,transport) SELECT id,'source','Source','https://example.com','streamable_http' FROM tenants LIMIT 1`)
	owner, stream := delivery.UUID(), delivery.UUID()
	exec(`INSERT INTO mcp_streams(id,session_id,owner,lease_until) VALUES($1,'s',$2,now()+interval '15 seconds')`, stream, owner)
	exec(`INSERT INTO mcp_resource_subscriptions(session_id,uri,original_uri,upstream_id,revision,owner,lease_until) SELECT 's','uri','uri',id,1,$1,now()+interval '15 seconds' FROM upstreams WHERE slug='source'`, owner)
	for _, tc := range []struct{ table, key, query string }{{"mcp_streams", stream, streamLease}, {"mcp_resource_subscriptions", "uri", subscriptionLease}} {
		expiry := func() time.Time {
			var ts time.Time
			if err := p.QueryRow(ctx, "SELECT lease_until FROM "+tc.table).Scan(&ts); err != nil {
				t.Fatal(err)
			}
			return ts
		}
		initial := expiry()
		before := p.Stat().AcquireCount()
		sess, err := h.resolveLease(ctx, tc.query, "s", tc.key, owner)
		if err != nil || sess == nil || p.Stat().AcquireCount()-before != 1 || !expiry().Equal(initial) {
			t.Fatal(tc.table, "unexpected heartbeat cost or renewal", err)
		}
		if _, err = h.resolveLease(ctx, tc.query, "s", tc.key, delivery.UUID()); !errors.Is(err, errLeaseLost) {
			t.Fatal("foreign owner accepted", err)
		}
		exec("UPDATE " + tc.table + " SET lease_until=now()+interval '4 seconds'")
		short := expiry()
		if _, err = h.resolveLease(ctx, tc.query, "s", tc.key, owner); err != nil || !expiry().After(short) {
			t.Fatal("live lease not renewed", err)
		}
		exec("UPDATE " + tc.table + " SET lease_until=now()-interval '1 second'")
		if _, err = h.resolveLease(ctx, tc.query, "s", tc.key, owner); !errors.Is(err, errLeaseLost) {
			t.Fatal("expired lease revived", err)
		}
	}
	exec("UPDATE mcp_streams SET lease_until=now()+interval '15 seconds'")
	exec("UPDATE sessions SET terminated_at=now()")
	if sess, err := h.resolveLease(ctx, streamLease, "s", stream, owner); err != nil || sess != nil {
		t.Fatal("terminated session accepted", err)
	}
	exec(`INSERT INTO sessions(id,virtual_server,key_slug,protocol_version,last_seen_at) SELECT i::text,'v','','2025-06-18',now()-interval '2 hours' FROM generate_series(1,401) i`)
	if n, err := pg.Purge(ctx, time.Hour); err != nil || n != 401 {
		t.Fatal(n, err)
	}
}
