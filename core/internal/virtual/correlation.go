package virtual

import (
	"encoding/json"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/correlation"
)

// Only the verified immutable credential ID selects a mapping. Metadata never selects its own profile.
func callerCorrelation(snap *config.Snapshot, owner Owner, meta json.RawMessage) correlation.IDs {
	switch owner.Mode {
	case "oauth":
		for _, binding := range snap.Bindings {
			if binding.ID == owner.CredentialID {
				return binding.AuditCorrelation.Extract(meta, owner.CredentialID)
			}
		}
	case "agent-key":
		for _, key := range snap.AgentKeys {
			if key.ID == owner.CredentialID {
				return key.AuditCorrelation.Extract(meta, owner.CredentialID)
			}
		}
	}
	return correlation.IDs{}
}
