package controlplane

import (
	"github.com/bishoku/vmcp/core/internal/store"
	"strings"
)

type diagnosis struct {
	findings   []object
	incomplete bool
}

func (d *diagnosis) add(code, severity, evidence string) {
	d.findings = append(d.findings, object{"code": code, "severity": severity, "evidence": clipped(evidence, 500)})
}
func (d *diagnosis) catalog(u *store.Upstream, visible bool) {
	if !visible {
		d.incomplete = true
		return
	}
	if u.LastRefreshError != nil && *u.LastRefreshError != "" {
		d.add("CATALOG_UNAVAILABLE", "warning", "The last recorded catalog refresh failed. Cached entries may be stale.")
	}
}
func (s *managementRead) diagnose(args object, p managementPage) (object, error) {
	t := args["target"].(object)
	slug := field(t, "slug")
	problem := field(args, "problem")
	if _, _, err := s.summary(t); err != nil {
		return nil, err
	}
	d := diagnosis{}
	if t["kind"] == "upstream" {
		u, err := s.tx.GetUpstream(s.context("upstreams", ""), slug)
		if err != nil {
			return nil, err
		}
		if !u.Enabled {
			d.add("UPSTREAM_DISABLED", "warning", "Upstream is disabled.")
		}
		can, err := s.allowed("upstream", slug, "upstreams.catalog.read")
		if err != nil {
			return nil, err
		}
		d.catalog(u, can)
	} else {
		v, err := s.tx.GetVirtualServer(s.context("virtual_servers", ""), slug)
		if err != nil {
			return nil, err
		}
		if err = s.checkServer(&d, v, problem, field(args, "tool")); err != nil {
			return nil, err
		}
	}
	status := "no_findings"
	if len(d.findings) > 0 {
		status = "findings"
	}
	if d.incomplete {
		status = "inconclusive"
		if len(d.findings) > 0 {
			status = "partial"
		}
	}
	out := p.list(d.findings, false)
	out["findings"] = out["items"]
	delete(out, "items")
	out["status"] = status
	out["target"] = t
	out["problem"] = problem
	return out, nil
}

func (s *managementRead) checkServer(d *diagnosis, v *store.VirtualServer, problem, name string) error {
	sources, err := s.sources(v)
	if err != nil {
		return err
	}
	if problem != "approval_status" && !v.Enabled {
		d.add("SERVER_DISABLED", "error", "Virtual server is disabled.")
	}
	check := func(source, entry string, orphan bool) {
		if !sources[source]["upstreams.catalog.read"] {
			d.incomplete = true
			return
		}
		if orphan {
			d.add("ORPHANED_SELECTION", "error", "Missing from stored catalog: "+entry)
		}
	}
	if problem == "configuration_issues" {
		selected := map[[2]string]bool{}
		for _, t := range v.Tools {
			selected[[2]string{t.Upstream, t.Tool}] = true
			check(t.Upstream, t.ExposedName, t.Orphaned)
		}
		for _, t := range v.Catalog {
			check(t.Upstream, t.ExposedName, t.Orphaned)
		}
		if v.Guidance != nil {
			for _, ref := range v.Guidance.ToolReferences {
				if !selected[[2]string{ref.Upstream, ref.Tool}] {
					d.add("INVALID_REFERENCE", "warning", "Unresolved guidance tool reference: "+ref.Key)
				}
			}
		}
		return nil
	}
	for _, t := range v.Tools {
		if t.ExposedName != name {
			continue
		}
		rights := sources[t.Upstream]
		can, err := s.allowed("virtual_server", v.Slug, "tool_grants.read")
		if err != nil {
			return err
		}
		if can || rights["tool_grants.read"] {
			status := t.ApprovalStatus
			if status == "same_team" {
				status = "not_required"
			}
			switch status {
			case "approved", "not_required", "pending", "required", "rejected", "revoked":
				severity := "warning"
				if status == "approved" || status == "not_required" {
					severity = "info"
				}
				if problem == "approval_status" || severity != "info" {
					d.add("APPROVAL_"+strings.ToUpper(status), severity, "Recorded access status: "+status)
				}
			default:
				d.incomplete = true
			}
		} else {
			d.incomplete = true
		}
		if problem == "approval_status" {
			return nil
		}
		check(t.Upstream, name, t.Orphaned)
		if ok, why := v.Policy.Decide(name, nil); !ok {
			if why == "policy: deny" {
				d.add("POLICY_DENIED", "error", "Publication policy denies the exposed name.")
			} else {
				d.incomplete = true
			}
		}
		if !rights["upstreams.read"] {
			d.incomplete = true
			return nil
		}
		u, err := s.tx.GetUpstream(s.context("upstreams", ""), t.Upstream)
		if err != nil {
			return err
		}
		if !u.Enabled {
			d.add("UPSTREAM_DISABLED", "error", "Selected upstream is disabled.")
		}
		d.catalog(u, rights["upstreams.catalog.read"])
		return nil
	}
	d.add("TOOL_NOT_SELECTED", "warning", "No selection matches the exposed name.")
	return nil
}
