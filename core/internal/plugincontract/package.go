// Package contract defines the C0 and multi-tool wire formats. The canonical copy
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
	"regexp"
	"strings"
)

const MaxPackage = 16 << 20
const MaxMessage = 256 << 10

type Tool struct {
	Dependencies []string        `json:"dependencies"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
}

func (t Tool) Export() string { return "vmcp_tool_" + t.Name }

type Manifest struct {
	Tools        []Tool   `json:"tools,omitempty"`
	ABI          string   `json:"abi"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Dependencies []string `json:"dependencies,omitempty"`
}

const StatelessProfile = "go-stateless-c0"

type Package struct {
	// SelectedTool belongs to the host publication. Package bytes cannot select it.
	SelectedTool string   `json:"-"`
	SourceCheck  string   `json:"sourceCheck,omitempty"`
	Manifest     Manifest `json:"manifest"`
	WASM         []byte   `json:"wasm"`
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
	if !identifier.MatchString(m.Name) || !identifier.MatchString(m.Version) {
		return errors.New("invalid package name or version")
	}
	if m.ABI == "c0" && len(m.Tools) == 0 {
		return validateDependencies(m.Dependencies)
	}
	if m.ABI != "c1" || len(m.Tools) == 0 || len(m.Dependencies) != 0 {
		return errors.New("c1 requires tools with per-tool dependencies")
	}
	seen := map[string]bool{}
	for _, t := range m.Tools {
		if !identifier.MatchString(t.Name) || seen[t.Name] || len(t.InputSchema) == 0 || len(t.OutputSchema) == 0 {
			return fmt.Errorf("invalid or duplicate tool %q", t.Name)
		}
		seen[t.Name] = true
		if err := validateDependencies(t.Dependencies); err != nil {
			return fmt.Errorf("tool %s: %w", t.Name, err)
		}
	}
	return nil
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

func validateDependencies(names []string) error {
	if len(names) == 0 {
		return errors.New("missing dependencies")
	}
	seen := map[string]bool{}
	for _, n := range names {
		if !identifier.MatchString(n) || seen[n] {
			return errors.New("invalid or duplicate dependency")
		}
		seen[n] = true
	}
	return nil
}
func (m Manifest) Select(name string) (Tool, error) {
	if m.ABI == "c0" && name == "" {
		return Tool{Dependencies: m.Dependencies}, nil
	}
	for _, t := range m.Tools {
		if t.Name == name {
			return t, nil
		}
	}
	return Tool{}, fmt.Errorf("unknown or missing tool %q", name)
}
func (t Tool) Entry() string {
	if t.Name == "" {
		return "run"
	}
	return t.Export()
}

func Compile(ctx context.Context, r wazero.Runtime, p Package) (wazero.CompiledModule, error) {
	if err := ValidateManifest(p); err != nil {
		return nil, err
	}
	c, err := r.CompileModule(ctx, p.WASM)
	if err != nil {
		return nil, err
	}
	if err = CheckExports(c, p.Manifest); err != nil {
		c.Close(ctx)
		return nil, err
	}
	return c, nil
}

// CheckExports must also run on shared code hits with a different manifest.
func CheckExports(c wazero.CompiledModule, m Manifest) error {
	names := map[string]bool{"_initialize": true}
	if m.ABI == "c0" {
		names["run"] = true
	} else {
		for _, t := range m.Tools {
			names[t.Export()] = true
		}
		for name := range c.ExportedFunctions() {
			if strings.HasPrefix(name, "vmcp_tool_") && !names[name] {
				return fmt.Errorf("undeclared export %s", name)
			}
		}
	}
	for name := range names {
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
