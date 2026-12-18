package controlplane_test

import (
	"strconv"
	"strings"
	"testing"
)

func ownershipRow(t *testing.T, a *api, family, slug string) map[string]any {
	t.Helper()
	for _, item := range a.want("GET", "/api/v1/"+family, nil, 200)["items"].([]any) {
		row := item.(map[string]any)
		if row["slug"] == slug {
			return row
		}
	}
	t.Fatal("missing " + slug)
	return nil
}

func TestOwnershipDeletion(t *testing.T) {
	a := setup(t)
	team := map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://example.com", "group": "crm"}
	project := map[string]any{"slug": "chat", "name": "Chat", "ownerTeam": "crm"}
	a.want("POST", "/api/v1/teams", team, 200)
	a.want("POST", "/api/v1/projects", project, 200)
	oldTeam := ownershipRow(t, a, "teams", "crm")
	oldProject := ownershipRow(t, a, "projects", "chat")
	teamTag := strconv.Quote(oldTeam["etag"].(string))
	projectTag := strconv.Quote(oldProject["etag"].(string))
	const tp = "/api/v1/teams/crm"
	const pp = "/api/v1/projects/chat"
	assignmentCall(t, a, 403, "DELETE", "/api/v1/projects/default", nil, projectTag)
	for _, match := range []string{"", "*"} {
		assignmentCall(t, a, 428, "DELETE", pp, nil, match)
	}
	assignmentCall(t, a, 412, "DELETE", pp, nil, teamTag)
	assignmentCall(t, a, 409, "DELETE", tp, nil, teamTag)
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "owned", "name": "Owned", "url": a.fixture.URL + "/mcp", "ownerTeam": "crm", "enabled": false}, 201)
	a.want("PUT", "/api/v1/virtual-servers/private-server", map[string]any{"name": "Private", "project": "chat", "enabled": false}, 201)
	conflict := assignmentCall(t, a, 409, "DELETE", pp, nil, projectTag)
	if strings.Contains(conflict["detail"].(string), "private-server") {
		t.Fatal(conflict)
	}
	doc := a.want("GET", "/api/v1/export", nil, 200)
	for _, family := range []string{"teams", "projects"} {
		for _, item := range doc[family].([]any) {
			if _, ok := item.(map[string]any)["etag"]; ok {
				t.Fatal("export leaked tag")
			}
		}
	}
	a.want("DELETE", "/api/v1/virtual-servers/private-server", nil, 204)
	assignmentCall(t, a, 204, "DELETE", pp, nil, projectTag)
	assignmentCall(t, a, 404, "DELETE", pp, nil, projectTag)
	assignmentCall(t, a, 409, "DELETE", tp, nil, teamTag)
	a.want("DELETE", "/api/v1/upstreams/owned", nil, 204)
	assignmentCall(t, a, 204, "DELETE", tp, nil, teamTag)
	var count int
	if err := a.pool.QueryRow(t.Context(), `SELECT count(*) FROM management_changes WHERE action='delete' AND resource_type IN ('team','project')`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	a.want("POST", "/api/v1/teams", oldTeam, 412)
	a.want("POST", "/api/v1/teams", team, 200)
	a.want("POST", "/api/v1/projects", oldProject, 412)
	a.want("POST", "/api/v1/projects", project, 200)
	for _, item := range []struct {
		path, tag string
		row       map[string]any
	}{{tp, teamTag, oldTeam}, {pp, projectTag, oldProject}} {
		assignmentCall(t, a, 412, "DELETE", item.path, nil, item.tag)
		a.want("POST", strings.TrimSuffix(item.path, "/"+item.row["slug"].(string)), item.row, 412)
	}
}

func TestOwnershipDeletionScope(t *testing.T) {
	a := setup(t)
	secret, tokenID := payloadReader(t, a)
	role := assignmentRole(t, a, "project-manager-test", "projects.read", "projects.manage")
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://example.com", "group": "crm"}, 200)
	a.want("POST", "/api/v1/projects", map[string]any{"slug": "owned", "name": "Owned", "ownerTeam": "crm"}, 200)
	a.want("POST", "/api/v1/projects", map[string]any{"slug": "other", "name": "Other"}, 200)
	var teamID, projectID string
	if err := a.pool.QueryRow(t.Context(), `SELECT owner_team_id::text,id::text FROM projects WHERE slug='owned'`).Scan(&teamID, &projectID); err != nil {
		t.Fatal(err)
	}
	grant := assignmentInput(role, tokenID, map[string]any{"kind": "team", "id": teamID})
	delete(grant, "captureScopes")
	assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", grant, "")
	tag := strconv.Quote(ownershipRow(t, a, "projects", "owned")["etag"].(string))
	headers := map[string]string{"Authorization": "Bearer " + secret, "If-Match": tag}
	const path = "/api/v1/projects/owned"
	checks := []any{}
	for _, target := range []string{"/projects/owned", "/projects/other", "/projects/default", "/teams/crm"} {
		checks = append(checks, map[string]any{"method": "DELETE", "path": target})
	}
	code, _, result := a.do("POST", "/api/v1/configuration-access", map[string]any{"checks": checks}, map[string]string{"Authorization": "Bearer " + secret})
	if code != 200 {
		t.Fatal(code, result)
	}
	for i, allowed := range result["allowed"].([]any) {
		if allowed != (i == 0) {
			t.Fatal(result)
		}
	}

	if code, _, out := a.do("DELETE", "/api/v1/projects/other", nil, headers); code != 403 {
		t.Fatal(code, out)
	}
	grant["scope"] = map[string]any{"kind": "project", "id": projectID}
	grant["enabled"] = false
	blocked := assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", grant, "")
	if code, _, out := a.do("DELETE", path, nil, headers); code != 409 {
		t.Fatal(code, out)
	}
	assignmentCall(t, a, 204, "DELETE", "/api/v1/role-assignments/"+blocked["id"].(string), nil, `"1"`)
	if code, _, out := a.do("DELETE", path, nil, headers); code != 204 {
		t.Fatal(code, out)
	}
	assignmentCall(t, a, 409, "DELETE", "/api/v1/teams/crm", nil, strconv.Quote(ownershipRow(t, a, "teams", "crm")["etag"].(string)))
}

func TestOwnershipDeletionPreservesAuditPins(t *testing.T) {
	a, before, _ := controlAuditFixture(t)
	_, tokenID := payloadReader(t, a)
	role := assignmentRole(t, a, "history-reader", "audit.events.read")
	var projectID string
	if err := a.pool.QueryRow(t.Context(), "SELECT id::text FROM projects WHERE slug='product'").Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	grant := assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", assignmentInput(role, tokenID, map[string]any{"kind": "project", "id": projectID}), "")
	a.want("POST", "/api/v1/projects", map[string]any{"slug": "product", "name": "Product", "ownerTeam": "after", "version": 1}, 200)
	a.want("PATCH", "/api/v1/upstreams/crm", map[string]any{"ownerTeam": "after"}, 200)
	tag := strconv.Quote(ownershipRow(t, a, "teams", "before")["etag"].(string))
	assignmentCall(t, a, 204, "DELETE", "/api/v1/teams/before", nil, tag)
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "before", "name": "Replacement", "issuer": "https://idp", "group": "before"}, 200)
	var preserved bool
	if err := a.pool.QueryRow(t.Context(), `SELECT EXISTS (
 SELECT 1 FROM authorization_assignments a JOIN audit_resource_epochs e ON e.owner_team_id=a.owner_team_id AND e.project_id=a.scope_id
 WHERE a.id=$1 AND a.owner_team_id=$2 AND e.end_revision IS NOT NULL
 AND a.owner_team_id<>(SELECT id FROM teams WHERE slug='before'))`, grant["id"], before).Scan(&preserved); err != nil || !preserved {
		t.Fatal(preserved, err)
	}
}

func TestOwnershipDeletionRollbackAndPrune(t *testing.T) {
	a := setup(t)
	a.want("POST", "/api/v1/projects", map[string]any{"slug": "pending", "name": "Pending"}, 200)
	doc := a.want("GET", "/api/v1/export", nil, 200)
	delete(doc, "projects")
	a.want("POST", "/api/v1/apply?prune=true", doc, 200)
	row := ownershipRow(t, a, "projects", "pending")
	match := strconv.Quote(row["etag"].(string))
	if _, err := a.pool.Exec(t.Context(), `CREATE FUNCTION reject_deletion_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.stage='mutation' THEN RAISE EXCEPTION 'mutation rejected'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_deletion_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION reject_deletion_audit()`); err != nil {
		t.Fatal(err)
	}
	revision := func() int64 {
		var rev int64
		if err := a.pool.QueryRow(t.Context(), "SELECT revision FROM config_revision").Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	before := revision()
	assignmentCall(t, a, 503, "DELETE", "/api/v1/projects/pending", nil, match)
	if revision() != before || ownershipRow(t, a, "projects", "pending")["etag"] != row["etag"] {
		t.Fatal("failed deletion changed state")
	}
	if _, err := a.pool.Exec(t.Context(), "DROP TRIGGER reject_deletion_audit ON audit_events"); err != nil {
		t.Fatal(err)
	}
	assignmentCall(t, a, 204, "DELETE", "/api/v1/projects/pending", nil, match)
	if revision() <= before {
		t.Fatal("missing deletion revision")
	}
}

func TestOwnershipDeletionRefreshesMembership(t *testing.T) {
	a, idp := claimSessionAPI(t)
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": idp.URL(), "group": "members"}, 200)
	cookie := claimSessionCookie(t, a, idp.URL(), "team", map[string]any{"groups": []any{"members"}}, true)
	grant := map[string]any{"roleId": assignmentRole(t, a, "independent-reader", "upstreams.read"), "principal": map[string]any{"kind": "oidc", "issuer": idp.URL(), "id": "browser-user"}, "scope": map[string]any{"kind": "tenant"}, "enabled": true}
	assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", grant, "")
	headers := cookieHeaders(cookie)
	if code, _, me := a.do("GET", "/api/v1/me", nil, headers); code != 200 || me["teamMember"] != true {
		t.Fatal(code, me)
	}
	tag := strconv.Quote(ownershipRow(t, a, "teams", "crm")["etag"].(string))
	assignmentCall(t, a, 204, "DELETE", "/api/v1/teams/crm", nil, tag)
	if code, _, me := a.do("GET", "/api/v1/me", nil, headers); code != 200 || me["teamMember"] != false {
		t.Fatal(code, me)
	}
	if code, _, out := a.do("GET", "/api/v1/upstreams", nil, headers); code != 200 {
		t.Fatal(code, out)
	}
}

func TestOwnershipConcurrentDeleteAndEdit(t *testing.T) {
	a := setup(t)
	a.want("POST", "/api/v1/projects", map[string]any{"slug": "race", "name": "Race"}, 200)
	row := ownershipRow(t, a, "projects", "race")
	row["name"] = "Edited"
	done := make(chan int, 1)
	go func() {
		code, _, _ := a.do("POST", "/api/v1/projects", row, nil)
		done <- code
	}()
	code, _, out := a.do("DELETE", "/api/v1/projects/race", nil, map[string]string{"If-Match": strconv.Quote(row["etag"].(string))})
	edit := <-done
	if !(code == 204 && edit == 412 || code == 412 && edit == 200) {
		t.Fatal(code, edit, out)
	}
	var exists bool
	if err := a.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM projects WHERE slug='race')").Scan(&exists); err != nil || exists != (edit == 200) {
		t.Fatal(exists, err)
	}
}
