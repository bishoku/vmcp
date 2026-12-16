package controlplane

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/jackc/pgx/v5"
)

const placeHoldRoute = "POST /api/v1/audit-events/{event}/legal-hold"

func (s *Server) placeLegalHold(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("event")
	if !audit.ValidID(id) {
		return apierror.New(400, "invalid_event", "Invalid event", "event must be a UUID")
	}
	policy := r.Context().Value(payloadPolicyKey{}).(payloadPolicy)
	p := r.Context().Value(principalKey{}).(*principal)
	effective, who := policy.effective(p), payloadPrincipal(p)
	if !effective.Decide(authz.Request{Principal: who, Permission: "audit.legal_hold.manage", Resource: authz.Resource{Tenant: effective.Tenant, Kind: "tenant"}}).Allowed {
		return apierror.Forbidden("audit.legal_hold.manage required")
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" || strings.ContainsRune(reason, 0) || utf8.RuneCountInString(reason) > 1000 {
		return apierror.Validation([]apierror.FieldError{{Field: "/reason", Message: "Enter a reason of 1 to 1000 characters."}})
	}
	err := s.Store.Do(r.Context(), func(tx *store.Tx) error {
		return tx.PlaceLegalHold(r.Context(), effective, who, id, reason)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return apierror.NotFound("audit event", id)
	case errors.Is(err, store.ErrAlreadyHeld):
		return writeJSON(w, http.StatusOK, map[string]bool{"created": false})
	case err != nil:
		return err
	}
	return writeJSON(w, http.StatusCreated, map[string]bool{"created": true})
}
