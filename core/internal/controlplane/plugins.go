package controlplane

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/bishoku/vmcp/core/internal/toolschema"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

func pluginRoute(r *http.Request) bool {
	switch r.Pattern {
	case "GET /api/v1/plugins/{id}/changes", "GET /api/v1/plugins", "GET /api/v1/plugins/{id}", "POST /api/v1/plugins", "PUT /api/v1/plugins/{id}", "DELETE /api/v1/plugins/{id}":
		return true
	}
	return false
}

func pluginActor(r *http.Request) plugins.Actor {
	p := r.Context().Value(principalKey{}).(*principal)
	return plugins.Actor{Kind: p.Via, ID: p.ID, Issuer: p.Issuer}
}

func pluginError(detail string) error {
	return apierror.Validation([]apierror.FieldError{{Message: detail}})
}

func (s *Server) pluginOptions(w http.ResponseWriter, r *http.Request) error {
	items, err := s.Store.Reader().PluginOptions(r.Context(), r.PathValue("slug"))
	if err != nil {
		return err
	}
	out := map[string]any{"items": items}
	if r.URL.Query().Get("targets") == "true" {
		targets, err := s.Store.Reader().CompositeTargetOptions(r.Context(), r.PathValue("slug"), "")
		if err != nil {
			return err
		}
		out["targets"] = targets
	}
	return writeJSON(w, 200, out)
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) error {
	items, err := s.Store.Reader().Plugins(r.Context())
	if err != nil {
		return err
	}
	uses, err := s.Store.Reader().PluginUses(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"items": items, "defaults": plugins.Defaults(), "uses": uses})
}

func (s *Server) getPlugin(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !audit.ValidID(id) {
		return pluginError("invalid plugin ID")
	}
	v, err := s.Store.Reader().Plugin(r.Context(), id)
	if err != nil {
		return err
	}
	setETag(w, v.Revision)
	return writeJSON(w, 200, v)
}

// Reject ambiguous options and manifests before encoding/json can merge duplicate
// fields. Do not echo parser diagnostics containing untrusted package data.
func pluginJSON(raw []byte, dst any) bool {
	return toolschema.UnambiguousJSON(raw) && contract.Decode(raw, dst) == nil
}

type pluginUpload struct {
	Repository string            `json:"repository"`
	Scope      string            `json:"scope"`
	Team       string            `json:"team,omitempty"`
	Settings   *plugins.Settings `json:"settings,omitempty"`
}

const optionLimit = 16 << 10

func readUpload(w http.ResponseWriter, r *http.Request) (pluginUpload, []byte, error) {
	var opts pluginUpload
	bad := pluginError("expected metadata JSON and one package file up to 16 MiB")
	r.Body = http.MaxBytesReader(w, r.Body, contract.MaxPackage+optionLimit+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return opts, nil, bad
	}
	var raw []byte
	metadata := false
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return opts, nil, bad
		}
		switch part.FormName() {
		case "metadata":
			b, err := io.ReadAll(io.LimitReader(part, optionLimit+1))
			if metadata || err != nil || len(b) > optionLimit || !pluginJSON(b, &opts) {
				return opts, nil, bad
			}
			metadata = true
		case "package":
			if raw != nil {
				return opts, nil, bad
			}
			raw, err = io.ReadAll(io.LimitReader(part, contract.MaxPackage+1))
			if err != nil || len(raw) == 0 || len(raw) > contract.MaxPackage {
				return opts, nil, bad
			}
		default:
			return opts, nil, bad
		}
	}
	if !metadata || len(raw) == 0 {
		return opts, nil, bad
	}
	if !plugins.ValidRepository(opts.Repository) {
		return opts, nil, pluginError("provide an HTTPS repository URL without credentials, query or fragment")
	}
	return opts, raw, nil
}

// Validate only. No uploaded module is instantiated or executed in the control plane.
func inspectPlugin(ctx context.Context, raw []byte) (plugins.Version, error) {
	var p contract.Package
	var v plugins.Version
	if !pluginJSON(raw, &p) || !plugins.ValidIdentifier(p.Manifest.Name) || !plugins.ValidIdentifier(p.Manifest.Version) {
		return v, pluginError("invalid plugin package or manifest")
	}
	if err := contract.CheckProfile(p); err != nil {
		return v, pluginError(err.Error())
	}
	for _, name := range p.Manifest.Dependencies {
		if !plugins.ValidIdentifier(name) {
			return v, pluginError("invalid dependency name")
		}
	}
	v.Tools = make([]toolschema.PluginTool, 0, len(p.Manifest.Tools))
	seen := map[string]bool{}
	v.Dependencies = append([]string{}, p.Manifest.Dependencies...)
	for _, entry := range p.Manifest.Tools {
		tool := toolschema.PluginTool(entry)
		if err := tool.Validate(); err != nil {
			return v, pluginError(err.Error())
		}
		v.Tools = append(v.Tools, tool)
		for _, name := range tool.Dependencies {
			if !seen[name] {
				seen[name] = true
				v.Dependencies = append(v.Dependencies, name)
			}
		}
	}
	runtime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(4096))
	defer runtime.Close(context.Background())
	code, err := contract.Compile(ctx, runtime, p)
	if err != nil {
		return v, pluginError("invalid WASM, manifest, ABI or imports")
	}
	if err := contract.CheckReset(code); err != nil {
		return v, pluginError(err.Error())
	}
	// Compare signatures with the trusted host implementation, including WASI.
	_, err = wasi_snapshot_preview1.Instantiate(ctx, runtime)
	if err != nil {
		return v, err
	}
	if err := contract.CheckWASI(code, runtime.Module(wasi_snapshot_preview1.ModuleName)); err != nil {
		return v, pluginError(err.Error())
	}
	v.Name = p.Manifest.Name
	v.Version = p.Manifest.Version
	v.ABI = p.Manifest.ABI

	v.SourceCheck = p.SourceCheck
	v.MinPages = code.ExportedMemories()["memory"].Min()
	return v, nil
}

// Bound simultaneous multipart buffers and compiler allocations per control process.
var pluginUploadSlot = make(chan struct{}, 1)

func (s *Server) uploadPlugin(w http.ResponseWriter, r *http.Request) error {
	select {
	case pluginUploadSlot <- struct{}{}:
		defer func() { <-pluginUploadSlot }()
	default:
		return apierror.New(429, "upload_busy", "Upload busy", "retry after the current upload finishes")
	}
	opts, raw, err := readUpload(w, r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	v, err := inspectPlugin(ctx, raw)
	if err != nil {
		return err
	}
	v.Repository = opts.Repository
	v.UploadedBy = pluginActor(r)
	v.Configuration = plugins.Configuration{Scope: opts.Scope, Team: opts.Team, Enabled: true, Settings: plugins.Defaults()}
	if opts.Settings != nil {
		v.Settings = *opts.Settings
	}
	// Expensive validation finishes before acquiring the configuration revision lock.
	err = s.Store.Do(ctx, func(tx *store.Tx) error {
		var err error
		v, err = tx.CreatePlugin(ctx, v, raw)
		return err
	})
	if err != nil {
		return err
	}
	s.setRevision(w, r)
	w.Header().Set("Location", "/api/v1/plugins/"+v.ID)
	setETag(w, v.Revision)
	return writeJSON(w, 201, v)
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !audit.ValidID(id) {
		return pluginError("invalid plugin ID")
	}
	rev, err := requiredAuthorizationMatch(r)
	if err != nil {
		return err
	}
	if err = s.Store.Do(r.Context(), func(tx *store.Tx) error { return tx.DeletePlugin(r.Context(), id, rev) }); err != nil {
		return err
	}
	s.setRevision(w, r)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) updatePlugin(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !audit.ValidID(id) {
		return pluginError("invalid plugin ID")
	}
	revision, err := requiredAuthorizationMatch(r)
	if err != nil {
		return err
	}
	var input struct {
		Scope    string           `json:"scope"`
		Team     string           `json:"team,omitempty"`
		Enabled  *bool            `json:"enabled"`
		Settings plugins.Settings `json:"settings"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, optionLimit))
	if err != nil || !pluginJSON(raw, &input) || input.Enabled == nil {
		return pluginError("provide scope, enabled and complete settings")
	}
	cfg := plugins.Configuration{Scope: input.Scope, Team: input.Team, Enabled: *input.Enabled, Settings: input.Settings}
	var v plugins.Version
	err = s.Store.Do(r.Context(), func(tx *store.Tx) error {
		var err error
		v, err = tx.UpdatePlugin(r.Context(), id, revision, cfg, pluginActor(r))
		return err
	})
	if err != nil {
		return err
	}
	s.setRevision(w, r)
	setETag(w, v.Revision)
	return writeJSON(w, 200, v)
}

func (s *Server) pluginChanges(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !audit.ValidID(id) {
		return pluginError("invalid plugin ID")
	}
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return pluginError("before must be a positive revision")
		}
		before = n
	}
	changes, err := s.Store.Reader().PluginChanges(r.Context(), id, before)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"items": changes})
}
