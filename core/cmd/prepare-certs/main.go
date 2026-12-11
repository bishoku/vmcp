package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/managedcerts"
	"github.com/jackc/pgx/v5"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := prepare(ctx); err != nil {
		slog.Error("certificate preparation failed", "stage", err.Error())
		os.Exit(1)
	}
}
func prepare(ctx context.Context) error {
	dsn := os.Getenv("VMCP_DATABASE_URL")
	if dsn == "" {
		return errors.New("missing VMCP_DATABASE_URL")
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("database connection")
	}
	defer conn.Close(ctx)
	return materialize(ctx, conn, managedcerts.Directory)
}

func materialize(ctx context.Context, conn *pgx.Conn, dir string) error {
	rows, err := conn.Query(ctx, "SELECT id::text,certificate_pem,encode(fingerprint_sha256,'hex') FROM managed_certificates")
	if err != nil {
		return errors.New("read managed_certificates")
	}
	defer rows.Close()
	keep := map[string]bool{}
	for rows.Next() {
		var id, raw, fp string
		if err := rows.Scan(&id, &raw, &fp); err != nil {
			return errors.New("read certificate row")
		}
		cert, err := managedcerts.Parse(raw)
		reason := ""
		if err != nil {
			reason = err.Error()
		} else {
			sum := sha256.Sum256(cert.Raw)
			switch {
			case hex.EncodeToString(sum[:]) != fp:
				reason = "fingerprint mismatch"
			case cert.NotAfter.Before(time.Now()):
				reason = "expired"
			}
		}
		if reason != "" {
			slog.Warn("skipped certificate", "id", id, "reason", reason)
			continue
		}
		name := fp + ".pem"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0644); err != nil {
			return errors.New("write managed certificate")
		}
		keep[name] = true
	}
	if rows.Err() != nil {
		return errors.New("incomplete certificate query")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("read managed directory")
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".pem") && !keep[entry.Name()] {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return errors.New("remove stale certificate")
			}
		}
	}
	slog.Info("managed trust prepared", "certificates", len(keep))
	return nil
}
