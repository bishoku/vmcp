package controlplane_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/controlplane"
)

func TestChangeRequests(t *testing.T) {
	a := setup(t, func(s *controlplane.Server) { s.Store.ChangeManagement = true })
	call := func(want int, m, path string, b any, h map[string]string) map[string]any {
		t.Helper()
		got, _, v := a.do(m, "/api/v1/"+path, b, h)
		if got != want {
			t.Fatalf("%s %s got %d want %d %v", m, path, got, want, v)
		}
		return v
	}
	reviewer := call(201, "POST", "admin-tokens", map[string]string{"slug": "review", "scope": "admin"}, nil)
	auth := map[string]string{"Authorization": "Bearer " + reviewer["token"].(string)}
	body := map[string]any{"slug": "demo", "name": "Demo", "url": a.fixture.URL, "headers": map[string]string{"Authorization": "secret-value"}}
	headers := map[string]string{"X-VMCP-Apply-At": time.Now().Add(time.Hour).Format(time.RFC3339), "X-VMCP-Change-Reason": base64.StdEncoding.EncodeToString([]byte("Test"))}
	revision := func() int64 {
		var v int64
		if err := a.pool.QueryRow(context.Background(), "SELECT revision FROM config_revision").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := revision()
	call(200, "POST", "upstreams", body, map[string]string{"X-VMCP-Change-Preview": "true"})
	v := call(202, "POST", "upstreams", body, headers)
	id := v["id"].(string)
	path := "change-requests/" + id
	detail := call(200, "GET", path, nil, auth)
	raw, _ := json.Marshal(detail)
	if strings.Contains(string(raw), "secret-value") {
		t.Fatal("credential exposed")
	}
	call(409, "POST", "upstreams", body, headers)
	approve := map[string]any{"action": "approve"}
	if call(200, "GET", path, nil, nil)["canApprove"] != true {
		t.Fatal("bootstrap token cannot approve its own request")
	}
	call(200, "POST", path+"/decision", approve, nil)
	call(404, "GET", "upstreams/demo", nil, nil)
	if revision() != before {
		t.Fatal("pending write changed revision")
	}
	ctx := context.Background()
	if _, err := a.pool.Exec(ctx, "UPDATE change_requests SET apply_at=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { a.control.ApplyDueChanges(ctx) })
	}
	wg.Wait()
	detail = call(200, "GET", path, nil, auth)
	if detail["status"] != "applied" || len(detail["events"].([]any)) != 3 {
		t.Fatal(detail)
	}
	call(200, "GET", "upstreams/demo", nil, nil)
	patch := map[string]string{"name": "New name"}
	v = call(202, "PATCH", "upstreams/demo", patch, headers)
	path = "change-requests/" + v["id"].(string) + "/decision"
	call(200, "POST", path, approve, auth)
	a.control.Store.ChangeManagement = false
	call(409, "PATCH", "upstreams/demo", patch, nil)
	call(200, "POST", path, map[string]string{"action": "cancel"}, nil)
	a.control.Store.ChangeManagement = true
	headers["X-VMCP-Apply-At"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	v = call(202, "PATCH", "upstreams/demo", patch, headers)
	path = "change-requests/" + v["id"].(string) + "/decision"
	call(409, "POST", path, approve, auth)
	approve["confirmImmediate"] = true
	call(200, "POST", path, approve, auth)
	if call(200, "GET", "upstreams/demo", nil, nil)["name"] != "New name" {
		t.Fatal("late approval did not apply")
	}
}

func TestScopedChanges(t *testing.T) {
	a := setup(t)
	for _, slug := range []string{"crm", "other"} {
		a.expect(201, "POST", "/api/v1/upstreams", map[string]any{"slug": slug, "name": slug, "url": a.fixture.URL, "headers": map[string]string{"Authorization": "Bearer up-secret"}})
	}
	a.expect(200, "POST", "/api/v1/upstreams/crm/refresh-tools", nil)
	a.expect(201, "POST", "/api/v1/virtual-servers", map[string]any{"slug": "consumer", "name": "Consumer", "tools": []any{map[string]string{"upstream": "crm", "tool": "echo"}}})
	_, impact := a.expect(200, "GET", "/api/v1/upstreams/crm/impact", nil)
	if len(impact["items"].([]any)) != 1 {
		t.Fatal(impact)
	}
	var crm string
	if err := a.pool.QueryRow(context.Background(), "SELECT id::text FROM upstreams WHERE slug='crm'").Scan(&crm); err != nil {
		t.Fatal(err)
	}
	restricted := func(slug string, permissions ...string) map[string]string {
		role := assignmentRole(t, a, slug, permissions...)
		grant := map[string]any{"roleIds": []string{role}, "scope": map[string]string{"kind": "upstream", "id": crm}, "enabled": true}
		_, tok := a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": slug, "scope": "read", "assignments": []any{grant}, "roleVersions": map[string]int{role: 1}})
		return map[string]string{"Authorization": "Bearer " + tok["token"].(string)}
	}
	reader := restricted("read-crm", "upstreams.read")
	manager := restricted("manage-crm", "change_requests.manage")
	editor := restricted("edit-crm", "upstreams.update", "upstreams.read", "change_requests.manage")
	a.control.Store.ChangeManagement = true
	call := func(want int, m, path string, b any, h map[string]string) map[string]any {
		t.Helper()
		got, _, v := a.do(m, "/api/v1/"+path, b, h)
		if got != want {
			t.Fatalf("%s %s got %d want %d %v", m, path, got, want, v)
		}
		return v
	}
	if call(200, "GET", "me", nil, manager)["manageChanges"] != true {
		t.Fatal("missing permission")
	}
	patch := map[string]string{"name": "Revised"}
	for _, h := range []map[string]string{nil, {"X-VMCP-Change-Reason": "ICAg", "X-VMCP-Apply-At": time.Now().Format(time.RFC3339)}, {"X-VMCP-Change-Reason": "dGVzdA=="}} {
		call(422, "PATCH", "upstreams/crm", patch, h)
	}
	hdr := map[string]string{"X-VMCP-Apply-At": time.Now().Add(time.Hour).Format(time.RFC3339), "X-VMCP-Change-Reason": "dGVzdA=="}
	for k, v := range hdr {
		editor[k] = v
	}
	first := call(202, "PATCH", "upstreams/crm", patch, editor)["id"].(string)
	second := call(202, "PATCH", "upstreams/other", patch, hdr)["id"].(string)
	vs := call(202, "PATCH", "virtual-servers/consumer", patch, hdr)["id"].(string)
	for _, id := range []string{second, vs} {
		call(404, "GET", "change-requests/"+id, nil, manager)
	}
	call(403, "GET", "change-requests", nil, reader)
	for _, list := range []map[string]any{call(200, "GET", "change-requests", nil, manager), call(200, "GET", "change-requests?kind=upstream&slug=crm&status=open", nil, reader)} {
		if len(list["items"].([]any)) != 1 {
			t.Fatal(list)
		}
	}
	decision := "change-requests/" + first + "/decision"
	cancel := map[string]string{"action": "cancel"}
	call(403, "POST", decision, cancel, reader)
	own := call(200, "GET", "change-requests/"+first, nil, editor)
	if own["canManage"] != true || own["canApprove"] != false {
		t.Fatal("restricted token must not be able to self-approve", own)
	}
	call(403, "POST", decision, map[string]string{"action": "approve"}, editor)
	call(200, "POST", decision, map[string]string{"action": "approve", "externalReference": "review-1"}, manager)
	call(200, "POST", decision, cancel, editor)
	replacement := call(202, "PATCH", "upstreams/crm", patch, editor)
	call(200, "POST", "change-requests/"+replacement["id"].(string)+"/decision", map[string]string{"action": "reject"}, manager)
	revoked := call(202, "PATCH", "upstreams/crm", patch, editor)
	closed := "change-requests/" + revoked["id"].(string)
	call(200, "POST", closed+"/decision", map[string]string{"action": "approve"}, manager)
	call(200, "POST", "admin-tokens/edit-crm/revoke", nil, nil)
	if _, err := a.pool.Exec(t.Context(), "UPDATE change_requests SET apply_at=now() WHERE id=$1", revoked["id"]); err != nil {
		t.Fatal(err)
	}
	a.control.ApplyDueChanges(t.Context())
	if call(200, "GET", closed, nil, manager)["status"] != "failed" {
		t.Fatal("revoked token was allowed to apply")
	}
	if call(200, "GET", "upstreams/crm", nil, nil)["name"] != "crm" {
		t.Fatal("revoked requester changed configuration")
	}
	call(409, "POST", "apply", map[string]any{"upstreams": []any{map[string]string{"slug": "other", "url": a.fixture.URL}}}, nil)
}

func TestChangeAdminAndCancellationRace(t *testing.T) {
	a, idp := claimSessionAPI(t)
	a.control.Store.ChangeManagement = true
	ctx := context.Background()
	headers := cookieHeaders(claimSessionCookie(t, a, idp.URL(), "admin", map[string]any{}, false))
	headers["X-VMCP-CSRF"] = "1"
	headers["X-VMCP-Change-Reason"] = "dGVzdA=="
	headers["X-VMCP-Apply-At"] = time.Now().Add(time.Hour).Format(time.RFC3339)
	code, _, created := a.do("POST", "/api/v1/upstreams", map[string]string{"name": "Review", "slug": "review", "url": a.fixture.URL}, headers)
	if code != 202 {
		t.Fatalf("%d %v", code, created)
	}
	id := created["id"].(string)
	path := "/api/v1/change-requests/" + id + "/decision"
	code, _, result := a.do("POST", path, map[string]string{"action": "approve"}, headers)
	if code != 200 {
		t.Fatalf("%d %v", code, result)
	}
	if _, err := a.pool.Exec(ctx, "UPDATE change_requests SET apply_at=now() WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	a.control.Store.ChangeManagement = false
	var wg sync.WaitGroup
	wg.Go(func() { a.control.ApplyDueChanges(ctx) })
	code, _, _ = a.do("POST", path, map[string]string{"action": "cancel"}, headers)
	wg.Wait()
	a.control.ApplyDueChanges(ctx)
	_, detail := a.expect(200, "GET", "/api/v1/change-requests/"+id, nil)
	var count int
	if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM upstreams WHERE slug='review'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if !(code == 200 && count == 0 && detail["status"] == "cancelled" || code == 409 && count == 1 && detail["status"] == "applied") {
		t.Fatal(code, count, detail)
	}
}
