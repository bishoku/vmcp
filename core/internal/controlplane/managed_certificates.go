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

type certificateInput struct {
	Name string `json:"name"`
	PEM  string `json:"pem"`
}

func (input certificateInput) validate(info managedcerts.Certificate) (managedcerts.Certificate, error) {
	if info.NotAfter.Before(time.Now()) {
		return info, certField("pem", "certificate has expired")
	}
	info.Name = strings.TrimSpace(input.Name)
	if info.Name == "" || len([]rune(info.Name)) > 160 {
		return info, certField("name", "name must contain 1–160 characters")
	}
	return info, nil
}

func (s *Server) importCertificates(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []certificateInput `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if len(body.Items) == 0 || len(body.Items) > managedcerts.MaxChainCertificates {
		return certField("items", "select 1–16 certificates")
	}
	records := make([]managedcerts.Certificate, 0, len(body.Items))
	for _, item := range body.Items {
		cert, err := managedcerts.Parse(item.PEM)
		if err != nil {
			return certField("pem", err.Error())
		}
		info, err := item.validate(managedcerts.Describe(cert))
		if err != nil {
			return err
		}
		records = append(records, info)
	}
	err := s.Store.Do(r.Context(), func(tx *store.Tx) error {
		for _, c := range records {
			if _, err := tx.SaveManagedCertificate(r.Context(), c, ""); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, map[string]int{"imported": len(records)})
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
	if r.URL.Path == "/api/v1/certificates/import" {
		return s.importCertificates(w, r)
	}
	id := r.PathValue("id")
	if r.Method == "DELETE" {
		if err := s.Store.Do(ctx, func(tx *store.Tx) error { return tx.DeleteManagedCertificate(ctx, id) }); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}
	var body certificateInput
	if err := decode(r, &body); err != nil {
		return err
	}
	if r.URL.Path == "/api/v1/certificates/preview-chain" {
		items, err := managedcerts.PreviewChain(body.PEM)
		if err != nil {
			return certField("pem", err.Error())
		}
		return writeJSON(w, 200, map[string]any{"items": items})
	}
	c, err := managedcerts.Parse(body.PEM)
	if err != nil {
		return certField("pem", err.Error())
	}
	info := managedcerts.Describe(c)
	if strings.HasSuffix(r.URL.Path, "/preview") {
		return writeJSON(w, 200, info)
	}
	info, err = body.validate(info)
	if err != nil {
		return err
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
