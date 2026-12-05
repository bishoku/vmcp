// Package composite holds the shared eligibility policy for REST dependencies.
package composite

import (
	"net/http"

	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

// Allowed is a prerequisite at binding and publication time. It grants no access.
func Allowed(op *restapi.PreparedOperation, plan invocation.Plan) bool {
	r := plan.Rule
	return op != nil && op.Definition.Enabled && op.Definition.Method == http.MethodGet && op.Definition.ReadOnly &&
		r.ReadOnly != nil && *r.ReadOnly && r.Identity == nil && r.StepUp == nil && len(r.ApprovalServices) == 0
}

// InScope uses stable team IDs. A composite without an owner team is tenant-wide.
// Package visibility only determines who may select that package.
func InScope(tenant, owner, targetTenant, targetOwner string) bool {
	return tenant != "" && tenant == targetTenant && (owner == "" || owner == targetOwner)
}

// Quota belongs to the REST provider, shared by all of its composite consumers.
type Quota struct {
	Concurrent int `json:"concurrent"`
	PerMinute  int `json:"perMinute"`
}

func (q Quota) Valid() bool {
	return q.Concurrent >= 1 && q.Concurrent <= 4096 && q.PerMinute >= 1 && q.PerMinute <= 1000000
}

type Target struct {
	OwnerTeam string
	Quota     Quota
}

// Source pins the selected package and mapping revision for an active publication.
// Missing source metadata must never be interpreted as tenant-wide ownership.
type Source struct {
	OwnerTeam string
	Digest    string
	Revision  int64
}
