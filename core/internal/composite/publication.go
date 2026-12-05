package composite

import (
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/toolschema"
)

// Keys use immutable resource IDs. Only the exposed name is local to a server.
type ToolKey struct{ Parent, Name string }
type OperationKey struct{ Target, Name string }
type PublicationKey struct{ Server, Exposed string }

// Ticket identifies a continuous, eligible publication. It is comparable and
// built once during snapshot loading. Never log the private binding digest.
type Ticket struct {
	PublicationKey
	ToolKey
	Tenant, DatabaseTenant                string
	ServerEpoch, ParentEpoch              string
	PluginID, Digest                      string
	ParentVersion, ParentSecurityRevision int64
	PluginRevision, SettingsRevision      int64
	GrantVersion                          int64
	AuthRequired                          bool
	Masking, Binding                      [32]byte
	SinceRevision                         int64
}

type Dependency struct {
	OperationKey
	Epoch                     string
	Version, SecurityRevision int64
	Quota                     Quota
	Prepared                  *restapi.PreparedDependency
}

type Plan struct {
	Ticket
	// Revision still fences artifact reads and every dispatch, including when
	// the worker receipt survives an unrelated configuration update.
	Revision      int64
	Settings      plugins.Settings
	Input, Output *toolschema.Compiled
	Dependencies  map[string]Dependency
}

// Catalog is immutable after snapshot construction. Pending plans are available
// to worker preparation only. Reverse indexes also retain invalid bindings.
type Catalog struct {
	Pending, Active map[PublicationKey]Plan
	ByTool          map[ToolKey][]PublicationKey
	ByPlugin        map[string][]ToolKey
	ByOperation     map[OperationKey][]ToolKey
	Invalid         map[ToolKey]string
}

// Continue reuses identity only across consecutive eligible snapshots. A removed,
// denied or changed publication must not regain an old pooled instance if it
// returns before the asynchronous worker manager notices the intermediate state.
func (p *Plan) Continue(previous Catalog) {
	old, ok := previous.Active[p.PublicationKey]
	if !ok {
		old, ok = previous.Pending[p.PublicationKey]
	}
	p.SinceRevision = p.Revision
	if !ok || old.Revision > p.Revision {
		return
	}
	candidate := p.Ticket
	candidate.SinceRevision = old.SinceRevision
	if candidate == old.Ticket {
		p.Ticket = candidate
	}
}
