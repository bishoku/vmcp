package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"sync"
	"time"
)

type Relay struct {
	ClientCapabilities json.RawMessage
	Meta               json.RawMessage
	Message            func(context.Context, *mcp.Message) (*mcp.Message, error)
	OwnsRequest        func(mcp.ID) bool
}
type relayKey struct{}

func WithRelay(ctx context.Context, relay Relay) context.Context {
	return context.WithValue(ctx, relayKey{}, relay)
}
func relayFrom(ctx context.Context) Relay { relay, _ := ctx.Value(relayKey{}).(Relay); return relay }
func handleMessage(ctx context.Context, msg *mcp.Message, send func(context.Context, *mcp.Message) error, fallback func(*mcp.Message)) error {
	relay := relayFrom(ctx)
	if relay.Message != nil {
		response, err := relay.Message(ctx, msg)
		if err != nil {
			return err
		}
		if response != nil {
			return send(ctx, response)
		}
		return nil
	}
	if fallback != nil {
		fallback(msg)
	}
	if msg.IsRequest() && msg.Method == mcp.MethodPing {
		response, _ := mcp.NewResult(msg.ID, struct{}{})
		return send(ctx, response)
	}
	if msg.IsRequest() {
		return send(ctx, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "client capability is not available"))
	}
	return nil
}
func (c *Client) Send(ctx context.Context, msg *mcp.Message) error {
	_, err := c.send(ctx, msg)
	return err
}
func (c *SSEClient) Send(ctx context.Context, msg *mcp.Message) error { return c.post(ctx, msg) }

func cancelRequest(ctx context.Context, method string, id mcp.ID, send func(context.Context, *mcp.Message) error) {
	if ctx.Err() == nil || method == mcp.MethodInitialize {
		return
	}
	cancelCtx, cancel := context.WithTimeout(netpolicy.DetachedContext(ctx), 3*time.Second)
	defer cancel()
	notification, _ := mcp.NewRequest(mcp.ID{}, mcp.MethodCancelled, map[string]any{"requestId": id})
	_ = send(cancelCtx, notification)
}

func selectRelay(contexts map[string]context.Context, message *mcp.Message) context.Context {
	for _, ctx := range contexts {
		relay := relayFrom(ctx)
		if ctx.Err() != nil || relay.Message == nil {
			continue
		}
		if message.Method == mcp.MethodProgress {
			var params, meta map[string]json.RawMessage
			_ = json.Unmarshal(message.Params, &params)
			_ = json.Unmarshal(relay.Meta, &meta)
			if len(meta["progressToken"]) == 0 || !bytes.Equal(params["progressToken"], meta["progressToken"]) {
				continue
			}
		}
		if message.Method == mcp.MethodCancelled {
			var params struct {
				RequestID mcp.ID `json:"requestId"`
			}
			_ = json.Unmarshal(message.Params, &params)
			if relay.OwnsRequest == nil || !relay.OwnsRequest(params.RequestID) {
				continue
			}
		}
		return ctx
	}
	return context.Background()
}

func ClientCapabilities(ctx context.Context) json.RawMessage {
	raw := relayFrom(ctx).ClientCapabilities
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

func Notify(ctx context.Context, c Conn, method string, params any) error {
	notification, err := mcp.NewRequest(mcp.ID{}, method, params)
	if err != nil {
		return err
	}
	sender, ok := c.(interface {
		Send(context.Context, *mcp.Message) error
	})
	if !ok {
		return nil
	}
	return sender.Send(ctx, notification)
}

type originKey struct{}

func WithOrigin(ctx context.Context, slug string) context.Context {
	return context.WithValue(ctx, originKey{}, slug)
}
func Origin(ctx context.Context) string { slug, _ := ctx.Value(originKey{}).(string); return slug }
func SetLoggingLevel(ctx context.Context, c Conn, level string) error {
	var mu *sync.Mutex
	var cached *string
	var supported bool
	switch client := c.(type) {
	case *Client:
		mu, cached = &client.loggingMu, &client.loggingLevel
		client.mu.RLock()
		supported = client.capabilities.Logging != nil
		client.mu.RUnlock()
	case *SSEClient:
		mu, cached = &client.loggingMu, &client.loggingLevel
		client.mu.Lock()
		supported = client.capabilities.Logging != nil
		client.mu.Unlock()
	default:
		return nil
	}
	if !supported {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	if *cached == level {
		return nil
	}
	_, err := Call(ctx, c, "logging/setLevel", map[string]string{"level": level})
	if err == nil {
		*cached = level
	}
	return err
}

// WithCallerMeta preserves gateway-owned progress correlation while adding only
// the selected upstream's namespaced caller context. It never mutates a client.
func WithCallerMeta(ctx context.Context, selected json.RawMessage) context.Context {
	relay := relayFrom(ctx)
	if len(selected) == 0 && len(relay.Meta) == 0 {
		return ctx
	}
	// Only the gateway's progress token survives a switch of target.
	var previous struct {
		Progress json.RawMessage `json:"progressToken"`
	}
	_ = json.Unmarshal(relay.Meta, &previous)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(selected, &fields)
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	delete(fields, "progressToken")
	if len(previous.Progress) > 0 {
		fields["progressToken"] = previous.Progress
	}
	relay.Meta = nil
	if len(fields) > 0 {
		relay.Meta, _ = json.Marshal(fields)
	}
	return WithRelay(ctx, relay)
}
