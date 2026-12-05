package wasmworker

import (
	"context"
	"encoding/json"
	"time"

	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/toolschema"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
	"github.com/bishoku/vmcp/core/internal/workerwire"
	"github.com/tetratelabs/wazero/api"
)

// Embedded owns one checked package in one security scope. Only the immutable
// publication binding may select the tool and provide its authorized callback.
// There is no transport or database lookup inside Invoke.
type Embedded struct {
	code   *code
	pool   *wasmpool.Pool
	tools  map[string]embeddedTool
	limits Limits
}
type Limits struct {
	Calls, Bytes int
	Timeout      time.Duration
}
type embeddedTool struct {
	schema  toolschema.PluginTool
	input   *toolschema.Compiled
	allowed map[string]bool
}

// PrepareEmbedded takes the package already pinned and verified by the caller.
// The checked source marker is a build declaration, not authentication.
func PrepareEmbedded(ctx context.Context, pluginID string, pkg contract.Package, limits Limits, cfg wasmpool.Config, b *wasmpool.Budget) (*Embedded, error) {
	const mib = 1 << 20
	if pkg.Manifest.ABI != "c1" || pkg.SourceCheck != contract.StatelessProfile || cfg.InstanceBytes%mib != 0 || cfg.InstanceBytes < mib || cfg.InstanceBytes > 256*mib ||
		limits.Calls < 1 || limits.Calls > 64 || limits.Bytes < 1 || limits.Bytes > 16*mib || limits.Timeout <= 0 || limits.Timeout > time.Minute {
		return nil, workerwire.ErrRejected
	}
	e := &Embedded{tools: map[string]embeddedTool{}, limits: limits}
	for _, t := range pkg.Manifest.Tools {
		schema := toolschema.PluginTool(t)
		if err := schema.Validate(); err != nil {
			return nil, err
		}
		allowed := map[string]bool{}
		for _, name := range t.Dependencies {
			allowed[name] = true
		}
		e.tools[t.Name] = embeddedTool{schema, toolschema.Compile(t.InputSchema), allowed}
	}
	c, err := compileModule(ctx, pkg, int(cfg.InstanceBytes/mib))
	if err != nil {
		return nil, err
	}
	e.code = c
	e.pool, err = wasmpool.New(ctx, wasmpool.Plugin{ID: pluginID, Version: pkg.Manifest.Version}, cfg, b, c.runtime, c.module)
	if err != nil {
		c.runtime.Close(context.Background())
		return nil, err
	}
	return e, nil
}
func (e *Embedded) Close() error {
	e.pool.Close()
	return e.code.runtime.Close(context.Background())
}
func (e *Embedded) Stats() wasmpool.Stats { return e.pool.Stats() }
func (e *Embedded) Invoke(ctx context.Context, name string, input json.RawMessage, batch workerwire.Batch) (json.RawMessage, error) {
	t, ok := e.tools[name]
	if !ok || batch == nil || len(input) > contract.MaxMessage || len(input) > e.limits.Bytes || t.input.Validate(input) != nil {
		return nil, workerwire.ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, e.limits.Timeout)
	defer cancel()
	var out json.RawMessage
	err := e.pool.Run(ctx, func(ctx context.Context, m api.Module) error {
		x := newExchange(input, batch, t.allowed, e.limits.Calls, e.limits.Bytes)
		result, err := x.Execute(x.Bind(ctx), m.ExportedFunction("vmcp_tool_"+name))
		if err != nil {
			return err
		}
		if t.schema.ValidateOutput(result) != nil {
			return workerwire.ErrRejected
		}
		out = result
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
