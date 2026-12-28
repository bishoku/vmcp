package controlplane

import (
	"net/http"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/store"
)

const metadataRequirementsRoute = "POST /api/v1/tool-catalog/metadata-requirements"

func (s *Server) metadataRequirements(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Tools []struct {
			Upstream string `json:"upstream"`
			Tool     string `json:"tool"`
		} `json:"tools"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Tools) == 0 || len(in.Tools) > 500 {
		return apierror.Validation([]apierror.FieldError{{Field: "/tools", Message: "select between 1 and 500 tools"}})
	}
	slugs, names := make([]string, len(in.Tools)), make([]string, len(in.Tools))
	for i, t := range in.Tools {
		if !store.ValidSlug(t.Upstream) || strings.TrimSpace(t.Tool) == "" || strings.ContainsRune(t.Tool, 0) {
			return apierror.Validation([]apierror.FieldError{{Field: "/tools", Message: "each selection requires an upstream slug and tool name"}})
		}
		slugs[i], names[i] = t.Upstream, t.Tool
	}
	items, err := s.Store.Reader().MetadataRequirements(r.Context(), slugs, names)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"items": items})
}
