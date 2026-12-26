package delivery

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestCleanupSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls []time.Duration
		start := time.Now()
		go runCleanup(ctx, func(context.Context) (bool, error) {
			calls = append(calls, time.Since(start))
			if len(calls) == 4 {
				return false, context.DeadlineExceeded
			}
			return len(calls) < 3, nil
		})
		time.Sleep(3*time.Minute + time.Second)
		cancel()
		synctest.Wait()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		step := 100 * time.Millisecond
		want := []time.Duration{time.Minute, time.Minute + step, time.Minute + 2*step, 2*time.Minute + 2*step, 3*time.Minute + 2*step}
		if !slices.Equal(calls, want) {
			t.Fatalf("got %v, want %v", calls, want)
		}
	})
}

func TestCleanupLimitsEachQueue(t *testing.T) {
	s, q := tracedStore(t)
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO sessions(id,virtual_server,key_slug,protocol_version) VALUES('s','v','','2025-06-18')")
	for _, tc := range []struct{ name, seed, remaining string }{
		{"expired leases", `INSERT INTO mcp_operations(id,session_id,client_request_id,principal_hash,virtual_server,fence,lease_until)
 SELECT gen_random_uuid(),'s',i::text,'x','v',gen_random_uuid(),now()-interval '1 minute' FROM generate_series(1,1001) i`, "SELECT count(*) FROM mcp_operations WHERE state='running'"},
		{"expired streams", `INSERT INTO mcp_streams(id,session_id,expires_at,closed)
 SELECT gen_random_uuid(),'s',now()-interval '1 minute',true FROM generate_series(1,1001)`, "SELECT count(*) FROM mcp_streams"},
		{"finished operations", `INSERT INTO mcp_operations(id,session_id,client_request_id,principal_hash,virtual_server,fence,lease_until,created_at,state)
 SELECT gen_random_uuid(),'s',i::text,'x','v',gen_random_uuid(),now(),now()-interval '16 minutes','done' FROM generate_series(1,1001) i`, "SELECT count(*) FROM mcp_operations WHERE state='done'"},
	} {
		exec(tc.seed)
		for _, want := range []int{1, 0} {
			q.count.Store(0)
			full, err := s.purgeBatch(ctx)
			if err != nil || full != (want == 1) || q.count.Load() != 1 {
				t.Fatalf("%s full=%v statements=%d: %v", tc.name, full, q.count.Load(), err)
			}
			var remaining int
			if err := s.Pool.QueryRow(ctx, tc.remaining).Scan(&remaining); err != nil || remaining != want {
				t.Fatalf("%s remaining=%d want %d: %v", tc.name, remaining, want, err)
			}
		}
	}
}
