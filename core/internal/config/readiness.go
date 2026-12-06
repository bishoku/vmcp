package config

import (
	"maps"

	"github.com/bishoku/vmcp/core/internal/composite"
)

// PrepareCatalogs finishes a new database snapshot. Retain the ordered,
// policy-filtered inputs only for servers with eligible composite publications.
// These private inputs are never used for routing or discovery directly.
func (s *Snapshot) PrepareCatalogs(ready func(composite.Ticket) bool) *Snapshot {
	affected := map[string]bool{}
	for k := range s.Publications.Pending {
		affected[k.Server] = true
	}
	s.catalogBases = map[string]VirtualServer{}
	for slug, v := range s.VirtualServers {
		if affected[v.AuditDomain.ResourceID] {
			s.catalogBases[slug] = v
			continue
		}
		s.VirtualServers[slug] = v.WithToolIndex().WithGuidance(s.Upstreams).WithPreparedMetadata()
	}
	if len(s.catalogBases) == 0 {
		return s
	}
	return s.WithReadiness(ready)
}

// WithReadiness rebuilds the local view within one confirmed revision. A nil
// result requests a full load for snapshots without retained publication inputs.
func (s *Snapshot) WithReadiness(ready func(composite.Ticket) bool) *Snapshot {
	if len(s.catalogBases) == 0 {
		return nil
	}
	next := *s
	next.VirtualServers = maps.Clone(s.VirtualServers)
	next.Publications.Active = map[composite.PublicationKey]composite.Plan{}
	next.Publications.Pending = map[composite.PublicationKey]composite.Plan{}
	next.CompositeSources = map[string]composite.Source{}
	for slug, base := range s.catalogBases {
		v := base
		v.Tools = nil
		v.Blocked = maps.Clone(base.Blocked)
		// Guidance appends local objects based on the currently visible tools.
		v.Catalog = base.Catalog[:len(base.Catalog):len(base.Catalog)]
		for _, t := range base.Tools {
			up := s.Upstreams[t.UpstreamID]
			if up.Kind == "composite_rest" {
				key := composite.PublicationKey{Server: v.AuditDomain.ResourceID, Exposed: t.Tool.Name}
				plan, ok := s.Publications.Pending[key]
				if !ok {
					plan, ok = s.Publications.Active[key]
				}
				if !ok || plan.Parent != t.UpstreamID || plan.Name != t.UpstreamName {
					continue
				}
				if ready == nil || !ready(plan.Ticket) {
					next.Publications.Pending[key] = plan
					if v.Blocked == nil {
						v.Blocked = map[string]string{}
					}
					v.Blocked[t.Tool.Name] = "composite runtime not ready"
					continue
				}
				next.Publications.Active[key] = plan
				next.CompositeSources[plan.Parent] = composite.Source{OwnerTeam: up.AuditDomain.OwnerTeamID, Digest: plan.Digest, Revision: plan.ParentVersion}
			}
			v.Tools = append(v.Tools, t)
		}
		next.VirtualServers[slug] = v.WithToolIndex().WithGuidance(s.Upstreams).WithPreparedMetadata()
	}
	return &next
}
