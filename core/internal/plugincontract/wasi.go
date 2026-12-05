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
