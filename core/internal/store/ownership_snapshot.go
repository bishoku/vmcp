package store

import "github.com/bishoku/vmcp/core/internal/config"

// Build publication decisions from live ownership in the same repeatable-read
// transaction as the tool mappings. Historical audit domains never grant access.
type snapshotOwnership struct {
	owners   map[string]string // managed upstream ID -> team
	bySlug   map[string]string
	projects map[string]string // virtual server slug -> project owner
}

func newSnapshotOwnership() snapshotOwnership {
	return snapshotOwnership{owners: map[string]string{}, bySlug: map[string]string{}, projects: map[string]string{}}
}
func (o snapshotOwnership) addUpstream(id, slug, owner string) {
	o.bySlug[slug] = id
	if owner != "" {
		o.owners[id] = owner
	}
}

// The grant is joined by server ID, upstream ID and original tool name.
// It grants only that tool. Catalog objects and instructions require ownership.
func (o snapshotOwnership) allowTool(server, upstream, grant string) bool {
	return ownerAllowsTool(o.owners[upstream], o.projects[server], grant)
}
func ownerAllowsTool(owner, team, grant string) bool {
	return owner == "" || grant == "approved" || (owner == team && grant != "revoked" && grant != "rejected")
}

func (o snapshotOwnership) filterCatalog(v config.VirtualServer) config.VirtualServer {
	if len(o.owners) == 0 {
		return v
	}
	team := o.projects[v.Slug]
	visible := func(id string) bool { owner := o.owners[id]; return owner == "" || owner == team }
	catalog := make([]config.VirtualCatalogObject, 0, len(v.Catalog))
	for _, c := range v.Catalog {
		if visible(c.UpstreamID) {
			catalog = append(catalog, c)
		}
	}
	v.Catalog = catalog
	instructions := make([]string, 0, len(v.Guidance.UpstreamInstructions))
	for _, slug := range v.Guidance.UpstreamInstructions {
		if id, ok := o.bySlug[slug]; ok && visible(id) {
			instructions = append(instructions, slug)
		}
	}
	v.Guidance.UpstreamInstructions = instructions
	return v
}
