package store

import (
	"testing"

	"github.com/bishoku/vmcp/core/internal/config"
)

func TestSnapshotOwnershipBoundaries(t *testing.T) {
	o := newSnapshotOwnership()
	o.addUpstream("shared-id", "")
	o.addUpstream("local-id", "team")
	o.addUpstream("other-id", "another")
	o.projects["chat"] = "team"
	for _, tc := range []struct {
		up, grant string
		want      bool
	}{
		{"shared-id", "", true}, {"local-id", "", true}, {"local-id", "pending", false}, {"local-id", "approved", true}, {"local-id", "revoked", false}, {"local-id", "rejected", false},
		{"other-id", "", false}, {"other-id", "pending", false}, {"other-id", "approved", true},
	} {
		if o.allowTool("chat", tc.up, tc.grant) != tc.want {
			t.Errorf("wrong tool access for %+v", tc)
		}
	}
	// A grant on one tool cannot publish its owner's catalog.
	v := config.VirtualServer{Slug: "chat", Catalog: []config.VirtualCatalogObject{{UpstreamID: "other-id"}, {UpstreamID: "local-id"}, {UpstreamID: "shared-id"}}}
	got := o.filterCatalog(v)
	if len(got.Catalog) != 2 || got.Catalog[0].UpstreamID != "local-id" || got.Catalog[1].UpstreamID != "shared-id" {
		t.Fatal("catalog crossed ownership boundary")
	}
}
