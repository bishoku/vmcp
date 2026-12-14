package virtual

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

// Each target selects its own fields from the original request. Use the same
// selection for approval binding and transport. Never forward a sibling's
// prepared headers or use them as input to another mapping.
type targetContext struct {
	meta    json.RawMessage
	headers http.Header
}

func prepareTarget(vs config.VirtualServer, up config.Upstream, meta json.RawMessage, incoming http.Header) (targetContext, error) {
	selected, headers, err := up.CallerContext.PrepareTarget(meta, up.Kind, vs.UpstreamMetadata[up.ID])
	if err != nil {
		return targetContext{}, err
	}
	forwarded, err := callercontext.PrepareHeaders(up.RequestHeaderMappings, incoming)
	if err != nil {
		return targetContext{}, err
	}
	if headers == nil {
		headers = http.Header{}
	}
	for name, values := range forwarded {
		headers[name] = values
	}
	return targetContext{meta: selected, headers: headers}, nil
}

// Start from the request context, before applying target-specific approval,
// retry and provider policies. The parent deadline always wins.
func (t targetContext) bind(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx = upstream.WithCallerMeta(ctx, t.meta)
	ctx = callercontext.WithHeaders(ctx, t.headers)
	return context.WithTimeout(ctx, callTimeout)
}
