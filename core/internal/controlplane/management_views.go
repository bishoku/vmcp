package controlplane

import (
	"encoding/json"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/store"
	"maps"
	"slices"
)

// Keep structural schema information only. Drop defaults, examples, literals,
// annotations and references. Never dereference a schema from an upstream.
func schemaShape(raw json.RawMessage) object {
	var in object
	_ = json.Unmarshal(raw, &in)
	var walk func(object, int) object
	walk = func(node object, depth int) object {
		out := object{}
		if depth >= 12 {
			return out
		}
		if typ := field(node, "type"); slices.Contains([]string{"array", "string", "number", "integer", "object", "boolean", "null"}, typ) {
			out["type"] = typ
		}
		if child, ok := node["items"].(object); ok {
			out["items"] = walk(child, depth+1)
		}
		if props, ok := node["properties"].(object); ok {
			children := object{}
			for key, v := range props {
				if child, ok := v.(object); ok {
					children[key] = walk(child, depth+1)
				}
			}
			out["properties"] = children
			if req, ok := node["required"].([]any); ok {
				var keys []string
				for _, v := range req {
					if k, ok := v.(string); ok && children[k] != nil {
						keys = append(keys, k)
					}
				}
				if len(keys) > 0 {
					out["required"] = keys
				}
			}
		}
		return out
	}
	return walk(in, 0)
}

type managementEntries struct {
	detail, name string
	rows         []object
}

func (l *managementEntries) add(name, description, source, status string, target object) {
	if name == "" || l.name != "" && name != l.name {
		return
	}
	v := object{"name": clipped(name, 256), "status": status}
	if l.detail != "compact" {
		v["source"] = source
	}
	if l.detail == "detailed" {
		if description != "" {
			v["description"] = clipped(description, 500)
		}
		if target != nil {
			v["target"] = target
		}
	}
	l.rows = append(l.rows, v)
}
func catalogTarget(slug, name string) object {
	return object{"kind": "catalog_tool", "upstream": slug, "tool": name}
}

func (s *managementRead) upstreamView(t, summary object, view, detail, name string, p managementPage) (object, error) {
	slug := field(t, "slug")
	if view == "configuration" {
		u, err := s.tx.GetUpstream(s.context("upstreams", ""), slug)
		if err != nil {
			return nil, err
		}
		data := object{"enabled": u.Enabled, "version": u.Version, "upstreamType": u.Kind}
		if u.Transport != "" {
			data["transport"] = u.Transport
		}
		if summary["ownerTeam"] != nil {
			data["ownerTeam"] = summary["ownerTeam"]
		}
		return data, nil
	}
	ctx := s.context("upstreams", "catalog.read")
	l := managementEntries{detail: detail, name: name}
	if view == "schema" || view == "tools" {
		if view == "schema" {
			slug = field(t, "upstream")
		}
		tools, err := s.tx.ListTools(ctx, slug)
		if err != nil {
			return nil, err
		}
		for _, tool := range tools {
			if view == "schema" && tool.Name == t["tool"] {
				data := object{"inputSchema": schemaShape(tool.InputSchema)}
				if len(tool.OutputSchema) > 0 {
					data["outputSchema"] = schemaShape(tool.OutputSchema)
				}
				return data, nil
			}
			l.add(tool.Name, tool.Description, "upstream", "cached", catalogTarget(slug, tool.Name))
		}
		if view == "schema" {
			return nil, errInvisible
		}
	} else {
		catalog, err := s.tx.ListCatalog(ctx, slug)
		if err != nil {
			return nil, err
		}
		if view == "prompts" {
			for _, o := range catalog.Prompts {
				l.add(o.String("name"), o.String("description"), "upstream", "cached", nil)
			}
		} else {
			for _, o := range catalog.Resources {
				l.add(o.String("uri"), o.String("description"), "upstream", "cached", nil)
			}
			for _, o := range catalog.Templates {
				l.add(o.String("uriTemplate"), o.String("description"), "upstream", "template", nil)
			}
		}
	}
	return p.list(l.rows, false), nil
}

func (s *managementRead) sources(v *store.VirtualServer) (map[string]map[string]bool, error) {
	set := map[string]bool{}
	for _, t := range v.Tools {
		set[t.Upstream] = true
	}
	for _, t := range v.Catalog {
		set[t.Upstream] = true
	}
	return s.tx.MCPSources(s.ctx, slices.Collect(maps.Keys(set)))
}
func (s *managementRead) virtualView(slug string, summary object, view, detail, name string, p managementPage) (object, error) {
	v, err := s.tx.GetVirtualServer(s.context("virtual_servers", ""), slug)
	if err != nil {
		return nil, err
	}
	g := v.Guidance
	if g == nil {
		g = &config.Guidance{}
	}
	switch view {
	case "configuration":
		d := object{"enabled": v.Enabled, "authRequired": v.AuthRequired, "version": v.Version}
		for _, k := range []string{"ownerTeam", "project"} {
			if summary[k] != nil {
				d[k] = summary[k]
			}
		}
		return d, nil
	case "guidance":
		return object{"hasInstructions": g.Instructions != "", "resources": len(g.Resources), "prompts": len(g.Prompts)}, nil
	}
	sources, err := s.sources(v)
	if err != nil {
		return nil, err
	}
	l := managementEntries{detail: detail, name: name}
	switch view {
	case "dependencies":
		for _, slug := range slices.Sorted(maps.Keys(sources)) {
			if sources[slug]["upstreams.read"] {
				l.rows = append(l.rows, object{"target": object{"kind": "upstream", "slug": slug}})
			}
		}
	case "tools":
		for _, tool := range v.Tools {
			var target object
			if sources[tool.Upstream]["upstreams.catalog.read"] {
				target = catalogTarget(tool.Upstream, tool.Tool)
			}
			l.add(tool.ExposedName, tool.Description, "upstream", "selected", target)
		}
	default:
		for _, o := range v.Catalog {
			if (o.Kind == "prompt") == (view == "prompts") {
				l.add(o.ExposedName, o.Description, "upstream", "selected", nil)
			}
		}
		if view == "prompts" {
			for _, o := range g.Prompts {
				if o.Enabled {
					l.add(config.LocalPromptName(o.Name), o.Description, "local", "enabled", nil)
				}
			}
		} else {
			for _, o := range g.Resources {
				if o.Enabled {
					l.add(config.LocalResourceURI(o.Name), o.Description, "local", "enabled", nil)
				}
			}
		}
	}
	return p.list(l.rows, false), nil
}
