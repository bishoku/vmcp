package controlplane_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
)

func visibilityEvent(t *testing.T, a *api, team, direction, stage string) string {
	t.Helper()
	ctx := context.Background()
	id, err := audit.NewID()
	if err != nil {
		t.Fatal(err)
	}
	var operation any
	if stage != "event" {
		operation = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO audit_events
 (event_id,method,status,virtual_server,scope,direction,payload_state,config_revision,access_class,access_origin,
 operation_id,request_id,stage,actor_id,issuer,agent_key,subject,client_ip,reason,target,conversation_id,root_conversation_id,conversation_group_id,step_detail)
 VALUES($1,'payload-fixture',CASE WHEN $4='admission' THEN 'started' ELSE 'ok' END,'','virtual',$2,'captured',1,'resource','virtual',
 $3,$3,$4,'private-actor','private-issuer','private-key','private-subject','private-ip','private-reason','private-target','one','root','shared-group','{"method":"GET","dispatched":true,"httpStatus":403,"failedAt":"dispatch"}')`, id, direction, operation, stage); err != nil {
		t.Fatal(err)
	}
	insertFixturePayload(t, a, id)
	var epoch, resource string
	if err := a.pool.QueryRow(ctx, `INSERT INTO audit_resource_epochs(resource_kind,resource_id,owner_team_id,start_revision) VALUES('virtual_server',gen_random_uuid(),$1,1) RETURNING epoch_id::text,resource_id::text`, team).Scan(&epoch, &resource); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO audit_access_domains(event_id,domain_kind,resource_kind,resource_id,owner_team_id,epoch_id) VALUES($1,'consumer','virtual_server',$2,$3,$4)`, id, resource, team, epoch); err != nil {
		t.Fatal(err)
	}
	return id
}
func TestAuditMetadataVisibilityAndEventCapabilities(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	tok, id := payloadReader(t, a)
	const teamA = "11111111-1111-1111-1111-111111111111"
	const teamB = "22222222-2222-2222-2222-222222222222"
	req := visibilityEvent(t, a, teamA, "request", "admission")
	resp := visibilityEvent(t, a, teamA, "response", "event")
	hidden := visibilityEvent(t, a, teamB, "response", "outcome") // newest hidden row cannot consume page slots
	payloadGrant(t, a, id, []string{"audit.events.read", "audit.payloads.request.read"}, "team", teamA, nil)

	hdr := map[string]string{"Authorization": "Bearer " + tok}
	for query, want := range map[string]float64{"page=1": 2, "page=1&groupBy=operation": 2, "page=1&groupBy=conversation": 1, "page=1&eventId=" + hidden: 0, "page=1&eventId=" + resp: 1} {
		code, _, result := a.do("GET", "/api/v1/audit-events?"+query, nil, hdr)
		data, _ := json.Marshal(result)
		if code != 200 || result["total"] != want || strings.Contains(string(data), hidden) || strings.Contains(string(data), "private-") {
			t.Fatalf("numbered visibility %s: %s", query, data)
		}
	}
	code, _, grouped := a.do("GET", "/api/v1/audit-events?groupBy=operation", nil, hdr)
	data, _ := json.Marshal(grouped)
	if code != 200 || grouped["total"] != nil || len(grouped["items"].([]any)) != 2 || strings.Contains(string(data), hidden) || strings.Contains(string(data), "private-") {
		t.Fatalf("cursor visibility: %s", data)
	}
	code, h, page := a.do("GET", "/api/v1/audit-events?limit=1", nil, hdr)
	if code != 200 || h.Get("Cache-Control") != "no-store" {
		t.Fatal(code, page, h)
	}
	items := page["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["eventId"] != resp || page["nextCursor"] == nil {
		t.Fatal("filter after pagination", page)
	}
	first := items[0].(map[string]any)
	step, ok := first["step"].(map[string]any)
	if !ok || step["method"] != "GET" || step["httpStatus"] != nil || step["failedAt"] != nil {
		t.Fatal("step visibility", step)
	}
	for _, key := range []string{"Access", "access", "Domains", "domains", "actorId", "issuer", "agentKey", "subject", "clientIp", "reason", "target"} {
		if _, exists := first[key]; exists {
			t.Fatal("sensitive metadata delivered", key, first)
		}
	}
	caps := first["capabilities"].(map[string]any)
	if caps["canReadMetadata"] != true || caps["canReadIdentities"] != false || caps["canReadResponsePayload"] != false {
		t.Fatal(caps)
	}
	_, _, second := a.do("GET", "/api/v1/audit-events?limit=1&cursor="+page["nextCursor"].(string), nil, hdr)
	next := second["items"].([]any)[0].(map[string]any)
	if next["eventId"] != req || next["capabilities"].(map[string]any)["canReadRequestPayload"] != true || second["nextCursor"] != nil {
		t.Fatal(second)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), hidden) || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "private-message") {
		t.Fatal("list leaked hidden metadata/payload", string(raw))
	}
	for _, filter := range []string{"actorId=private-actor", "subject=private-subject", "agentKey=private-key"} {
		code, _, _ = a.do("GET", "/api/v1/audit-events?"+filter, nil, hdr)
		if code != 403 {
			t.Fatal("identity filter oracle", filter, code)
		}
	}
	_, _, groups := a.do("GET", "/api/v1/audit-events?groupBy=conversation", nil, hdr)
	group := groups["items"].([]any)[0].(map[string]any)
	if group["records"] != float64(2) {
		t.Fatal("group counts included hidden rows", group)
	}
	if _, exists := group["actorId"]; exists {
		t.Fatal("group identity leaked", group)
	}
	// An invisible outcome cannot change the reader's incomplete-operation view.
	_, _, incomplete := a.do("GET", "/api/v1/audit-events?incomplete=true", nil, hdr)
	pending := incomplete["items"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["eventId"] != req {
		t.Fatal("hidden outcome changed visible completeness", incomplete)
	}
	// Read-only permission for identities/details does not grant response bodies.
	if _, err := a.pool.Exec(ctx, `INSERT INTO authorization_role_permissions SELECT id,permission FROM authorization_roles CROSS JOIN (VALUES('audit.identities.read'),('audit.details.read')) AS p(permission) WHERE slug='payload-test'`); err != nil {
		t.Fatal(err)
	}
	_, _, allowed := a.do("GET", "/api/v1/audit-events?actorId=private-actor", nil, hdr)
	for _, row := range allowed["items"].([]any) {
		e := row.(map[string]any)
		if e["actorId"] != "private-actor" || e["reason"] != "private-reason" || e["capabilities"].(map[string]any)["canReadResponsePayload"] != false {
			t.Fatal("field permissions", e)
		}
	}
	controlPayloadRead(t, a, tok, resp, 404)
	if _, err := a.pool.Exec(ctx, `UPDATE authorization_assignments SET enabled=false`); err != nil {
		t.Fatal(err)
	}
	code, _, _ = a.do("GET", "/api/v1/audit-events", nil, hdr)
	if code != 403 {
		t.Fatal("metadata revoke not enforced", code)
	}
}

func TestAuditLegacyMetadataRequiresExplicitTenantGrant(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	tok, id := payloadReader(t, a)
	legacy := payloadEvent(t, a, "request")
	payloadGrant(t, a, id, []string{"audit.events.read"}, "tenant", nil, nil)

	hdr := map[string]string{"Authorization": "Bearer " + tok}
	_, _, page := a.do("GET", "/api/v1/audit-events", nil, hdr)
	for _, item := range page["items"].([]any) {
		if item.(map[string]any)["eventId"] == legacy {
			t.Fatal("legacy metadata granted implicitly")
		}
	}
	if _, err := a.pool.Exec(ctx, `INSERT INTO authorization_role_permissions SELECT id,'audit.legacy.events.read' FROM authorization_roles WHERE slug='payload-test'`); err != nil {
		t.Fatal(err)
	}
	_, _, page = a.do("GET", "/api/v1/audit-events", nil, hdr)
	found := false
	for _, item := range page["items"].([]any) {
		e := item.(map[string]any)
		if e["eventId"] == legacy {
			found = true
			if e["capabilities"].(map[string]any)["canReadPayload"] != false {
				t.Fatal("legacy metadata granted message")
			}
		}
	}
	if !found {
		t.Fatal("explicit legacy metadata missing")
	}
}
