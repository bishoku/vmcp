package invocation

import (
	"context"
	"errors"
	"slices"
)

// Plan contains only configuration. Caller identity, assurance, approval
// decisions and replay reservations must be evaluated for each invocation.
type Plan struct {
	Rule  Rule
	Steps []ServiceStep
}

type ServiceStep struct {
	Name             string
	VerifiesIdentity bool
	approval         bool
	service          *Service
}

// Both check and consume use the same service, requirements and disclosure
// boundary. Only the identity verifier receives the caller context.
func (s ServiceStep) request(req Request) Request {
	req.Requirements.Approval = s.approval
	if !s.VerifiesIdentity {
		req.CallerContext = nil
	}
	return req
}

func (s ServiceStep) Call(ctx context.Context, req Request) (Decision, error) {
	return Call(ctx, *s.service, s.request(req))
}

type upstreamPlans struct {
	base  Plan
	tools map[string]Plan
}

// Plans belongs to one immutable snapshot. Only configured overrides need
// entries. Aliases and tools without overrides share the upstream rule.
type Plans struct{ upstreams map[string]upstreamPlans }

func (p *Plans) Lookup(upstream, tool string) Plan {
	u, ok := p.upstreams[upstream]
	if !ok {
		return Plan{Rule: Rule{ApprovalServices: []string{}}}
	}
	if plan, ok := u.tools[tool]; ok {
		return plan
	}
	return u.base
}

func (s Settings) CompilePlans() (*Plans, error) {
	out := &Plans{upstreams: make(map[string]upstreamPlans, len(s.Upstreams))}
	for id, policy := range s.Upstreams {
		services := map[string]*Service{}
		base, err := s.plan(id, "", services)
		if err != nil {
			return nil, err
		}
		u := upstreamPlans{base: base, tools: make(map[string]Plan, len(policy.Tools))}
		for tool := range policy.Tools {
			plan, err := s.plan(id, tool, services)
			if err != nil {
				return nil, err
			}
			u.tools[tool] = plan
		}
		out.upstreams[id] = u
	}
	return out, nil
}

// Plan resolves one original operation for callers without a compiled snapshot.
func (s Settings) Plan(upstream, tool string) (Plan, error) {
	return s.plan(upstream, tool, map[string]*Service{})
}

func (s Settings) plan(upstream, tool string, services map[string]*Service) (Plan, error) {
	rule, err := s.Effective(upstream, tool)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Rule: rule}
	verifier := ""
	if rule.Identity != nil && rule.Identity.Source == "caller_context" {
		verifier = rule.Identity.Service
		if verifier == "" {
			return Plan{}, errors.New("missing identity service")
		}
	}
	add := func(name string, identity, approval bool) error {
		svc := services[name]
		if svc == nil {
			resolved, ok := s.Service(upstream, name)
			if !ok {
				return errors.New("invocation service unavailable")
			}
			svc = &resolved
			services[name] = svc
		}
		plan.Steps = append(plan.Steps, ServiceStep{Name: name, VerifiesIdentity: identity, approval: approval, service: svc})
		return nil
	}
	if verifier != "" {
		if err := add(verifier, true, slices.Contains(rule.ApprovalServices, verifier)); err != nil {
			return Plan{}, err
		}
	}
	for _, name := range rule.ApprovalServices {
		if name != verifier {
			if err := add(name, false, true); err != nil {
				return Plan{}, err
			}
		}
	}
	return plan, nil
}
