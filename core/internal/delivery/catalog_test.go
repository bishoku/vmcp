package delivery

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func catalogStore(t *testing.T, n int) *Store {
	t.Helper()
	ctx := t.Context()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `WITH created AS (INSERT INTO sessions(id,virtual_server,key_slug,protocol_version,initialized)
 SELECT i::text,'v','','2025-06-18',true FROM generate_series(1,$1::int) i RETURNING id)
 INSERT INTO mcp_streams(id,session_id) SELECT gen_random_uuid(),id FROM created`, n)
	if err != nil {
		t.Fatal(err)
	}
	return &Store{Pool: pool, Box: box}
}
func view(rev int64, v config.VirtualServer) *config.Snapshot {
	v.Slug = "v"
	return &config.Snapshot{Revision: rev, VirtualServers: map[string]config.VirtualServer{"v": v.WithPreparedMetadata()}}
}
func TestCatalogRetryRemovalAndCoalescing(t *testing.T) {
	s := catalogStore(t, 1)
	ctx := t.Context()
	v := config.VirtualServer{Catalog: []config.VirtualCatalogObject{{Kind: "template", Definition: mcp.CatalogObject{}}, {Kind: "prompt", Definition: mcp.CatalogObject{}}}}
	s.ObserveCatalog(view(1, v))
	if err := s.publish(ctx); err != nil {
		t.Fatal(err)
	}
	id, err := s.GetStream(ctx, "1")
	if err != nil {
		t.Fatal(err)
	}
	owner := UUID()
	if err := s.Claim(ctx, "1", id, owner); err != nil {
		t.Fatal(err)
	}
	v.Catalog = nil
	s.ObserveCatalog(view(2, v))
	v.Tools = []config.VirtualTool{{Tool: mcp.Tool{Name: "temporary"}}}
	s.ObserveCatalog(view(2, v))
	v.Tools = nil
	s.ObserveCatalog(view(2, v))
	if _, err := s.Pool.Exec(ctx, `ALTER TABLE mcp_events ADD CONSTRAINT inject CHECK(false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(ctx); err == nil {
		t.Fatal("expected rollback")
	}
	if _, err := s.Pool.Exec(ctx, `ALTER TABLE mcp_events DROP CONSTRAINT inject`); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(ctx, "1", id, owner, 0)
	if err != nil || len(events) != 6 {
		t.Fatalf("events=%d error=%v", len(events), err)
	}
	for i, kind := range []string{"tools", "resources", "prompts"} {
		if !strings.Contains(string(events[i+3].Payload), "/"+kind+"/list_changed") {
			t.Fatal("missing", kind)
		}
	}
	var count int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='mcp.list_changed'`).Scan(&count); err != nil || count != 6 {
		t.Fatalf("journal=%d error=%v", count, err)
	}
}

func TestCatalogPublicationBudget(t *testing.T) {
	for _, n := range []int{0, 100, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := catalogStore(t, n)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			measure := os.Getenv("VMCP_TEST_CATALOG_STATS") == "1"
			if measure {
				if _, err := s.Pool.Exec(ctx, "CREATE EXTENSION pg_stat_statements"); err != nil {
					t.Fatal(err)
				}
			}
			stats := func() (calls, wal int64) {
				if measure {
					err := s.Pool.QueryRow(ctx, `SELECT coalesce(sum(calls),0)::bigint,coalesce(sum(wal_bytes),0)::bigint FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database()) AND toplevel AND query NOT LIKE 'SELECT coalesce(sum(calls)%'`).Scan(&calls, &wal)
					if err != nil {
						t.Fatal(err)
					}
				}
				return
			}
			s.ObserveCatalog(view(1, config.VirtualServer{}))
			if err := s.publish(ctx); err != nil {
				t.Fatal(err)
			}
			before := s.Pool.Stat().AcquireCount()
			s.ObserveCatalog(view(2, config.VirtualServer{}))
			if err := s.publish(ctx); err != nil {
				t.Fatal(err)
			}
			if s.Pool.Stat().AcquireCount() != before {
				t.Fatal("unchanged catalog acquired a connection")
			}
			s.ObserveCatalog(view(2, config.VirtualServer{Tools: []config.VirtualTool{{Tool: mcp.Tool{Name: "ready"}}}}))
			c, w := stats()
			acquired := s.Pool.Stat().AcquireCount()
			start := time.Now()
			if err := s.publish(ctx); err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			acquisitions := s.Pool.Stat().AcquireCount() - acquired
			if acquisitions != int64(n/pageSize+1) {
				t.Fatalf("unexpected acquisitions %d", acquisitions)
			}
			calls, wal := stats()
			t.Logf("streams=%d elapsed=%s acquisitions=%d", n, elapsed, acquisitions)
			if measure {
				t.Logf("top-level statements=%d WAL bytes=%d", calls-c, wal-w)
				if calls-c > int64(6*(n/pageSize)+3) {
					t.Fatalf("publication SQL budget exceeded: %d", calls-c)
				}
			}
			var bad int
			if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM mcp_streams m WHERE (SELECT count(*) FROM mcp_events WHERE stream_id=m.id)<>2`).Scan(&bad); err != nil || bad != 0 {
				t.Fatalf("missed or duplicate hints=%d err=%v", bad, err)
			}
		})
	}
}

func TestPublicationResumesAfterCommittedPage(t *testing.T) {
	s := catalogStore(t, pageSize+1)
	ctx := t.Context()
	// Reject just the last UUID so the first page can commit. The retry must
	// leave it intact, including when a newer change is waiting behind it.
	_, err := s.Pool.Exec(ctx, `CREATE FUNCTION reject_last() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF NEW.stream_id=(SELECT id FROM mcp_streams ORDER BY id DESC LIMIT 1) THEN
 RAISE EXCEPTION 'injected failure';
 END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER reject_last BEFORE INSERT ON mcp_events FOR EACH ROW EXECUTE FUNCTION reject_last()`)
	if err != nil {
		t.Fatal(err)
	}
	s.ObserveCatalog(view(1, config.VirtualServer{}))
	if err := s.publish(ctx); err == nil {
		t.Fatal("expected last page failure")
	}
	var count int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM mcp_events").Scan(&count); err != nil || count != pageSize {
		t.Fatalf("first page %d %v", count, err)
	}
	if _, err := s.Pool.Exec(ctx, "DROP TRIGGER reject_last ON mcp_events"); err != nil {
		t.Fatal(err)
	}
	s.ObserveCatalog(view(1, config.VirtualServer{Tools: []config.VirtualTool{{Tool: mcp.Tool{Name: "ready"}}}}))
	if err := s.publish(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM mcp_streams m WHERE (SELECT count(*) FROM mcp_events WHERE stream_id=m.id)<>2`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("incorrect replay on %d streams: %v", count, err)
	}
}

func TestCatalogTrimsOldestReplayEvent(t *testing.T) {
	s := catalogStore(t, 1)
	ctx := t.Context()
	_, err := s.Pool.Exec(ctx, `INSERT INTO mcp_events(id,stream_id,payload)
 SELECT gen_random_uuid(),id,decode('00','hex') FROM mcp_streams CROSS JOIN generate_series(1,256)`)
	if err != nil {
		t.Fatal(err)
	}
	s.ObserveCatalog(view(1, config.VirtualServer{}))
	if err := s.publish(ctx); err != nil {
		t.Fatal(err)
	}
	var count int
	var oldest int64
	if err := s.Pool.QueryRow(ctx, "SELECT count(*),min(seq) FROM mcp_events").Scan(&count, &oldest); err != nil || count != 256 || oldest != 2 {
		t.Fatalf("window count=%d oldest=%d err=%v", count, oldest, err)
	}
}
