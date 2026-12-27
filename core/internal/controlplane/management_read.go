package controlplane

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/store"
	"maps"
	"slices"
	"strconv"
	"strings"
)

func field(m object, k string) string { v, _ := m[k].(string); return v }
func clipped(v string, n int) string  { r := []rune(v); return string(r[:min(n, len(r))]) }

type managementPage struct {
	limit, offset int
	binding       string
}

func (p managementPage) list(rows []object, paged bool) object {
	out := object{}
	if !paged {
		rows = rows[min(p.offset, len(rows)):]
	}
	if len(rows) > p.limit {
		rows = rows[:p.limit]
		out["nextCursor"] = strconv.Itoa(p.offset+p.limit) + "." + p.binding
	}
	if rows == nil {
		rows = []object{}
	}
	out["items"] = rows
	return out
}
func (s *managementRead) execute(name string, args object) (object, error) {
	p := managementPage{limit: 20}
	if n, ok := args["limit"].(float64); ok {
		p.limit = int(n)
	}
	rev, err := s.tx.Revision(s.ctx)
	if err != nil {
		return nil, err
	}
	fields := maps.Clone(args)
	delete(fields, "cursor")
	data, _ := json.Marshal([]any{s.who, s.version, s.policy.Revision, rev, name, fields})
	p.binding = fmt.Sprintf("%x", sha256.Sum256(data))
	if cursor := field(args, "cursor"); cursor != "" {
		offset, binding, _ := strings.Cut(cursor, ".")
		p.offset, err = strconv.Atoi(offset)
		if err != nil || p.offset < 1 || p.offset > 1000000000 || binding != p.binding {
			return nil, errArguments
		}
	}
	switch name {
	case "search":
		filters, _ := args["filters"].(object)
		f := store.MCPFilter{Kind: field(args, "kind"), Query: field(args, "query"), OwnerTeam: field(filters, "ownerTeam"), Project: field(filters, "project"), Upstream: field(filters, "upstream"), Server: field(filters, "virtualServer"), Status: field(filters, "status")}
		if b, ok := filters["enabled"].(bool); ok {
			f.Enabled = &b
		}
		return s.search(f, p)
	case "inspect":
		return s.inspect(args, p)
	case "diagnose":
		return s.diagnose(args, p)
	}
	return nil, errArguments
}
func changeSummary(v store.Change) object {
	return object{"target": object{"kind": "change_request", "id": v.ID}, "name": v.Slug, "status": v.Status}
}
func (s *managementRead) search(f store.MCPFilter, p managementPage) (object, error) {
	f.Limit = p.limit
	f.Offset = p.offset
	if f.Kind == "change_request" {
		filter := store.ChangeFilter{Status: f.Status, Offset: p.offset, Query: f.Query}
		if f.Upstream != "" {
			filter.Kind = "upstream"
			filter.Slug = f.Upstream
		}
		if f.Server != "" {
			filter.Kind = "virtual_server"
			filter.Slug = f.Server
		}
		changes, err := s.tx.Changes(s.ctx, filter, false)
		if err != nil {
			return nil, err
		}
		var rows []object
		for _, v := range changes {
			rows = append(rows, changeSummary(v))
		}
		return p.list(rows, true), nil
	}
	rows, err := s.tx.MCPInventory(s.ctx, f)
	if err != nil {
		return nil, err
	}
	return p.list(rows, true), nil
}
func (s *managementRead) summary(t object) (object, *store.Change, error) {
	if t["kind"] == "change_request" {
		id := field(t, "id")
		if !audit.ValidID(id) {
			return nil, nil, errInvisible
		}
		changes, err := s.tx.Changes(s.ctx, store.ChangeFilter{ID: id}, false)
		if err != nil {
			return nil, nil, err
		}
		if len(changes) == 0 || !changes[0].Manage && changes[0].Changes == nil {
			return nil, nil, errInvisible
		}
		s.meta.target += "/change_request/" + id
		return changeSummary(changes[0]), &changes[0], nil
	}
	rows, err := s.tx.MCPInventory(s.ctx, store.MCPFilter{Kind: field(t, "kind"), Slug: field(t, "slug"), Tool: field(t, "tool"), Server: field(t, "virtualServer"), Upstream: field(t, "upstream"), Limit: 1})
	if err != nil {
		return nil, nil, err
	}
	if len(rows) != 1 {
		return nil, nil, errInvisible
	}
	s.meta.target += "/" + field(t, "kind")
	if slug := field(t, "slug"); store.ValidSlug(slug) {
		s.meta.target += "/" + slug
	}
	return rows[0], nil, nil
}
func (s *managementRead) allowed(kind, slug, permission string) (bool, error) {
	r, ok, err := s.tx.ConfigurationResource(s.ctx, kind, slug)
	return ok && s.policy.Decide(authz.Request{Principal: s.who, Permission: permission, Resource: r}).Allowed, err
}
func (s *managementRead) views(t object) ([]string, error) {
	list := []string{"summary"}
	add := func(permission string, views ...string) {
		if store.MCPPermission(s.ctx, permission) {
			list = append(list, views...)
		}
	}
	switch t["kind"] {
	case "team":
		add("projects.read", "projects")
		add("upstreams.read", "upstreams")
	case "project":
		add("virtual_servers.read", "virtual_servers")
	case "catalog_tool":
		list = append(list, "schema")
	case "change_request":
		list = append(list, "diff", "history")
	case "tool_approval":
		if s.admin {
			list = append(list, "history")
		}
	case "upstream", "virtual_server":
		list = append(list, "configuration")
		if t["kind"] == "upstream" {
			can, err := s.allowed("upstream", field(t, "slug"), "upstreams.catalog.read")
			if err != nil {
				return nil, err
			}
			if can {
				list = append(list, "tools", "resources", "prompts")
			}
			add("virtual_servers.read", "impact")
		} else {
			list = append(list, "tools", "resources", "prompts", "guidance")
			add("upstreams.read", "dependencies")
		}
		list = append(list, "changes")
		add("tool_grants.read", "approvals")
	}
	return list, nil
}
func (s *managementRead) inspect(args object, p managementPage) (object, error) {
	t := args["target"].(object)
	summary, change, err := s.summary(t)
	if err != nil {
		return nil, err
	}
	views, err := s.views(t)
	if err != nil {
		return nil, err
	}
	view, detail := field(args, "view"), field(args, "detail")
	if view == "" {
		view = "summary"
	}
	if detail == "" {
		detail = "standard"
	}
	if !slices.Contains(views, view) {
		return nil, errInvisible
	}
	data, err := s.view(t, summary, change, view, detail, field(args, "name"), p)
	if err != nil {
		return nil, err
	}
	if detail != "detailed" {
		trim := func(v object) {
			delete(v, "description")
			if detail == "compact" {
				for _, k := range []string{"name", "ownerTeam", "project", "version", "transport", "authRequired", "upstreamType"} {
					delete(v, k)
				}
			}
		}
		if view == "summary" || view == "configuration" {
			trim(data)
		}
		if rows, ok := data["items"].([]object); ok {
			for _, v := range rows {
				if v["target"] != nil && v["source"] == nil {
					trim(v)
				}
			}
		}
	}
	return object{"target": t, "view": view, "detail": detail, "availableViews": views, "data": data}, nil
}
func (s *managementRead) view(t, summary object, change *store.Change, view, detail, name string, p managementPage) (object, error) {
	slug := field(t, "slug")
	var rows []object
	switch view {
	case "summary":
		return summary, nil
	case "projects", "upstreams":
		return s.search(store.MCPFilter{Kind: strings.TrimSuffix(view, "s"), OwnerTeam: slug}, p)
	case "virtual_servers":
		return s.search(store.MCPFilter{Kind: "virtual_server", Project: slug}, p)
	case "changes", "approvals":
		f := store.MCPFilter{Kind: "change_request"}
		if view == "approvals" {
			f.Kind = "tool_approval"
		}
		if t["kind"] == "upstream" {
			f.Upstream = slug
		} else {
			f.Server = slug
		}
		return s.search(f, p)
	case "history":
		var events []store.ChangeEvent
		if change != nil {
			events = change.Events
		} else {
			var err error
			events, err = s.tx.GrantEvents(s.ctx, field(t, "virtualServer"), field(t, "upstream"), field(t, "tool"), p.offset, p.limit+1)
			if err != nil {
				return nil, err
			}
		}
		for _, e := range events {
			rows = append(rows, object{"at": e.At.UTC(), "action": e.Action})
		}
		return p.list(rows, change == nil), nil
	case "diff":
		for _, key := range slices.Sorted(maps.Keys(change.Changes)) {
			d, _ := change.Changes[key].(object)
			if d == nil || d["redacted"] == true {
				continue
			}
			v := object{"path": "/" + key, "operation": "replace"}
			if d["old"] == nil {
				v["operation"] = "add"
			} else if d["new"] == nil {
				v["operation"] = "remove"
			}
			if detail != "compact" && slices.Contains([]string{"enabled", "authRequired", "name", "transport", "omniEnabled"}, key) {
				for from, to := range map[string]string{"old": "before", "new": "after"} {
					switch val := d[from].(type) {
					case bool:
						v[to] = strconv.FormatBool(val)
					case string:
						if val != "" {
							v[to] = clipped(val, 1024)
						}
					}
				}
			}
			rows = append(rows, v)
		}
	case "impact":
		impacts, err := s.tx.Impact(s.ctx, slug)
		if err != nil {
			return nil, err
		}
		for _, i := range impacts {
			rows = append(rows, object{"target": object{"kind": "virtual_server", "slug": i.Slug}})
		}
	default:
		if t["kind"] == "virtual_server" {
			return s.virtualView(slug, summary, view, detail, name, p)
		}
		return s.upstreamView(t, summary, view, detail, name, p)
	}
	return p.list(rows, false), nil
}
