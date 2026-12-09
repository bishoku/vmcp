package controlplane

import (
	"net/http"
	"strconv"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/store"
)

func (s *Server) listAuditEvents(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	r, visibility, principal, identityFilters, err := s.auditVisibility(r)
	if err != nil {
		return err
	}
	caps := map[string]bool{"canFilterIdentities": identityFilters}
	q := r.URL.Query()
	if q.Get("capabilitiesOnly") == "true" {
		return writeJSON(w, 200, map[string]any{"items": []any{}, "capabilities": caps, "authorizationRevision": visibility.Policy.Revision})
	}
	var errs []apierror.FieldError
	limit := defaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxLimit {
			errs = append(errs, apierror.FieldError{Field: "limit", Code: apierror.CodeValidationFailed, Message: "must be between 1 and 200"})
		} else {
			limit = n
		}
	}
	f := store.AuditFilter{Activity: q.Get("activity"), VirtualServer: q.Get("virtualServer"), AgentKey: q.Get("agentKey"), Subject: q.Get("subject"), Tool: q.Get("tool"), Status: q.Get("status")}
	f.Upstream = q.Get("upstream")
	f.TraceID = q.Get("traceId")
	f.Method = q.Get("method")
	f.EventID = q.Get("eventId")
	numbered := q.Has("page")
	if numbered {
		page, err := strconv.ParseInt(q.Get("page"), 10, 32)
		if err != nil || page < 1 || q.Has("cursor") {
			errs = append(errs, apierror.FieldError{Field: "page", Code: apierror.CodeValidationFailed, Message: "use a positive page without a cursor"})
		} else {
			f.Offset = (page - 1) * int64(limit)
		}
	}
	if f.Activity != "" && f.Activity != "virtual" && f.Activity != "control" && f.Activity != "system" && f.Activity != "upstream" && f.Activity != "omni" {
		errs = append(errs, apierror.FieldError{Field: "activity", Code: apierror.CodeValidationFailed, Message: "must be one of: virtual, control, system, upstream, omni"})
	}
	if f.Status != "" && f.Status != "started" && f.Status != "ok" && f.Status != "tool_error" && f.Status != "error" && f.Status != "denied" {
		errs = append(errs, apierror.FieldError{Field: "status", Code: apierror.CodeValidationFailed, Message: "must be one of: started, ok, tool_error, error, denied"})
	}
	f.ConversationID = q.Get("conversationId")
	f.RootConversationID = q.Get("rootConversationId")
	f.TurnID = q.Get("turnId")
	f.ConversationGroupID = q.Get("conversationGroupId")
	for name, v := range map[string]string{"conversationId": f.ConversationID, "rootConversationId": f.RootConversationID, "turnId": f.TurnID, "conversationGroupId": f.ConversationGroupID} {
		if len(v) > 256 {
			errs = append(errs, apierror.FieldError{Field: name, Code: apierror.CodeValidationFailed, Message: "maximum 256 bytes"})
		}
	}
	if q.Get("groupBy") != "" && q.Get("groupBy") != "conversation" && !(numbered && q.Get("groupBy") == "operation") {
		errs = append(errs, apierror.FieldError{Field: "groupBy", Code: apierror.CodeValidationFailed, Message: "use conversation or operation with numbered pages"})
	}
	f.Stage = q.Get("stage")
	f.OperationID = q.Get("operationId")
	f.RequestID = q.Get("requestId")
	f.ActorID = q.Get("actorId")
	if f.Stage != "" && f.Stage != "event" && f.Stage != "admission" && f.Stage != "outcome" && f.Stage != "mutation" {
		errs = append(errs, apierror.FieldError{Field: "stage", Code: apierror.CodeValidationFailed, Message: "invalid stage"})
	}
	if v := q.Get("incomplete"); v != "" {
		var err error
		f.Incomplete, err = strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, apierror.FieldError{Field: "incomplete", Code: apierror.CodeValidationFailed, Message: "must be boolean"})
		}
	}
	for field, id := range map[string]string{"eventId": f.EventID, "operationId": f.OperationID, "requestId": f.RequestID} {
		if id != "" && !audit.ValidID(id) {
			errs = append(errs, apierror.FieldError{Field: field, Code: apierror.CodeValidationFailed, Message: "must be UUID"})
		}
	}
	for name, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				errs = append(errs, apierror.FieldError{Field: name, Code: apierror.CodeValidationFailed, Message: "must be an RFC 3339 timestamp"})
				continue
			}
			*dst = &t
		}
	}
	if v := q.Get("cursor"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 1 {
			errs = append(errs, apierror.FieldError{Field: "cursor", Code: apierror.CodeValidationFailed, Message: "invalid cursor"})
		}
		f.BeforeID = id
	}
	if len(errs) > 0 {
		return apierror.Validation(errs)
	}
	ctx := r.Context()
	group := q.Get("groupBy")
	response := map[string]any{"capabilities": caps, "authorizationRevision": visibility.Policy.Revision, "nextCursor": nil}
	read := func(reader *store.Tx) error {
		if numbered && group != "operation" {
			total, err := reader.CountAudit(ctx, f, group == "conversation")
			if err != nil {
				return err
			}
			response["total"] = total
		}
		if group == "conversation" {
			items, more, err := reader.ListAuditConversations(ctx, f, limit)
			if err != nil {
				return err
			}
			if more && !numbered {
				response["nextCursor"] = strconv.FormatInt(items[len(items)-1].LastID, 10)
			}
			response["items"] = items
			return nil
		}
		var items []store.AuditEvent
		if group == "operation" {
			page, total, err := reader.AuditOperationPage(ctx, f, limit)
			if err != nil {
				return err
			}
			items = page
			response["total"] = total
		} else {
			page, more, err := reader.ListAudit(ctx, f, limit)
			if err != nil {
				return err
			}
			items = page
			if more && !numbered {
				response["nextCursor"] = strconv.FormatInt(items[len(items)-1].ID, 10)
			}
		}
		wire, err := auditWireEvents(items, visibility, principal)
		if err != nil {
			return err
		}
		response["items"] = wire
		return nil
	}
	// Keep totals and rows consistent even while the journal is being written.
	if numbered {
		err = s.Store.View(ctx, read)
	} else {
		err = read(s.Store.Reader())
	}
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, response)
}
