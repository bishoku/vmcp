package store

import (
	"slices"
	"testing"

	"github.com/bishoku/vmcp/core/internal/config"
)

func TestSnapshotOwnershipBoundaries(t *testing.T) {
	o := newSnapshotOwnership()
	o.addUpstream("shared-id", "shared", "")
	o.addUpstream("local-id", "local", "team")
	o.addUpstream("other-id", "other", "another")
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
	// A grant on one tool cannot publish its owner's catalog or instructions.
	v := config.VirtualServer{Slug: "chat", Catalog: []config.VirtualCatalogObject{{UpstreamID: "other-id"}, {UpstreamID: "local-id"}, {UpstreamID: "shared-id"}}}
	v.Guidance.UpstreamInstructions = []string{"other", "local", "missing", "shared"}
	got := o.filterCatalog(v)
	if len(got.Catalog) != 2 || got.Catalog[0].UpstreamID != "local-id" || got.Catalog[1].UpstreamID != "shared-id" || !slices.Equal(got.Guidance.UpstreamInstructions, []string{"local", "shared"}) {
		t.Fatal("catalog crossed ownership boundary")
	}
}
