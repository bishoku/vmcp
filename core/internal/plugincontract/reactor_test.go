package contract

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Minimal WASI probe assembled with wasm-as. Keep the source here so
// normal Go tests need neither a guest compiler nor downloaded fixtures.
/*
(module
 (import "wasi_snapshot_preview1" "random_get" (func $rand (param i32 i32) (result i32)))
 (import "wasi_snapshot_preview1" "clock_time_get" (func $clock (param i32 i64 i32) (result i32)))
 (import "wasi_snapshot_preview1" "poll_oneoff" (func $poll (param i32 i32 i32 i32) (result i32)))
 (memory (export "memory") 1)
 (func (export "sample") (result i32)
  (i32.or (call $rand (i32.const 0) (i32.const 32))
   (i32.or (call $clock (i32.const 0) (i64.const 1) (i32.const 32))
           (call $clock (i32.const 1) (i64.const 1) (i32.const 40)))))
 (func (export "vmcp_reset") (result i32)
  (call $poll (i32.const 64) (i32.const 112) (i32.const 1) (i32.const 144))))
*/
const probeHex = "0061736d01000000011a046000017f60027f7f017f60037f7e7f017f60047f7f7f7f017f02720316776173695f736e617073686f745f70726576696577310a72616e646f6d5f676574000116776173695f736e617073686f745f70726576696577310e636c6f636b5f74696d655f676574000216776173695f736e617073686f745f70726576696577310b706f6c6c5f6f6e656f6666000303030200000503010001072003066d656d6f727902000673616d706c6500030a766d63705f726573657400040a2c021a004100412010004100420141201001410142014128100172720b0f0041c00041f000410141900110020b"

func TestReactorHostServices(t *testing.T) {
	ctx := t.Context()
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCloseOnContextDone(true))
	defer r.Close(ctx)
	wasi_snapshot_preview1.MustInstantiate(ctx, r)
	raw, err := hex.DecodeString(probeHex)
	if err != nil {
		t.Fatal(err)
	}
	code, err := r.CompileModule(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() *Reactor {
		init, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		g, err := Instantiate(init, r, code)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	sample := func(g *Reactor) ([]byte, uint64) {
		before := time.Now()
		err := g.Run(ctx, func(ctx context.Context, m api.Module) error {
			v, err := m.ExportedFunction("sample").Call(ctx)
			if err == nil && v[0] != 0 {
				t.Fatal("WASI sample failed")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if g.done != nil {
			t.Fatal("idle reactor retained cancellation signal")
		}
		mem := g.Memory()
		wall, _ := mem.ReadUint64Le(32)
		mono, _ := mem.ReadUint64Le(40)
		if int64(wall) < before.Add(-time.Second).UnixNano() || int64(wall) > time.Now().Add(time.Second).UnixNano() {
			t.Fatal("synthetic wall clock")
		}
		b, _ := mem.Read(0, 32)
		return bytes.Clone(b), mono
	}
	a, b := fresh(), fresh()
	first, start := sample(a)
	second, _ := sample(b)
	if bytes.Equal(first, second) {
		t.Fatal("fresh reactors repeated random_get")
	}
	// WASI subscription_clock.timeout is 24 bytes into the subscription.
	a.Memory().WriteUint64Le(88, uint64(15*time.Millisecond))
	began := time.Now()
	if err := a.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if time.Since(began) < 10*time.Millisecond {
		t.Fatal("relative wait returned early")
	}
	next, end := sample(a)
	if bytes.Equal(first, next) || end < start+uint64(10*time.Millisecond) {
		t.Fatal("entropy or monotonic clock failed after reuse")
	}
	a.Memory().WriteUint64Le(88, uint64(3*time.Second))
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	began = time.Now()
	if err := a.Reset(short); err == nil || short.Err() == nil || time.Since(began) > time.Second {
		t.Fatal("WASI wait ignored reset deadline", err)
	}
	if a.done != nil {
		t.Fatal("failed reset retained cancellation signal")
	}
	sample(b)
}
