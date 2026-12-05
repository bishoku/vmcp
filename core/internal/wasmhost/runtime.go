// Package wasmhost runs checked reactors in the gateway. It has no dependency
// on the pilot worker transport, the database or REST credentials.
package wasmhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/bishoku/vmcp/core/internal/composite"
	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

type codeKey struct {
	wasm   [32]byte
	memory int
}
type code struct {
	runtime wazero.Runtime
	module  wazero.CompiledModule
	refs    int
}

func digestOf(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func Compile(ctx context.Context, p contract.Package, memory int) (wazero.Runtime, wazero.CompiledModule, error) {
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(uint32(memory*16)).WithCloseOnContextDone(true))
	success := false
	defer func() {
		if !success {
			_ = r.Close(context.Background())
		}
	}()
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return nil, nil, err
	}
	if _, err := r.NewHostModuleBuilder("vmcp_c0").NewFunctionBuilder().WithFunc(contract.Transfer).Export("exchange").Instantiate(ctx); err != nil {
		return nil, nil, err
	}
	m, err := contract.Compile(ctx, r, p)
	if err != nil {
		return nil, nil, err
	}
	if err := contract.CheckWASI(m, r.Module(wasi_snapshot_preview1.ModuleName)); err != nil {
		return nil, nil, err
	}
	success = true
	return r, m, nil
}

func NewExchange(input json.RawMessage, batch composite.Batch, allowed map[string]bool, callsLimit, bytesLimit int) *contract.Exchange {
	remaining := callsLimit
	return &contract.Exchange{Input: input, Limit: bytesLimit, Batch: func(ctx context.Context, calls []contract.Call) ([]json.RawMessage, error) {
		if len(calls) == 0 || len(calls) > remaining {
			return nil, composite.ErrRejected
		}
		remaining -= len(calls)
		requests := make([]composite.Call, len(calls))
		for i, c := range calls {
			if !allowed[c.Name] || !json.Valid(c.Args) {
				return nil, composite.ErrRejected
			}
			requests[i] = composite.Call(c)
		}
		return batch(ctx, requests)
	}}
}
