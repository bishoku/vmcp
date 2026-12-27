package controlplane

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const managementRoute = "POST /api/v1/mcp"

type object = map[string]any
type managementAuditKey struct{}
type managementAudit struct {
	target string
	failed bool
}

func (s *Server) managementSettings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if r.Method == "PUT" {
		v, err := requiredAuthorizationMatch(r)
		if err != nil {
			return err
		}
		var in struct {
			Grants map[string][]string `json:"grants"`
		}
		if err = decode(r, &in); err != nil {
			return err
		}
		err = s.Store.Do(ctx, func(t *store.Tx) error {
			return t.SetMCPSettings(ctx, store.MCPSettings{Version: v, Grants: in.Grants})
		})
		if err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}
	v, err := s.Store.Reader().MCPSettings(ctx)
	if err != nil {
		return err
	}
	p, err := s.Store.ConfigurationAuthorization(ctx)
	if err != nil {
		return err
	}
	roles := []object{{"id": "platform-administrator", "name": "Platform administrator"}}
	for _, r := range p.Policy.Roles {
		roles = append(roles, object{"id": r.ID, "name": r.Name})
	}
	setETag(w, v.Version)
	return writeJSON(w, 200, object{"enabled": s.ManagementMCP, "roles": roles, "version": v.Version, "grants": v.Grants})
}

//go:embed management_tools.json
var managementDefinitions []byte

type managementTool struct {
	definition    object
	input, output *jsonschema.Schema
}

func managementTools() []managementTool {
	var wire struct{ Tools []object }
	if err := json.Unmarshal(managementDefinitions, &wire); err != nil {
		panic(err)
	}
	compile := func(doc any) *jsonschema.Schema {
		c := jsonschema.NewCompiler()
		const path = "urn:vmcp:schema"
		if err := c.AddResource(path, doc); err != nil {
			panic(err)
		}
		return c.MustCompile(path)
	}
	var tools []managementTool
	for _, t := range wire.Tools {
		tools = append(tools, managementTool{t, compile(t["inputSchema"]), compile(t["outputSchema"])})
	}
	return tools
}

func (s *Server) managementHandler() http.Handler {
	slots := make(chan struct{}, 4)
	tools := managementTools()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 429)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		meta := &managementAudit{target: managementRoute}
		r = r.WithContext(context.WithValue(ctx, managementAuditKey{}, meta))
		var p *principal
		var err error
		if len(r.Header.Values("Authorization")) == 1 && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer vmcpa_") {
			p, err = s.authorize(r)
		}
		if err != nil {
			apierror.Write(w, r, err, s.Log)
			return
		}
		if p == nil || p.Via != "admin-token" {
			err = apierror.Unauthorized()
			w.Header().Set("WWW-Authenticate", "Bearer")
		} else if len(r.Header.Values("Origin")) != 0 {
			err = apierror.Forbidden("browser origins unsupported")
		}
		if err != nil {
			s.recordDenial(r, p, err)
			apierror.Write(w, r, err, s.Log)
			return
		}
		err = s.audited(func(w http.ResponseWriter, r *http.Request) error {
			ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if ct != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
				return apierror.New(415, "invalid_media_type", "JSON required", "expected application/json")
			}
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
			if err != nil {
				return apierror.New(413, "invalid_body", "Invalid body", "maximum request size 64 KiB")
			}
			msg, err := mcp.Decode(raw)
			if err != nil {
				meta.failed = true
				return writeJSON(w, 200, mcp.NewErrorResponse(mcp.ID{}, mcp.CodeInvalidRequest, "invalid request"))
			}
			if failure := mcp.ValidateModern(r.Header, msg); failure != nil {
				meta.failed = true
				return writeJSON(w, 200, failure)
			}
			ctx := r.Context()
			admission, err := s.Store.ConfigurationAuthorization(ctx)
			if err != nil {
				return err
			}
			policy := (payloadPolicy{Policy: admission.Policy}).effective(p)
			who := payloadPrincipal(p)
			op := store.ConfigurationOperation{Family: "self", Verb: "read", GlobalAdmin: p.Role == "admin"}
			ctx = store.WithConfigurationPolicy(ctx, policy, who, op)
			var reply *mcp.Message
			err = s.Store.ConfigurationRead(ctx, func(ctx context.Context) error {
				tx := s.Store.Reader()
				matrix, err := tx.MCPSettings(ctx)
				if err != nil {
					return err
				}
				session := managementRead{tx: tx, ctx: ctx, who: who, admin: op.GlobalAdmin, version: matrix.Version, meta: meta}
				for _, tool := range tools {
					name := tool.definition["name"].(string)
					q := managementPolicy(policy, who, matrix.Grants, name, op.GlobalAdmin)
					if len(q.Assignments) > 0 {
						session.tools = append(session.tools, tool)
						session.policies = append(session.policies, q)
					}
				}
				if len(session.tools) == 0 {
					return apierror.Forbidden("management MCP disabled for this identity")
				}
				reply, err = session.dispatch(msg)
				return err
			})
			if err != nil {
				return err
			}
			mcp.CompleteResult(msg.Method, reply)
			return writeJSON(w, 200, reply)
		}, w, r, p)
		if err != nil {
			apierror.Write(w, r, err, s.Log)
		}
	})
}

// Grant the channel only on the assignments that open this specific tool.
// Never mutate the shared authorization snapshot.
func managementPolicy(p authz.Policy, who authz.Principal, grants map[string][]string, name string, admin bool) authz.Policy {
	assignments := p.Assignments
	p.Assignments = nil
	for _, a := range assignments {
		if !a.Enabled || a.MappingID != "" || a.Principal != who || admin != (a.ID == "platform-administrator") {
			continue
		}
		var ids []string
		for _, id := range a.IDs() {
			if slices.Contains(grants[id], name) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			a.RoleID = ""
			a.RoleIDs = ids
			p.Assignments = append(p.Assignments, a)
		}
	}
	return p
}

type managementRead struct {
	ctx      context.Context
	tx       *store.Tx
	who      authz.Principal
	admin    bool
	version  int64
	tools    []managementTool
	policies []authz.Policy
	policy   authz.Policy
	meta     *managementAudit
}

func (s *managementRead) use(name string) *managementTool {
	for i, t := range s.tools {
		if t.definition["name"] == name {
			s.policy = s.policies[i]
			s.ctx = s.context("self", "")
			return &t
		}
	}
	return nil
}
func (s *managementRead) context(family, action string) context.Context {
	return store.WithConfigurationPolicy(s.ctx, s.policy, s.who, store.ConfigurationOperation{Family: family, Verb: "read", Action: action, GlobalAdmin: s.admin})
}

var errInvisible = errors.New("not_found_or_not_permitted")
var errArguments = errors.New("invalid arguments")

func (s *managementRead) dispatch(msg *mcp.Message) (*mcp.Message, error) {
	invalid := func() (*mcp.Message, error) {
		s.meta.failed = true
		return mcp.NewErrorResponse(msg.ID, -32602, "invalid parameters"), nil
	}
	var params object
	if json.Unmarshal(msg.Params, &params) != nil {
		return invalid()
	}
	delete(params, "_meta")
	name, _ := params["name"].(string)
	args, _ := params["arguments"].(object)
	var result object
	var err error
	switch msg.Method {
	case "tools/list", mcp.MethodDiscover, "resources/list", "resources/templates/list", "prompts/list":
		if len(params) != 0 {
			return invalid()
		}
	case "tools/call", "prompts/get":
		if args == nil || len(params) != 2 {
			return invalid()
		}
	case "resources/read":
		if len(params) != 1 {
			return invalid()
		}
	default:
		s.meta.failed = true
		return mcp.NewErrorResponse(msg.ID, -32601, "method unavailable"), nil
	}
	s.meta.target = msg.Method
	switch msg.Method {
	case mcp.MethodDiscover:
		caps := mcp.ServerCapabilities{Tools: &mcp.ToolsCapability{}, Resources: &mcp.ResourcesCapability{}}
		if s.use("inspect") != nil || s.use("diagnose") != nil {
			caps.Prompts = &mcp.ToolsCapability{}
		}
		d := mcp.DiscoverServer("MCP for VMCP", managementInstructions, caps)
		d.SupportedVersions = []string{mcp.ProtocolVersion20260728}
		return mcp.NewResult(msg.ID, d)
	case "tools/list":
		list := []object{}
		for _, t := range s.tools {
			list = append(list, t.definition)
		}
		result = object{"tools": list}
	case "tools/call":
		t := s.use(name)
		if t == nil {
			return invalid()
		}
		s.meta.target += "/" + name
		if t.input.Validate(args) != nil {
			return invalid()
		}
		var data object
		data, err = s.execute(name, args)
		if err == nil {
			ev, _ := audit.Transaction(s.ctx)
			data["requestId"] = ev.RequestID
			data["observedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
			raw, _ := json.Marshal(data)
			var wire object
			if len(raw) > 512<<10 || json.Unmarshal(raw, &wire) != nil || t.output.Validate(wire) != nil {
				return nil, errors.New("management result outside contract")
			}
			result = object{"isError": false, "structuredContent": data, "content": []object{{"type": "text", "text": string(raw)}}}
		}
	default:
		result, err = s.guidance(msg.Method, params)
	}
	if errors.Is(err, errArguments) {
		return invalid()
	}
	var problem *apierror.Error
	if errors.Is(err, errInvisible) || errors.As(err, &problem) && (problem.Status == 403 || problem.Status == 404) {
		s.meta.failed = true
		if msg.Method != "tools/call" {
			return invalid()
		}
		result = object{"isError": true, "content": []object{{"type": "text", "text": errInvisible.Error()}}}
	} else if err != nil {
		return nil, err
	}
	return mcp.NewResult(msg.ID, result)
}
