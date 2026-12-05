// Package contract defines the experimental C0 wire format. The canonical copy
// lives in vmcp/experiments/composite. Keep the tools snapshot byte-identical.
package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"io"
	"os"
)

const MaxPackage = 16 << 20
const MaxMessage = 256 << 10

type Manifest struct {
	ABI          string   `json:"abi"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Dependencies []string `json:"dependencies"`
}

const StatelessProfile = "go-stateless-c0"

type Package struct {
	SourceCheck string   `json:"sourceCheck,omitempty"`
	Manifest    Manifest `json:"manifest"`
	WASM        []byte   `json:"wasm"`
}
type Call struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

func Decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func Read(path string) (Package, error) {
	var p Package
	f, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxPackage+1))
	if err != nil {
		return p, err
	}
	if len(b) > MaxPackage {
		return p, errors.New("package too large")
	}
	err = Decode(b, &p)
	return p, err
}

// ValidateManifest must run for every publication, even on a compiled code hit.
func ValidateManifest(p Package) error {
	if p.SourceCheck != "" && p.SourceCheck != StatelessProfile {
		return errors.New("unknown source check")
	}
	m := p.Manifest
	if m.ABI != "c0" || m.Name == "" || m.Version == "" || len(m.Dependencies) == 0 {
		return errors.New("invalid C0 manifest")
	}
	seen := map[string]bool{}
	for _, n := range m.Dependencies {
		if n == "" || seen[n] {
			return errors.New("invalid dependency")
		}
		seen[n] = true
	}
	return nil
}

func Compile(ctx context.Context, r wazero.Runtime, p Package) (wazero.CompiledModule, error) {
	if err := ValidateManifest(p); err != nil {
		return nil, err
	}
	c, err := r.CompileModule(ctx, p.WASM)
	if err != nil {
		return nil, err
	}
	if err = check(c); err != nil {
		c.Close(ctx)
		return nil, err
	}
	return c, nil
}
func check(c wazero.CompiledModule) error {
	for _, name := range []string{"_initialize", "run"} {
		f := c.ExportedFunctions()[name]
		if f == nil || len(f.ParamTypes())+len(f.ResultTypes()) != 0 {
			return fmt.Errorf("need %s()", name)
		}
	}
	if c.ExportedMemories()["memory"] == nil || len(c.ImportedMemories()) != 0 {
		return errors.New("invalid memory")
	}
	found := false
	for _, f := range c.ImportedFunctions() {
		m, n, _ := f.Import()
		if m == "vmcp_c0" && n == "exchange" && bytes.Equal(f.ParamTypes(), bytes.Repeat([]byte{api.ValueTypeI32}, 5)) && bytes.Equal(f.ResultTypes(), []byte{api.ValueTypeI32}) {
			found = true
			continue
		}
		if m == "wasi_snapshot_preview1" {
			switch n {
			case "sched_yield", "proc_exit", "args_get", "args_sizes_get", "environ_get", "environ_sizes_get", "clock_time_get", "random_get", "poll_oneoff", "fd_write", "fd_read", "fd_close", "fd_fdstat_get", "fd_fdstat_set_flags", "fd_prestat_get", "fd_prestat_dir_name", "path_open", "fd_filestat_get", "fd_seek", "fd_sync", "path_filestat_get":
				continue
			}
		}
		return fmt.Errorf("unsupported import %s.%s", m, n)
	}
	if !found {
		return errors.New("missing vmcp_c0.exchange")
	}
	return nil
}
