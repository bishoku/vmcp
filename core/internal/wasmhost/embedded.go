package wasmhost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/toolschema"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
	"github.com/tetratelabs/wazero/api"
)

// Embedded owns one checked package in one security scope. Only the immutable
// publication binding may select the tool and provide its authorized callback.
// There is no transport or database lookup inside Invoke.
type Embedded struct {
	release   func() error
	closeOnce sync.Once
	closeErr  error
	pool      *wasmpool.Pool
	budget    *wasmpool.Budget
	tools     map[string]embeddedTool
	limits    Limits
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

// Library shares immutable code across compatible packages. Package metadata
// remains keyed by the exact artifact digest. Neither key grants permission to
// execute anything. Only background preparation and retirement take this lock.
type Library struct {
	mu       sync.Mutex
	modules  map[codeKey]*code
	packages map[packageKey]*compiledPackage
}
type packageKey struct {
	digest string
	memory int
}
type compiledPackage struct {
	key     codeKey
	version string
	tools   map[string]embeddedTool
	refs    int
}

func (l *Library) Counts() (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.modules), len(l.packages)
}

// Prepare verifies bytes on a cache miss. The caller must first authorize the
// exact digest and revision in its snapshot, including on cache hits.
func (l *Library) Prepare(ctx context.Context, pluginID, digest, tool string, load func(context.Context) ([]byte, error), limits Limits, cfg wasmpool.Config, b *wasmpool.Budget) (_ *Embedded, err error) {
	if b == nil {
		return nil, composite.ErrRejected
	}
	start := time.Now()
	defer func() { b.RecordPreparation(ctx, time.Since(start), err) }()
	const mib = 1 << 20
	if cfg.InstanceBytes%mib != 0 || cfg.InstanceBytes < mib || cfg.InstanceBytes > 256*mib ||
		limits.Calls < 1 || limits.Calls > 64 || limits.Bytes < 1 || limits.Bytes > 16*mib || limits.Timeout <= 0 || limits.Timeout > time.Minute {
		return nil, composite.ErrRejected
	}
	key := packageKey{digest, int(cfg.InstanceBytes / mib)}
	cp, c, err := l.acquire(ctx, key, load)
	if err != nil {
		return nil, err
	}
	e := &Embedded{budget: b, tools: cp.tools, limits: limits, release: func() error { return l.release(key) }}
	if _, ok := cp.tools[tool]; !ok {
		e.release()
		return nil, composite.ErrRejected
	}
	e.pool, err = wasmpool.New(ctx, wasmpool.Plugin{ID: pluginID, Version: cp.version}, cfg, b, c.runtime, c.module)
	if err != nil {
		e.release()
		return nil, err
	}
	return e, nil
}

func (l *Library) acquire(ctx context.Context, k packageKey, load func(context.Context) ([]byte, error)) (*compiledPackage, *code, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cp := l.packages[k]; cp != nil {
		cp.refs++
		return cp, l.modules[cp.key], nil
	}
	raw, err := load(ctx)
	if err != nil {
		return nil, nil, err
	}
	var pkg contract.Package
	if len(raw) > contract.MaxPackage || digestOf(raw) != k.digest || !toolschema.UnambiguousJSON(raw) || contract.Decode(raw, &pkg) != nil || contract.CheckProfile(pkg) != nil || contract.ValidateManifest(pkg) != nil {
		return nil, nil, composite.ErrRejected
	}
	cp := &compiledPackage{key: codeKey{sha256.Sum256(pkg.WASM), k.memory}, version: pkg.Manifest.Version, tools: map[string]embeddedTool{}, refs: 1}
	for _, t := range pkg.Manifest.Tools {
		schema := toolschema.PluginTool(t)
		if err := schema.Validate(); err != nil {
			return nil, nil, err
		}
		allowed := map[string]bool{}
		for _, name := range t.Dependencies {
			allowed[name] = true
		}
		cp.tools[t.Name] = embeddedTool{schema, toolschema.Compile(t.InputSchema), allowed}
	}
	if l.modules == nil {
		l.modules = map[codeKey]*code{}
		l.packages = map[packageKey]*compiledPackage{}
	}
	c := l.modules[cp.key]
	if c == nil {
		r, m, err := compile(ctx, pkg, k.memory)
		if err != nil {
			return nil, nil, err
		}
		c = &code{runtime: r, module: m}
		l.modules[cp.key] = c
	} else if err = contract.CheckExports(c.module, pkg.Manifest); err != nil {
		return nil, nil, err
	}
	c.refs++
	l.packages[k] = cp
	return cp, c, nil
}

func (l *Library) release(k packageKey) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := l.packages[k]
	cp.refs--
	if cp.refs > 0 {
		return nil
	}
	delete(l.packages, k)
	c := l.modules[cp.key]
	c.refs--
	if c.refs > 0 {
		return nil
	}
	delete(l.modules, cp.key)
	return c.runtime.Close(context.Background())
}

// Retire releases idle capacity. Close waits for borrowed instances before
// dropping the package reference, including when another version shares code.
func (e *Embedded) Retire() { e.pool.Retire() }

func (e *Embedded) Close() error {
	e.closeOnce.Do(func() { e.pool.Close(); e.closeErr = e.release() })
	return e.closeErr
}
func (e *Embedded) HasTool(name string) bool { _, ok := e.tools[name]; return ok }

func (e *Embedded) Stats() wasmpool.Stats { return e.pool.Stats() }

func (e *Embedded) Invoke(ctx context.Context, name string, input json.RawMessage, batch composite.Batch) (_ json.RawMessage, err error) {
	start := time.Now()
	var wait time.Duration
	defer func() { e.budget.RecordInvocation(ctx, time.Since(start), wait, err) }()
	t, ok := e.tools[name]
	if !ok || batch == nil || len(input) > contract.MaxMessage || len(input) > e.limits.Bytes || t.input.Validate(input) != nil {
		return nil, composite.ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, e.limits.Timeout)
	defer cancel()
	var out json.RawMessage
	err = e.pool.Run(ctx, func(ctx context.Context, m api.Module) error {
		// A reactor enters the host synchronously. A parallel batch blocks
		// once, so measure its wall time without summing concurrent children.
		timed := func(ctx context.Context, calls []composite.Call) ([]json.RawMessage, error) {
			began := time.Now()
			defer func() { wait += time.Since(began) }()
			return batch(ctx, calls)
		}
		x := newExchange(input, timed, t.allowed, e.limits.Calls, e.limits.Bytes)
		result, err := x.Execute(x.Bind(ctx), m.ExportedFunction("vmcp_tool_"+name))
		if err != nil {
			return err
		}
		if t.schema.ValidateOutput(result) != nil {
			return composite.ErrRejected
		}
		out = result
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
