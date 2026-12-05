package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

var errCompositeInterrupted = errors.New("composite worker unavailable; REST steps may have completed")

type boundStep struct {
	up     config.Upstream
	dep    composite.Dependency
	target targetContext
	args   json.RawMessage
}

func (h *Handler) callComposite(ctx context.Context, s *config.Snapshot, vs config.VirtualServer, owner Owner, vt config.VirtualTool, args, meta json.RawMessage, headers http.Header, redactions *int) (json.RawMessage, error) {
	key := composite.PublicationKey{Server: vs.AuditDomain.ResourceID, Exposed: vt.Tool.Name}
	plan, ok := s.Publications.Active[key]
	parent := s.Upstreams[vt.UpstreamID]
	if !ok || plan.PublicationKey != key || plan.Revision != s.Revision || plan.Parent != parent.ID || plan.Name != vt.UpstreamName || plan.ServerEpoch != vs.AuditDomain.EpochID || plan.ParentEpoch != parent.AuditDomain.EpochID || plan.Settings.Parallel < 1 {
		return nil, errAuthorizationChanged
	}
	remote := h.CompositeWorker(plan.Ticket)
	if remote == nil {
		return nil, workerwire.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(plan.Settings.TimeoutMS)*time.Millisecond)
	defer cancel()
	// Keep the existing session and credential guard, including its refresh windows.
	// Worker loss can withdraw an alias without changing the database revision.
	parentGuard, _ := ctx.Value(authorizationGuardKey{}).(func(context.Context) error)
	ctx = context.WithValue(ctx, authorizationGuardKey{}, func(c context.Context) error {
		if parentGuard == nil {
			return errAuthorizationChanged
		}
		if err := parentGuard(c); err != nil {
			return err
		}
		current, denied := h.dispatchSnapshot(plan.Revision)
		if denied != nil {
			return denied
		}
		live, ok := current.Publications.Active[key]
		if !ok || live.Ticket != plan.Ticket || h.CompositeWorker(plan.Ticket) != remote {
			return errAuthorizationChanged
		}
		return c.Err()
	})
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if plan.Input.Validate(args) != nil {
		return nil, workerwire.ErrRejected
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	dispatched := false
	out, err := remote.Invoke(ctx, args, func(c context.Context, calls []workerwire.Call) ([]json.RawMessage, error) {
		// Validate the entire group before any member is dispatched. The worker can
		// only select a name in this tool's immutable dependency table.
		steps := make([]boundStep, len(calls))
		for i, call := range calls {
			d, ok := plan.Dependencies[call.Name]
			up := s.Upstreams[d.Target]
			target, found := s.CompositeTargets[d.Target]
			if !ok || !found || up.Kind != "rest" || up.REST == nil || d.Prepared == nil || d.Epoch != up.AuditDomain.EpochID || d.Quota != target.Quota || !composite.InScope(parent.Tenant, parent.AuditDomain.OwnerTeamID, up.Tenant, target.OwnerTeam) {
				return nil, errAuthorizationChanged
			}
			op := up.REST.Operations[d.Name]
			rule, err := s.InvocationPlan(d.Target, d.Name)
			if err != nil || !composite.Allowed(op, rule) || !op.ValidArguments(call.Args) {
				return nil, workerwire.ErrRejected
			}
			input := call.Args
			if vs.PII != nil && vs.PII.MaskArguments {
				var n int
				input, n, err = vs.PII.MaskJSON(input)
				if err != nil || !op.ValidArguments(input) {
					return nil, workerwire.ErrRejected
				}
				*redactions += n
			}
			bound, err := prepareTarget(up, meta, headers)
			if err != nil {
				return nil, workerwire.ErrRejected
			}
			steps[i] = boundStep{up, d, bound, input}
		}
		dispatched = true
		results, err := h.runBatch(c, vs, owner, steps, min(2, plan.Settings.Parallel))
		if err != nil {
			return nil, err
		}
		if err := checkAuthorization(c); err != nil {
			return nil, err
		}
		return results, nil
	})
	if dispatched && errors.Is(err, workerwire.ErrUnavailable) {
		return nil, errors.Join(errCompositeInterrupted, err)
	}
	if err != nil {
		return nil, err
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	return compositeResult(ctx, vs, plan.Output, out, redactions)
}

// Only projected, masked responses leave the gateway. Preserve request order
// even when HTTP calls finish out of order. Drain admitted steps on failure.
func (h *Handler) runBatch(ctx context.Context, vs config.VirtualServer, owner Owner, steps []boundStep, parallel int) ([]json.RawMessage, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	results := make([]json.RawMessage, len(steps))
	budget := messageBudget(maxGuestMessage)
	var mu sync.Mutex
	take := func(c context.Context, n int) error { mu.Lock(); defer mu.Unlock(); return budget.take(c, n) }
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, step := range steps {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, context.Cause(ctx)
		}
		wg.Go(func() {
			defer func() {
				if recover() != nil {
					cancel(workerwire.ErrUnavailable)
				}
				<-slots
			}()
			c, stop := step.target.bind(ctx)
			defer stop()
			if err := checkAuthorization(c); err != nil {
				cancel(err)
				return
			}
			out, err := h.dependencyStep(c, vs, owner, step.up, step.dep.Name, step.dep.Prepared, step.dep.Quota, step.args, take)
			if err != nil {
				cancel(err)
				return
			}
			results[i] = out
		})
	}
	wg.Wait()
	return results, context.Cause(ctx)
}
