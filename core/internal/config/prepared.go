package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/toolschema"
	"github.com/yosida95/uritemplate/v3"
)

type catalogKey struct{ kind, name string }
type compiledTemplate struct {
	index  int
	prefix string
	re     *regexp.Regexp
}
type preparedCatalog struct {
	versions     map[string][32]byte
	capabilities mcp.ServerCapabilities
	index        map[catalogKey]int
	templates    []compiledTemplate
	lists        map[string][]mcp.CatalogObject
	errors       map[string]error
	tools        []mcp.Tool
	toolErrors   []error
	inputSchemas map[string]*toolschema.Compiled
}

// WithPreparedMetadata prepares only immutable snapshot data. Failures are retained
// for the same list request/page that previously failed, not promoted to load errors.
func (v VirtualServer) WithPreparedMetadata() VirtualServer {
	v.prepared = nil
	p := &preparedCatalog{index: map[catalogKey]int{}, lists: map[string][]mcp.CatalogObject{}, errors: map[string]error{}}
	for i, o := range v.Catalog {
		key := catalogKey{o.Kind, o.Exposed}
		if _, exists := p.index[key]; !exists {
			p.index[key] = i
		}
		if o.Kind == "template" {
			if tpl, err := uritemplate.New(o.Original); err == nil {
				p.templates = append(p.templates, compiledTemplate{i, strings.TrimSuffix(o.Exposed, o.Original), tpl.Regexp()})
			}
		}
		safe, err := v.safeCatalog(o)
		if err != nil && p.errors[o.Kind] == nil {
			p.errors[o.Kind] = err
		}
		p.lists[o.Kind] = append(p.lists[o.Kind], safe)
	}
	p.inputSchemas = map[string]*toolschema.Compiled{}
	p.tools = make([]mcp.Tool, len(v.Tools))
	p.toolErrors = make([]error, len(v.Tools))
	for i, t := range v.Tools {
		p.tools[i], p.toolErrors[i] = v.safeTool(t.Tool)
		p.inputSchemas[t.Tool.Name] = toolschema.Compile(t.Tool.InputSchema)
	}
	p.capabilities = v.CatalogCapabilities()
	// Hash the ordered, masked wire representation once, including failed slots.
	// Encoding one entry at a time preserves page-local metadata errors.
	p.versions = make(map[string][32]byte, 4)
	for _, kind := range []string{"tool", "resource", "template", "prompt"} {
		h := sha256.New()
		enc := json.NewEncoder(h)
		_ = enc.Encode([]string{v.AuditDomain.ResourceID, v.Slug, kind})
		if kind == "tool" {
			for i, t := range p.tools {
				if p.toolErrors[i] != nil || enc.Encode(t) != nil {
					h.Write([]byte("!\n"))
				}
			}
		} else {
			if p.errors[kind] != nil {
				h.Write([]byte("!\n"))
			}
			for _, o := range p.lists[kind] {
				if enc.Encode(o) != nil {
					h.Write([]byte("!\n"))
				}
			}
		}
		p.versions[kind] = [32]byte(h.Sum(nil))
	}
	v.prepared = p
	return v
}

// CatalogRoute retains first-match and template precedence in operator-defined order.
func (v VirtualServer) CatalogRoute(kind, exposed string, expand bool) (VirtualCatalogObject, string, bool) {
	if len(exposed) > 8192 {
		return VirtualCatalogObject{}, "", false
	}
	if v.prepared != nil {
		if i, ok := v.prepared.index[catalogKey{kind, exposed}]; ok {
			o := v.Catalog[i]
			return o, o.Original, true
		}
		if expand && kind == "resource" {
			for _, tpl := range v.prepared.templates {
				if strings.HasPrefix(exposed, tpl.prefix) {
					original := strings.TrimPrefix(exposed, tpl.prefix)
					if tpl.re.MatchString(original) {
						return v.Catalog[tpl.index], original, true
					}
				}
			}
		}
		return VirtualCatalogObject{}, "", false
	}
	for _, o := range v.Catalog {
		if o.Kind == kind && o.Exposed == exposed {
			return o, o.Original, true
		}
	}
	if expand && kind == "resource" {
		for _, o := range v.Catalog {
			if o.Kind != "template" {
				continue
			}
			prefix := strings.TrimSuffix(o.Exposed, o.Original)
			if !strings.HasPrefix(exposed, prefix) {
				continue
			}
			original := strings.TrimPrefix(exposed, prefix)
			tpl, err := uritemplate.New(o.Original)
			if err == nil && tpl.Regexp().MatchString(original) {
				return o, original, true
			}
		}
	}
	return VirtualCatalogObject{}, "", false
}
func (v VirtualServer) safeTool(tool mcp.Tool) (mcp.Tool, error) {
	if v.PII == nil {
		return tool, nil
	}
	raw, err := json.Marshal(tool)
	if err != nil {
		return mcp.Tool{}, err
	}
	masked, _, err := v.PII.MaskJSON(raw)
	if err != nil {
		return mcp.Tool{}, err
	}
	var safe mcp.Tool
	if err = json.Unmarshal(masked, &safe); err != nil {
		return mcp.Tool{}, err
	}
	safe.Name = tool.Name
	return safe, nil
}
func (v VirtualServer) safeCatalog(o VirtualCatalogObject) (mcp.CatalogObject, error) {
	if v.PII == nil {
		return o.Definition, nil
	}
	raw, err := json.Marshal(o.Definition)
	if err != nil {
		return nil, err
	}
	masked, _, err := v.PII.MaskJSON(raw)
	if err != nil {
		return nil, err
	}
	var safe mcp.CatalogObject
	if err = json.Unmarshal(masked, &safe); err != nil {
		return nil, err
	}
	key := "uri"
	if o.Kind == "template" {
		key = "uriTemplate"
	}
	if o.Kind == "prompt" {
		key = "name"
	}
	if safe == nil {
		return nil, errors.New("catalog metadata must be an object")
	}
	safe[key] = o.Definition[key]
	return safe, nil
}

// HasCatalogKind distinguishes concrete resources from template-only catalogs.
func (v VirtualServer) HasCatalogKind(kind string) bool {
	if v.prepared != nil {
		return len(v.prepared.lists[kind]) > 0
	}
	for _, item := range v.Catalog {
		if item.Kind == kind {
			return true
		}
	}
	return false
}

// ListedCatalog is read-only, like the snapshot itself. Metadata errors remain
// whole-kind errors before pagination, matching the original handler behavior.
func (v VirtualServer) ListedCatalog(kind string) ([]mcp.CatalogObject, error) {
	if v.prepared != nil {
		list := v.prepared.lists[kind]
		if list == nil {
			list = []mcp.CatalogObject{}
		}
		return list, v.prepared.errors[kind]
	}
	out := []mcp.CatalogObject{}
	for _, o := range v.Catalog {
		if o.Kind == kind {
			safe, err := v.safeCatalog(o)
			if err != nil {
				return nil, err
			}
			out = append(out, safe)
		}
	}
	return out, nil
}
func (v VirtualServer) ListedTools(start, end int) ([]mcp.Tool, error) {
	out := make([]mcp.Tool, 0, end-start)
	for i := start; i < end; i++ {
		var tool mcp.Tool
		var err error
		if v.prepared != nil {
			tool, err = v.prepared.tools[i], v.prepared.toolErrors[i]
		} else {
			tool, err = v.safeTool(v.Tools[i].Tool)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, tool)
	}
	return out, nil
}

// ValidateArguments checks the original schema, before and after argument masking.
func (v VirtualServer) ValidateArguments(tool mcp.Tool, raw json.RawMessage) error {
	if v.prepared != nil {
		return v.prepared.inputSchemas[tool.Name].Validate(raw)
	}
	return toolschema.Compile(tool.InputSchema).Validate(raw)
}

// ListVersion identifies a server's visible list even when two replicas serve
// different composite readiness at the same configuration revision.
func (v VirtualServer) ListVersion(kind string) [32]byte {
	if v.prepared == nil {
		v = v.WithPreparedMetadata()
	}
	return v.prepared.versions[kind]
}
