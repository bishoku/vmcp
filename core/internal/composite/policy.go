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
