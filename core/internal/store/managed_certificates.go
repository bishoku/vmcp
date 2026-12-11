package store

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/managedcerts"
	"github.com/jackc/pgx/v5/pgconn"
)

func (t *Tx) ManagedCertificates(ctx context.Context) ([]managedcerts.Certificate, error) {
	rows, err := t.q.Query(ctx, "SELECT id::text,display_name,certificate_pem,encode(fingerprint_sha256,'hex') FROM managed_certificates ORDER BY not_after,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []managedcerts.Certificate{}
	for rows.Next() {
		var id, name, raw, fingerprint string
		if err := rows.Scan(&id, &name, &raw, &fingerprint); err != nil {
			return nil, err
		}
		c, err := managedcerts.Parse(raw)
		if err != nil {
			result = append(result, managedcerts.Certificate{ID: id, Name: name, Kind: "Invalid"})
			continue
		}
		info := managedcerts.Describe(c)
		if info.Fingerprint != fingerprint {
			result = append(result, managedcerts.Certificate{ID: id, Name: name, Kind: "Invalid"})
			continue
		}
		info.ID = id
		info.Name = name
		result = append(result, info)
	}
	return result, rows.Err()
}
func (t *Tx) SaveManagedCertificate(ctx context.Context, c managedcerts.Certificate, id string) (string, error) {
	fp, err := hex.DecodeString(c.Fingerprint)
	if err != nil {
		return "", err
	}
	if id == "" {
		err = t.q.QueryRow(ctx, "INSERT INTO managed_certificates(display_name,certificate_pem,fingerprint_sha256,not_before,not_after) VALUES ($1,$2,$3,$4,$5) RETURNING id::text", c.Name, c.PEM, fp, c.NotBefore, c.NotAfter).Scan(&id)
	} else {
		tag, e := t.q.Exec(ctx, "UPDATE managed_certificates SET display_name=$1,certificate_pem=$2,fingerprint_sha256=$3,not_before=$4,not_after=$5,updated_at=now() WHERE id::text=$6", c.Name, c.PEM, fp, c.NotBefore, c.NotAfter, id)
		err = e
		if err == nil && tag.RowsAffected() == 0 {
			return "", apierror.NotFound("certificate", id)
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return "", apierror.AlreadyExists("certificate", c.Fingerprint)
	}
	return id, err
}
func (t *Tx) DeleteManagedCertificate(ctx context.Context, id string) error {
	tag, err := t.q.Exec(ctx, "DELETE FROM managed_certificates WHERE id::text=$1", id)
	if err == nil && tag.RowsAffected() == 0 {
		return apierror.NotFound("certificate", id)
	}
	return err
}

func (t *Tx) ManagedCertificateExpiry(ctx context.Context) (expired, expiring int, err error) {
	err = t.q.QueryRow(ctx, "SELECT count(*) FILTER(WHERE not_after < now()),count(*) FILTER(WHERE not_after >= now() AND not_after <= now()+interval '30 days') FROM managed_certificates").Scan(&expired, &expiring)
	return
}
