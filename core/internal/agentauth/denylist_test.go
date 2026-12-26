package agentauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/bishoku/vmcp/core/internal/testidp"
	migrations "github.com/bishoku/vmcp/core/migrations/v3"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDenylistRefreshAndVerification(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := migrations.Apply(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var d Denylist
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	idp := testidp.New(t)
	idp.Issuer = "https://sso.example/realms/test"
	v := verifier(t, idp)
	v.revocations = &d
	raw := idp.Mint(t, testidp.Token{})
	hash := sha256.Sum256([]byte(raw))
	other := sha256.Sum256([]byte("expired"))
	exec(`INSERT INTO revoked_jwts VALUES ($1,now()+interval '1 hour'),($2,now()-interval '1 hour')`, hash[:], other[:])
	check := func(revoked bool, entries, failures float64) {
		t.Helper()
		before := pool.Stat().AcquireCount()
		_, err := v.Verify(ctx, raw)
		var ve *VerificationError
		if (revoked && (!errors.As(err, &ve) || ve.Stage != "revoked")) || (!revoked && err != nil) {
			t.Fatalf("revoked=%t, verification error %v", revoked, err)
		}
		m := map[string]float64{}
		d.AppendTo(m)
		if len(m) != 3 || m["jwt_denylist_entries"] != entries || m["jwt_denylist_refresh_errors_total"] != failures ||
			(m["jwt_denylist_last_success_timestamp_seconds"] > 0) != (d.latest.Load() != nil) {
			t.Fatal(m)
		}
		if pool.Stat().AcquireCount() != before {
			t.Fatal("verification or metrics acquired a connection")
		}
	}
	check(false, 0, 0)
	exec("ALTER TABLE revoked_jwts RENAME TO unavailable")
	d.refresh(ctx, pool, log)
	check(false, 0, 1)
	exec("ALTER TABLE unavailable RENAME TO revoked_jwts")
	d.refresh(ctx, pool, log)
	check(true, 1, 1)
	good := d.latest.Load()
	exec("ALTER TABLE revoked_jwts RENAME TO unavailable")
	for i := 2; i <= 3; i++ {
		d.refresh(ctx, pool, log)
		check(true, 1, float64(i))
		if d.latest.Load() != good {
			t.Fatal("failed read replaced last successful list")
		}
	}
	exec("ALTER TABLE unavailable RENAME TO revoked_jwts")
	exec("UPDATE revoked_jwts SET expires_at=now()-interval '1 second'")
	d.refresh(ctx, pool, log)
	check(false, 0, 3)
	if strings.Count(buf.String(), "JWT denylist refreshed") != 2 || strings.Count(buf.String(), "JWT denylist refresh failed") != 3 || strings.Contains(buf.String(), raw) || strings.Contains(buf.String(), hex.EncodeToString(hash[:])) {
		t.Fatal("unexpected denylist logging")
	}

	// The first read must not wait for the first tick. Concurrent readers
	// continue to work while the periodic worker publishes a replacement.
	var replica Denylist
	loop, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		replica.Run(loop, pool, 20*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	defer func() { stop(); <-done }()
	for _, want := range []bool{false, true} {
		if want {
			exec("UPDATE revoked_jwts SET expires_at=now()+interval '1 hour' WHERE token_hash=$1", hash[:])
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			revoked, err := replica.Revoked(ctx, hash[:])
			if err != nil {
				t.Fatal(err)
			}
			if replica.latest.Load() != nil && revoked == want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("periodic refresh did not converge")
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func TestDenylistExpiryDuringOutage(t *testing.T) {
	var d Denylist
	hash := sha256.Sum256([]byte("expired"))
	d.latest.Store(&denylistSnapshot{entries: map[[sha256.Size]byte]time.Time{hash: time.Now().Add(-time.Minute)}})
	if revoked, err := d.Revoked(t.Context(), hash[:]); err != nil || revoked {
		t.Fatalf("expired entry still enforced: %v %v", revoked, err)
	}
}
