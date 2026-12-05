package contract

import (
	"bytes"
	"errors"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// CheckWASI compares the allowed imports to the actual host signatures before
// a package is accepted or the gateway reports a publication ready.
func CheckWASI(code wazero.CompiledModule, host api.Module) error {
	exports := host.ExportedFunctionDefinitions()
	for _, f := range code.ImportedFunctions() {
		mod, name, _ := f.Import()
		if mod != wasi_snapshot_preview1.ModuleName {
			continue
		}
		want := exports[name]
		if want == nil || !bytes.Equal(f.ParamTypes(), want.ParamTypes()) || !bytes.Equal(f.ResultTypes(), want.ResultTypes()) {
			return errors.New("invalid WASI signature")
		}
	}
	return nil
}

// CheckProfile applies to finished artifacts. A source manifest alone has no
// sourceCheck. The declaration is unsigned and still requires trusted authors.
func CheckProfile(p Package) error {
	if p.Manifest.ABI != "c1" || p.SourceCheck != StatelessProfile {
		return errors.New("expected a checked c1 package. Update the SDK entry points and rebuild a new version with vmcp-tools build")
	}
	return nil
}

// CheckReset inspects the ABI without executing untrusted code. The gateway
// separately probes the result before publishing an instance pool.
func CheckReset(code wazero.CompiledModule) error {
	f := code.ExportedFunctions()["vmcp_reset"]
	if f == nil || len(f.ParamTypes()) != 0 || !bytes.Equal(f.ResultTypes(), []byte{api.ValueTypeI32}) {
		return errors.New("expected vmcp_reset() i32. Export sdk.Reset as in the current template and rebuild a new version with vmcp-tools build")
	}
	return nil
}
