package store

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestAuditSQLVisibilityMatchesCentralPolicy(t *testing.T) {
	ctx := context.Background()
	url := testdb.New(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := Store{Pool: pool}
	const owner = "11111111-1111-1111-1111-111111111111"
	const other = "22222222-2222-2222-2222-222222222222"
	const project = "33333333-3333-3333-3333-333333333333"
	type fixture struct {
		id     string
		access authz.AuditPayload
	}
	var fixtures []fixture
	resource := func(kind, team, pid string) audit.AccessDomain {
		t.Helper()
		id, _ := audit.NewID()
		var epoch string
		if err := pool.QueryRow(ctx, `INSERT INTO audit_resource_epochs(resource_kind,resource_id,owner_team_id,project_id,start_revision) VALUES($1,$2,NULLIF($3,'')::uuid,NULLIF($4,'')::uuid,1) RETURNING epoch_id::text`, kind, id, team, pid).Scan(&epoch); err != nil {
			t.Fatal(err)
		}
		return audit.AccessDomain{Kind: "target", ResourceKind: kind, ResourceID: id, OwnerTeamID: team, ProjectID: pid, EpochID: epoch}
	}
	a := resource("virtual_server", owner, project)
	b := resource("virtual_server", other, project)
	up := resource("upstream", owner, "")
	unmanaged := resource("upstream", "", "")
	for _, domains := range [][]audit.AccessDomain{{a}, {b}, {up}, {unmanaged}, {a, b}, nil} {
		id, _ := audit.NewID()
		c := &audit.AccessContext{Tenant: "default", Classification: "resource", Origin: "test", Revision: 1, Domains: domains}
		if len(domains) == 0 {
			c.Classification = "tenant"
		}
		if err := audit.Persist(ctx, pool, audit.Event{EventID: id, Status: "ok", Access: c}); err != nil {
			t.Fatal(err)
		}
		access, err := s.AuditPayloadAccess(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, fixture{id, access})
	}
	legacyID, _ := audit.NewID()
	if err := audit.Persist(ctx, pool, audit.Event{EventID: legacyID, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	legacy, err := s.AuditPayloadAccess(ctx, legacyID)
	if err != nil {
		t.Fatal(err)
	}
	fixtures = append(fixtures, fixture{legacyID, legacy})
	who := authz.Principal{Kind: "oidc", Issuer: "https://idp", ID: "reader"}
	for _, scope := range []authz.Scope{{Kind: "tenant"}, {Kind: "team", ID: owner}, {Kind: "project", ID: project, OwnerTeam: owner}, {Kind: "project", ID: project, OwnerTeam: other}, {Kind: "virtual_server", ID: a.ResourceID, Epoch: a.EpochID}, {Kind: "virtual_server", ID: a.ResourceID}, {Kind: "unmanaged"}} {
		t.Run(scope.Kind+scope.ID+scope.OwnerTeam+scope.Epoch, func(t *testing.T) {
			p := authz.Policy{Tenant: "default", Revision: 1, Roles: []authz.Role{{ID: "role", Permissions: []string{"audit.events.read", "audit.legacy.events.read"}}}, Assignments: []authz.Assignment{{ID: "assignment", RoleID: "role", Principal: who, Scope: scope, Enabled: true}}}
			rows, _, err := s.Reader().ListAudit(WithAuditPolicy(ctx, p, who), AuditFilter{}, 200)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, row := range rows {
				got[row.EventID] = true
				access, err := s.AuditPayloadAccess(ctx, row.EventID)
				// JSON aggregation makes no promise about domain order.
				less := func(a, b authz.Resource) int { return strings.Compare(a.Epoch, b.Epoch) }
				slices.SortFunc(access.Domains, less)
				slices.SortFunc(row.Access.Domains, less)
				if err != nil || !reflect.DeepEqual(row.Access, access) {
					t.Fatalf("page and detail access differ for %s: %v", row.EventID, err)
				}
			}
			for _, f := range fixtures {
				want := p.CanReadAuditPermission(who, f.access, "audit.events.read")
				if got[f.id] != want {
					t.Fatalf("SQL and central policy disagree: %+v want %v", f.access, want)
				}
			}
		})
	}
}

func TestAuditConversationHeadsRespectVisibilityAndCursor(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reader := (&Store{Pool: pool}).Reader()
	who := authz.Principal{Kind: "oidc", Issuer: "https://idp", ID: "reader"}
	const team = "11111111-1111-1111-1111-111111111111"
	const other = "22222222-2222-2222-2222-222222222222"
	policy := authz.Policy{Tenant: "default", Revision: 1, Roles: []authz.Role{
		{ID: "metadata", Permissions: []string{"audit.events.read"}},
		{ID: "identity", Permissions: []string{"audit.identities.read"}},
	}, Assignments: []authz.Assignment{
		{ID: "all", RoleID: "metadata", Principal: who, Scope: authz.Scope{Kind: "tenant"}, Enabled: true},
		{ID: "team", RoleID: "identity", Principal: who, Scope: authz.Scope{Kind: "team", ID: team}, Enabled: true},
	}}
	insert := func(group, owner, status string) int64 {
		t.Helper()
		var id int64
		err := pool.QueryRow(ctx, `WITH epoch AS (
 INSERT INTO audit_resource_epochs(resource_kind,resource_id,owner_team_id,start_revision)
 VALUES('virtual_server',gen_random_uuid(),$1,1) RETURNING *
 ), event AS (
 INSERT INTO audit_events(virtual_server,method,status,conversation_group_id,actor_id,access_class,access_origin,config_revision)
 VALUES('vs','tools/call',$2,$3,'actor','resource','virtual',1) RETURNING id,event_id
 ), domain AS (
 INSERT INTO audit_access_domains(event_id,domain_kind,resource_kind,resource_id,owner_team_id,epoch_id)
 SELECT event_id,'consumer',resource_kind,resource_id,owner_team_id,epoch_id FROM event CROSS JOIN epoch
 ) SELECT id FROM event`, owner, status, group).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	insert("a", other, "ok")
	b := insert("b", team, "ok")
	a := insert("a", team, "ok")
	insert("b", other, "error")
	insert("", team, "ok")
	scoped := WithAuditPolicy(ctx, policy, who)
	page, more, err := reader.ListAuditConversations(scoped, AuditFilter{Status: "ok"}, 1)
	if err != nil || !more || len(page) != 1 || page[0].LastID != a || page[0].Records != 2 || page[0].ActorID != "" {
		t.Fatalf("first: %+v %v %v", page, more, err)
	}
	page, more, err = reader.ListAuditConversations(scoped, AuditFilter{Status: "ok", BeforeID: a}, 1)
	if err != nil || more || len(page) != 1 || page[0].LastID != b || page[0].Records != 1 || page[0].ActorID != "actor" {
		t.Fatalf("second: %+v %v %v", page, more, err)
	}
	total, err := reader.CountAudit(scoped, AuditFilter{Status: "ok"}, true)
	if err != nil || total != 2 {
		t.Fatalf("conversation count %d: %v", total, err)
	}
	numbered, _, err := reader.ListAuditConversations(scoped, AuditFilter{Status: "ok", Offset: 1}, 1)
	if err != nil || len(numbered) != 1 || numbered[0].LastID != b {
		t.Fatalf("numbered page %+v: %v", numbered, err)
	}
	exact := AuditFilter{ConversationGroupID: "a", Status: "ok"}
	page, more, err = reader.ListAuditConversations(scoped, exact, 1)
	if err != nil || more || len(page) != 1 || page[0].LastID != a || page[0].Records != 2 || page[0].ActorID != "" {
		t.Fatalf("exact group: %+v %v %v", page, more, err)
	}
	exact.BeforeID = a
	page, more, err = reader.ListAuditConversations(scoped, exact, 1)
	if err != nil || more || len(page) != 0 {
		t.Fatalf("exact group after cursor: %+v %v %v", page, more, err)
	}
	// The newer hidden row cannot move b ahead of a or suppress its identity.
	policy.Assignments[0].Scope = authz.Scope{Kind: "team", ID: team}
	page, more, err = reader.ListAuditConversations(WithAuditPolicy(ctx, policy, who), AuditFilter{}, 2)
	if err != nil || more || len(page) != 2 || page[0].LastID != a || page[1].LastID != b || page[0].Records != 1 || page[1].ActorID != "actor" {
		t.Fatalf("scoped: %+v %v %v", page, more, err)
	}
	visible := WithAuditPolicy(ctx, policy, who)
	count, err := reader.CountAudit(visible, AuditFilter{}, false)
	if err != nil || count != 3 {
		t.Fatalf("authorized count %d: %v", count, err)
	}
	records, _, err := reader.ListAudit(visible, AuditFilter{Offset: 1}, 1)
	if err != nil || len(records) != 1 || records[0].ID != a {
		t.Fatalf("authorized offset %+v: %v", records, err)
	}
	// A fresh policy without the identity grant must redact old events too.
	policy.Assignments[1].Enabled = false
	revoked := WithAuditPolicy(ctx, policy, who)
	page, more, err = reader.ListAuditConversations(revoked, AuditFilter{}, 2)
	if err != nil || more || len(page) != 2 || page[0].ActorID != "" || page[1].ActorID != "" {
		t.Fatalf("revoked identity: %+v %v %v", page, more, err)
	}
	page, more, err = reader.ListAuditConversations(revoked, AuditFilter{ActorID: "actor"}, 2)
	if err != nil || more || len(page) != 0 {
		t.Fatalf("identity filter after revocation: %+v %v %v", page, more, err)
	}
}

func TestAuditOperationIndexPreservesLifecycleAndRepeatedFacts(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const root = "11111111-1111-1111-1111-111111111111"
	const child = "22222222-2222-2222-2222-222222222222"
	const insert = `INSERT INTO audit_events(virtual_server,method,status,stage,operation_id,parent_operation_id,request_id,conversation_group_id)
 VALUES('vs','test',CASE WHEN $1::text='admission' THEN 'started' ELSE 'ok' END,$1,$2,$3,gen_random_uuid(),'linked')`
	for _, stage := range []string{"admission", "outcome", "event", "mutation"} {
		for i := 0; i < 2; i++ {
			_, err = pool.Exec(ctx, insert, stage, root, nil)
			duplicate := i == 1 && (stage == "admission" || stage == "outcome")
			if duplicate {
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != "23505" {
					t.Fatalf("%s duplicate: %v", stage, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = pool.Exec(ctx, insert, "mutation", child, root); err != nil {
		t.Fatal(err)
	}
	reader := (&Store{Pool: pool}).Reader()
	grouped, total, err := reader.AuditOperationPage(ctx, AuditFilter{Method: "test"}, 1)
	if err != nil || total != 1 || len(grouped) != 7 {
		t.Fatalf("operation page %d events, total %d: %v", len(grouped), total, err)
	}
	grouped, total, err = reader.AuditOperationPage(ctx, AuditFilter{Offset: 1}, 1)
	if err != nil || total != 1 || len(grouped) != 0 {
		t.Fatalf("empty page %d events, total %d: %v", len(grouped), total, err)
	}
	rows, more, err := (&Store{Pool: pool}).Reader().ListAudit(ctx, AuditFilter{OperationID: root}, 10)
	if err != nil || more || len(rows) != 7 || rows[0].OperationID == nil || *rows[0].OperationID != child {
		t.Fatalf("linked count=%d more=%v err=%v", len(rows), more, err)
	}
	groups, more, err := (&Store{Pool: pool}).Reader().ListAuditConversations(ctx, AuditFilter{OperationID: root, Stage: "mutation"}, 1)
	if err != nil || more || len(groups) != 1 || groups[0].Records != 3 {
		t.Fatalf("linked mutations: %+v %v %v", groups, more, err)
	}
	// A foreign legacy row cannot bridge the operation graph, classify local
	// activity or make a local admission appear complete.
	const bridge = "33333333-3333-3333-3333-333333333333"
	const leaf = "44444444-4444-4444-4444-444444444444"
	_, err = pool.Exec(ctx, `INSERT INTO audit_events(tenant_id,virtual_server,method,status,stage,scope,operation_id,parent_operation_id,request_id) VALUES
 ('foreign','vs','test','ok','event','virtual',$1,$2,gen_random_uuid()),
 ('default','vs','test','started','admission','upstream',$3,$1,gen_random_uuid()),
 ('foreign','vs','test','ok','outcome','upstream',$3,NULL,gen_random_uuid())`, bridge, root, leaf)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		f    AuditFilter
		want int
	}{
		{AuditFilter{OperationID: root}, 7}, {AuditFilter{Activity: "virtual"}, 0}, {AuditFilter{Incomplete: true}, 1},
	} {
		rows, _, err := (&Store{Pool: pool}).Reader().ListAudit(ctx, tc.f, 10)
		if err != nil || len(rows) != tc.want {
			t.Fatalf("filter %+v count=%d err=%v", tc.f, len(rows), err)
		}
	}

}
