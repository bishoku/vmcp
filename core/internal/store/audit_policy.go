package store

import (
	"context"
	"slices"
	"strings"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
)

type auditPolicyKey struct{}
type auditPolicy struct {
	policy authz.Policy
	who    authz.Principal
}

func WithAuditPolicy(ctx context.Context, p authz.Policy, who authz.Principal) context.Context {
	return context.WithValue(ctx, auditPolicyKey{}, auditPolicy{p, who})
}

func (p auditPolicy) tenantGrant(permission string) bool {
	return p.policy.Decide(authz.Request{Principal: p.who, Permission: permission, Audit: true, Resource: authz.Resource{Kind: "tenant", Tenant: p.policy.Tenant}}).Allowed
}

// Apply persisted access before pagination and grouping. Only metadata
// permissions are supported here. Payload authorization also needs direction.
func (args *queryArgs) auditPermissionSQL(reader auditPolicy, permission, alias string) string {
	p, who := reader.policy, reader.who
	if alias != "audit_events" && alias != "o" {
		return "FALSE"
	}

	if p.Validate() != nil {
		return "FALSE"
	}
	spec, ok := authz.Lookup(permission)
	if !ok {
		return "FALSE"
	}
	domainWhere := "d.event_id=" + alias + ".event_id AND d.domain_kind IN ('consumer','target')"
	if reader.tenantGrant(permission) {
		// Avoid hashing every domain for a small page.
		exists := "EXISTS(SELECT 1 FROM audit_access_domains d WHERE " + domainWhere + " OFFSET 0)"
		classes := "(" + alias + ".access_class='resource' AND " + exists + ") OR (" + alias + ".access_class='tenant' AND NOT " + exists + ")"
		if reader.tenantGrant("audit.legacy.events.read") {
			classes += " OR " + alias + ".access_class='legacy'"
		}
		return "(" + alias + ".tenant_id=" + args.bind(p.Tenant) + " AND (" + classes + "))"
	}
	var domains []string
	for _, a := range p.Assignments {
		if !a.Enabled || a.MappingID != "" || a.Principal != who || !slices.Contains(spec.Scopes, a.Scope.Kind) {
			continue
		}
		grant := false
		for _, r := range p.Roles {
			if r.ID == a.RoleID && slices.Contains(r.Permissions, permission) {
				grant = true
			}
		}
		if !grant {
			continue
		}
		match := "FALSE"
		switch a.Scope.Kind {
		case "team":
			if audit.ValidID(a.Scope.ID) {
				match = "d.owner_team_id=" + args.bind(a.Scope.ID) + "::uuid"
			} else {
				match = "COALESCE(d.owner_team_id::text,'')=" + args.bind(a.Scope.ID)
			}
		case "project":
			match = "d.project_id::text=" + args.bind(a.Scope.ID) + " AND COALESCE(d.owner_team_id::text,'')=" + args.bind(a.Scope.OwnerTeam)
		case "unmanaged":
			match = "d.owner_team_id IS NULL"
		case "upstream", "virtual_server":
			if a.Scope.Epoch != "" {
				match = "d.resource_kind=" + args.bind(a.Scope.Kind) + " AND d.resource_id::text=" + args.bind(a.Scope.ID) + " AND d.epoch_id::text=" + args.bind(a.Scope.Epoch)
			}
		}
		domains = append(domains, "("+match+")")
	}
	if len(domains) == 0 {
		return "FALSE"
	}
	match := "(" + strings.Join(domains, " OR ") + ")"
	// A positive match lets the planner start with a rare team. It is only
	// a candidate. Reject every event with even one uncovered or NULL domain.
	return "(" + alias + ".tenant_id=" + args.bind(p.Tenant) + " AND " + alias + ".access_class='resource'" +
		" AND EXISTS(SELECT 1 FROM audit_access_domains d WHERE " + domainWhere + " AND " + match + ")" +
		" AND NOT EXISTS(SELECT 1 FROM audit_access_domains d WHERE " + domainWhere + " AND " + match + " IS NOT TRUE OFFSET 0))"
}
