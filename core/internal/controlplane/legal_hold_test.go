package controlplane_test

import (
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
)

func TestLegalHoldPlacement(t *testing.T) {
	a := setup(t)
	ctx := t.Context()
	event := payloadEvent(t, a, "request")
	path := "/api/v1/audit-events/" + event + "/legal-hold"
	for _, reason := range []string{"", "  ", "bad\x00value", strings.Repeat("a", 1001)} {
		a.expect(422, "POST", path, map[string]string{"reason": reason})
	}
	a.expect(400, "POST", "/api/v1/audit-events/no-id/legal-hold", map[string]string{"reason": "case"})
	settings := settingsFor(t, a)
	settings.Scopes["control"] = audit.Capture{Request: true, Response: true}
	a.expect(200, "PUT", "/api/v1/audit-settings", settings)
	h, out := a.expect(201, "POST", path, map[string]string{"reason": "  case-private-123  "})
	if out["created"] != true || h.Get("Cache-Control") != "no-store" {
		t.Fatal(out, h)
	}
	if got := a.want("POST", path, map[string]string{"reason": "replacement"}, 200); got["created"] != false {
		t.Fatal(got)
	}
	var reason string
	if err := a.pool.QueryRow(ctx, "SELECT reason FROM audit_legal_holds WHERE event_id=$1", event).Scan(&reason); err != nil || reason != "case-private-123" {
		t.Fatal(reason, err)
	}
	var recorded, leaked bool
	if err := a.pool.QueryRow(ctx, `SELECT bool_or(stage='mutation' AND actor_id='bootstrap' AND target LIKE '%'||$2),
 bool_or(to_jsonb(e)::text LIKE '%case-private-123%' OR p.event_id IS NOT NULL)
 FROM audit_events e LEFT JOIN audit_payloads p USING(event_id) WHERE e.operation_id=$1`, h.Get("X-Request-Id"), event).Scan(&recorded, &leaked); err != nil || !recorded || leaked {
		t.Fatal(recorded, leaked, err)
	}
	if _, err := a.pool.Exec(ctx, "UPDATE audit_payloads SET expires_at=now()-interval '1 day' WHERE event_id=$1", event); err != nil {
		t.Fatal(err)
	}
	if _, err := audit.PurgePayloads(ctx, a.pool); err != nil {
		t.Fatal(err)
	}
	if got := a.want("GET", "/api/v1/audit-events/"+event+"/payload", nil, 200); got["state"] != "captured" {
		t.Fatal(got)
	}
	a.expect(405, "DELETE", path, nil)
}

func TestLegalHoldPermissions(t *testing.T) {
	a := setup(t)
	token, id := payloadReader(t, a)
	const team = "11111111-1111-1111-1111-111111111111"
	visible := visibilityEvent(t, a, team, "request", "event")
	hidden := visibilityEvent(t, a, "22222222-2222-2222-2222-222222222222", "response", "event")
	headers := map[string]string{"Authorization": "Bearer " + token}
	check := func(event string, status int) {
		t.Helper()
		code, _, out := a.do("POST", "/api/v1/audit-events/"+event+"/legal-hold", map[string]string{"reason": "test case"}, headers)
		if code != status {
			t.Fatal(code, out)
		}
	}
	capability := func(headers map[string]string, want bool) {
		t.Helper()
		code, _, out := a.do("GET", "/api/v1/audit-events?eventId="+visible, nil, headers)
		if code != 200 || len(out["items"].([]any)) != 1 {
			t.Fatal(code, out)
		}
		if out["items"].([]any)[0].(map[string]any)["capabilities"].(map[string]any)["canPlaceLegalHold"] != want {
			t.Fatal(out)
		}
	}
	capability(nil, true)
	payloadGrant(t, a, id, []string{"audit.events.read", "audit.legal_hold.manage"}, "team", team, nil)
	capability(headers, false)
	check(visible, 403)
	role := assignmentRole(t, a, "legal-operator", "audit.legal_hold.manage")
	grant := assignmentInput(role, id, map[string]any{"kind": "tenant"})
	delete(grant, "captureScopes")
	assigned := assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", grant, "")
	capability(headers, true)
	check(hidden, 404)
	check("cccccccc-cccc-4ccc-8ccc-cccccccccccc", 404)
	check(payloadEvent(t, a, "request"), 404)
	check(visible, 201)
	if code, _, _ := a.do("GET", "/api/v1/audit-events/"+visible+"/payload", nil, headers); code != 404 {
		t.Fatal(code)
	}
	assignmentCall(t, a, 204, "DELETE", "/api/v1/role-assignments/"+assigned["id"].(string), nil, `"1"`)
	check(visible, 403)
	capability(headers, false)
}

func TestLegalHoldRollback(t *testing.T) {
	a := setup(t)
	event := payloadEvent(t, a, "request")
	if _, err := a.pool.Exec(t.Context(), `CREATE FUNCTION reject_hold_mutation() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.stage='mutation' THEN RAISE EXCEPTION 'audit unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_hold_mutation BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_hold_mutation()`); err != nil {
		t.Fatal(err)
	}
	a.expect(503, "POST", "/api/v1/audit-events/"+event+"/legal-hold", map[string]string{"reason": "case"})
	var held bool
	if err := a.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT FROM audit_legal_holds WHERE event_id=$1)", event).Scan(&held); err != nil || held {
		t.Fatal(held, err)
	}
}
