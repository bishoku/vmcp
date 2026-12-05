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

// Ticket identifies exactly the plan a worker acknowledged. A new configuration
// revision requires reconfirmation, but does not require recompiling the artifact.
type Ticket struct {
	PublicationKey
	ToolKey
	ServerEpoch, ParentEpoch, PluginID, Digest string
	Revision, ParentVersion, SettingsRevision  int64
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
