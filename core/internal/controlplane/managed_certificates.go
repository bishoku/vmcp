package controlplane

import (
	"net/http"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/managedcerts"
	"github.com/bishoku/vmcp/core/internal/store"
)

func certField(field, message string) error {
	return apierror.Validation([]apierror.FieldError{{Field: "/" + field, Message: message}})
}
func (s *Server) managedCertificates(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if !s.ManagedCertificates {
		if r.Method == "GET" && r.URL.Path == "/api/v1/certificates/expiry" {
			return writeJSON(w, 200, map[string]any{"enabled": false, "expired": 0, "expiring": 0})
		}
		if r.Method == "GET" {
			return writeJSON(w, 200, map[string]any{"enabled": false, "items": []any{}})
		}
		return apierror.Forbidden("managed certificates are disabled")
	}
	if r.Method == "GET" {
		if r.URL.Path == "/api/v1/certificates/expiry" {
			expired, expiring, err := s.Store.Reader().ManagedCertificateExpiry(ctx)
			if err != nil {
				return err
			}
			return writeJSON(w, 200, map[string]any{"enabled": true, "expired": expired, "expiring": expiring})
		}
		items, err := s.Store.Reader().ManagedCertificates(ctx)
		if err != nil {
			return err
		}
		return writeJSON(w, 200, map[string]any{"enabled": true, "items": items})
	}
	if r.URL.Path == "/api/v1/certificates/inspect" {
		var body struct {
			URL string `json:"url"`
		}
		if err := decode(r, &body); err != nil {
			return err
		}
		select {
		case s.certInspections <- struct{}{}:
			defer func() { <-s.certInspections }()
		default:
			return apierror.New(429, "inspection_busy", "Inspection busy", "Retry when another inspection finishes")
		}
		records, err := s.Store.Reader().ManagedCertificates(ctx)
		if err != nil {
			return err
		}
		result, err := managedcerts.Inspect(ctx, body.URL, records)
		if err != nil {
			return certField("url", err.Error())
		}
		return writeJSON(w, 200, result)
	}
	id := r.PathValue("id")
	if r.Method == "DELETE" {
		if err := s.Store.Do(ctx, func(tx *store.Tx) error { return tx.DeleteManagedCertificate(ctx, id) }); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}
	var body struct {
		Name string `json:"name"`
		PEM  string `json:"pem"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	c, err := managedcerts.Parse(body.PEM)
	if err != nil {
		return certField("pem", err.Error())
	}
	info := managedcerts.Describe(c)
	if strings.HasSuffix(r.URL.Path, "/preview") {
		return writeJSON(w, 200, info)
	}
	if c.NotAfter.Before(time.Now()) {
		return certField("pem", "certificate has expired")
	}
	info.Name = strings.TrimSpace(body.Name)
	if len(info.Name) == 0 || len([]rune(info.Name)) > 160 {
		return certField("name", "name must contain 1–160 characters")
	}
	if err := s.Store.Do(ctx, func(tx *store.Tx) error {
		var e error
		info.ID, e = tx.SaveManagedCertificate(ctx, info, id)
		return e
	}); err != nil {
		return err
	}
	status := 200
	if id == "" {
		status = 201
	}
	return writeJSON(w, status, info)
}
