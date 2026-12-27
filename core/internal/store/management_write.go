package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/jackc/pgx/v5"
)

type ManagementActor struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Issuer  string `json:"issuer,omitempty"`
	Subject string `json:"subject,omitempty"`
	Prefix  string `json:"prefix,omitempty"`
}
type managementKey struct{}
type managementRequest struct {
	Actor ManagementActor
	Route string
}

func WithManagementActor(ctx context.Context, a ManagementActor, route string) context.Context {
	return context.WithValue(ctx, managementKey{}, managementRequest{a, route})
}
func ManagementTokenPrefix(token string) string {
	if len(token) != len("vmcpa_")+43 || !strings.HasPrefix(token, "vmcpa_") {
		return ""
	}
	return token[:keyPrefixLen]
}

type historyTarget struct{ kind, key string }
type historyState struct {
	id, name string
	values   map[string]any
}
type historyWrite struct {
	request managementRequest
	before  map[historyTarget]historyState
	err     error
}

// Capture the first state only. Apply may edit the same target several times.
func (t *Tx) watch(ctx context.Context, kind, key string) {
	h := t.history
	if h == nil || h.err != nil || key == "" {
		return
	}
	k := historyTarget{kind, key}
	if (kind == "audit-settings" && strings.Contains(h.request.Route, "/{slug}/audit-settings")) || (kind == "invocation-security" && strings.Contains(h.request.Route, "/{slug}/invocation-security")) {
		return
	}
	if _, ok := h.before[k]; ok {
		return
	}
	h.before[k], h.err = t.historyState(ctx, k)
}
func (t *Tx) created(kind, key string) {
	if t.history != nil && key != "" {
		k := historyTarget{kind, key}
		if _, ok := t.history.before[k]; !ok {
			t.history.before[k] = historyState{}
		}
	}
}
func historyDiff(a, b map[string]any) map[string]any {
	out := map[string]any{}
	fields := map[string]bool{}
	for k := range a {
		fields[k] = true
	}
	for k := range b {
		fields[k] = true
	}
	for k := range fields {
		old, had := a[k]
		next, has := b[k]
		// Sparse tool preferences omit disabled directions.
		if strings.HasPrefix(k, "capture.") {
			if !had {
				old, had = false, true
			}
			if !has {
				next, has = false, true
			}
		}
		if had == has && reflect.DeepEqual(old, next) {
			continue
		}
		if strings.HasPrefix(k, "!") {
			if old != nil || next != nil {
				out[strings.TrimPrefix(k, "!")] = map[string]bool{"redacted": true}
			}
			continue
		}
		d := map[string]any{}
		if had {
			d["old"] = old
		}
		if has {
			d["new"] = next
		}
		out[k] = d
	}
	return out
}
func (t *Tx) flushHistory(ctx context.Context) error {
	h := t.history
	if h == nil {
		return nil
	}
	if h.err != nil {
		return h.err
	}
	if len(h.before) == 0 {
		return nil
	}
	a := h.request.Actor
	key := a.Type + ":" + a.ID
	if a.Type == "oidc" {
		key = a.Type + ":" + a.Issuer + "#" + a.Subject
	}
	op, err := audit.NewID()
	if err != nil {
		return err
	}
	var ref *string
	if e, ok := audit.Transaction(ctx); ok && audit.ValidID(e.OperationID) {
		op = e.OperationID
		ref = &op
	}
	for k, old := range h.before {
		next, err := t.historyState(ctx, k)
		if err != nil {
			return err
		}
		diff := historyDiff(old.values, next.values)
		if len(diff) == 0 {
			continue
		}
		action := "update"
		target := next
		switch {
		case k.kind == "jwt" || k.kind == "sessions":
			action = "revoke"
		case old.id == "":
			action = "create"
		case next.id == "":
			action = "delete"
			target = old
		case strings.HasSuffix(h.request.Route, "/rotate"):
			action = "rotate"
		case strings.HasSuffix(h.request.Route, "/revoke"):
			action = "revoke"
		}
		_, err = t.q.Exec(ctx, `INSERT INTO management_changes(actor_key,actor,resource_type,resource_id,resource_name,action,operation_id,audit_operation_id,changes) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, key, a, k.kind, target.id, target.name, action, op, ref, diff)
		if err != nil {
			return err
		}
	}
	return nil
}

// Each projection explicitly selects displayable fields. Fields prefixed with !
// are used for equality only and never serialized into the history row.
var historyQueries = map[string]string{
	"management-mcp":   `SELECT $1::text id, 'Management MCP' slug, grants FROM management_mcp_settings WHERE singleton`,
	"jwt":              `SELECT encode(sha256(token_hash),'hex') id,'JWT' slug,expires_at FROM revoked_jwts WHERE token_hash=decode($1,'hex')`,
	"sessions":         `SELECT $1::text id,(($1::text)::jsonb->>1) slug,count(*) active FROM browser_sessions WHERE issuer=(($1::text)::jsonb->>0) AND subject=(($1::text)::jsonb->>1) AND revoked_at IS NULL`,
	"team":             "SELECT id,slug,name,issuer,group_value FROM teams WHERE slug=$1",
	"project":          "SELECT id,slug,name,owner_team_id FROM projects WHERE slug=$1",
	"admin-token":      "SELECT id,slug,description,scope,token_prefix,expires_at,revoked_at FROM admin_tokens WHERE slug=$1",
	"agent-key":        `SELECT id,slug,description,key_prefix,expires_at,revoked_at,ip_allowlist,rate_limit_per_minute,audit_correlation,discovery_only,ARRAY(SELECT virtual_server_id FROM agent_key_servers WHERE agent_key_id=a.id ORDER BY 1) servers FROM agent_keys a WHERE slug=$1`,
	"identity-binding": `SELECT id,slug,description,enabled,audit_correlation,conditions AS "!conditions",ip_allowlist,rate_limit_per_minute,ARRAY(SELECT virtual_server_id FROM identity_binding_servers WHERE binding_id=b.id ORDER BY 1) servers FROM identity_bindings b WHERE slug=$1`,
	"role":             `SELECT id,slug,name,description,ARRAY(SELECT permission_id FROM authorization_role_permissions WHERE role_id=r.id ORDER BY 1) permissions FROM authorization_roles r WHERE slug=$1`,
	"role-assignment":  `SELECT id,id::text slug,role_ids,principal_kind,issuer,principal_id,mapping_id,scope_kind,scope_id,owner_team_id,capture_scopes,enabled FROM authorization_assignments WHERE id::text=$1`,
	"identity-mapping": `SELECT id,name slug,name,description,issuer,principal_kind,conditions AS "!conditions",enabled FROM authorization_mappings WHERE id::text=$1`,
	"plugin":           `SELECT id,name slug,name,version,enabled,scope,team_id,settings->'memoryMiB' AS "memoryMiB",settings->'calls' calls,settings->'parallel' AS "parallel",settings->'timeoutMs' AS "timeoutMs",settings->'bytes' bytes,settings->'pool' pool FROM plugin_versions WHERE id::text=$1`,
	"virtual-server": `SELECT id,slug,name,description,enabled,auth_required,project_id,omni_enabled,rate_limit_per_minute,client_features,pii_config AS "!pii",tool_policy AS "!policy",guidance AS "!guidance",upstream_metadata AS "!upstreamMetadata",
 (SELECT jsonb_agg(jsonb_build_object('upstream',upstream_id,'tool',tool_name,'alias',alias,'description',description,'position',position) ORDER BY position) FROM virtual_server_tools WHERE virtual_server_id=v.id) tools,
 (SELECT jsonb_agg(jsonb_build_object('upstream',upstream_id,'name',CASE WHEN kind='prompt' THEN name ELSE encode(sha256(convert_to(name,'UTF8')),'hex') END,'kind',kind,'alias',alias,'description',description,'position',position) ORDER BY position) FROM virtual_catalog WHERE virtual_server_id=v.id) catalog
 FROM virtual_servers v WHERE slug=$1`,
	"upstream": `SELECT id,slug,name,description,enabled,kind,transport,owner_team_id,rest_concurrent,rest_per_minute,url AS "!url",fallback_urls AS "!fallbackUrls",ca_pem AS "!ca",client_cert_pem AS "!certificate",tls_server_name,oauth_token_url AS "!tokenUrl",oauth_client_id,oauth_scopes,oauth_audience,caller_context AS "!callerContext",request_header_mappings AS "!headerMappings",local_config AS "!local",
 (SELECT plugin_id FROM composite_bindings WHERE upstream_id=upstreams.id) plugin,
 (SELECT jsonb_agg(jsonb_build_object('tool',tool,'dependency',dependency,'target',target_id,'operation',operation) ORDER BY tool,dependency) FROM composite_dependencies WHERE upstream_id=upstreams.id) dependencies,
 (SELECT jsonb_agg(name ORDER BY name) FROM upstream_tools WHERE upstream_id=upstreams.id) tools,
 (SELECT jsonb_agg(md5(definition::text) ORDER BY name) FROM upstream_tools WHERE upstream_id=upstreams.id) AS "!toolDefinitions",
 (SELECT jsonb_agg(md5(definition::text) ORDER BY kind,name) FROM upstream_catalog WHERE upstream_id=upstreams.id) AS "!catalogDefinitions",encrypted_headers AS "!headers",encrypted_client_key AS "!clientKey",encrypted_oauth_secret AS "!oauthSecret",encrypted_rest_config AS "!rest"
 FROM upstreams WHERE slug=$1`,
	"tool-grant":          `SELECT concat_ws('/',virtual_server_id,upstream_id,tool_name) id,tool_name slug,status,reason FROM tool_grants WHERE virtual_server_id=split_part($1,'/',1)::uuid AND upstream_id=split_part($1,'/',2)::uuid AND concat_ws('/',virtual_server_id,upstream_id,tool_name)=$1`,
	"audit-settings":      `SELECT $1::text id,$1::text slug,settings->'mode' mode,settings->'retentionDays' AS "retentionDays",settings->'maxPayloadBytes' AS "maxPayloadBytes",settings->'scopes' scopes,settings->'exportPayloads' AS "exportPayloads",settings->'omni' omni,settings->'rules' AS "!rules",settings->'virtualServers' AS "!virtualServers",settings->'upstreams' AS "!upstreams" FROM audit_settings`,
	"admission-settings":  `SELECT $1::text id,$1::text slug,settings->'total' total,settings->'perServer' AS "perServer",settings->'perPrincipal' AS "perPrincipal" FROM admission_settings`,
	"invocation-security": `SELECT $1::text id,$1::text slug,ciphertext AS "!security" FROM invocation_security`,
}

func (t *Tx) historyState(ctx context.Context, k historyTarget) (historyState, error) {
	var s historyState
	query, ok := historyQueries[k.kind]
	if !ok {
		return s, errors.New("missing management history projection")
	}
	err := t.q.QueryRow(ctx, "SELECT x.id::text,x.slug,to_jsonb(x)-'id' FROM ("+query+") x", k.key).Scan(&s.id, &s.name, &s.values)
	if errors.Is(err, pgx.ErrNoRows) {
		return historyState{}, nil
	}
	if err != nil {
		return s, err
	}
	// Compare decrypted values only in memory. Random encryption nonces
	// must not turn unchanged credentials into apparent changes.
	for field, purpose := range map[string]string{"!headers": "upstream.headers", "!clientKey": "upstream.client_key", "!oauthSecret": "upstream.oauth_secret", "!rest": "upstream.rest_config", "!security": "configuration"} {
		raw, ok := s.values[field].(string)
		if !ok || raw == "" {
			continue
		}
		data, err := hex.DecodeString(strings.TrimPrefix(raw, `\x`))
		if err != nil {
			return s, err
		}
		if len(data) == 0 {
			delete(s.values, field)
			continue
		}
		entity := s.id
		if field == "!security" {
			entity = "invocation-security"
		}
		plain, err := t.box.OpenBound(data, entity, purpose)
		if err != nil {
			return s, err
		}
		s.values[field] = plain
		if field == "!rest" || field == "!security" {
			var cfg map[string]any
			if json.Unmarshal(plain, &cfg) == nil {
				delete(cfg, "revision")
				if field == "!security" {
					projectSecurity(s.values, cfg)
				}
				if field == "!rest" {
					for _, name := range []string{"forwardIdentity", "requireIdentity", "allowInsecureHttp", "timeoutSeconds"} {
						s.values[name] = cfg[name]
						delete(cfg, name)
					}
					if ops, ok := cfg["operations"].([]any); ok {
						for _, v := range ops {
							op, _ := v.(map[string]any)
							name, _ := op["name"].(string)
							s.values["operations."+name] = map[string]any{"enabled": op["enabled"], "method": op["method"], "description": op["description"]}
							delete(op, "enabled")
							delete(op, "method")
							delete(op, "description")
						}
					}
				}
				s.values[field] = cfg
			}
		}
	}
	if k.kind == "virtual-server" {
		// Key selections by stable identity so one alias edit does not copy the whole catalog.
		for _, field := range []string{"tools", "catalog"} {
			items, _ := s.values[field].([]any)
			delete(s.values, field)
			for _, raw := range items {
				item, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				id := field + "." + item["upstream"].(string) + "."
				if field == "tools" {
					id += item["tool"].(string)
				} else {
					id += item["kind"].(string) + "." + item["name"].(string)
				}
				s.values[id] = item
			}
		}
	}
	if strings.Contains(t.history.request.Route, "/{slug}/audit-settings") {
		settings, err := t.AuditSettings(ctx)
		if err != nil {
			return s, err
		}
		rules := settings.Upstreams[k.key]
		if k.kind == "virtual-server" {
			rules = settings.VirtualServers[k.key]
		}
		s.values = map[string]any{"!auditRules": rules}
		c := settings.Local[s.id]
		if k.kind == "virtual-server" {
			s.values["capture.request"] = c.Server.Request
			s.values["capture.response"] = c.Server.Response
		}
		for n, v := range c.Tools {
			s.values["capture."+n+".request"] = v.Request
			s.values["capture."+n+".response"] = v.Response
		}
	}
	if strings.Contains(t.history.request.Route, "/{slug}/invocation-security") {
		settings, err := t.InvocationSecurity(ctx)
		if err != nil {
			return s, err
		}
		var policy map[string]any
		if err := json.Unmarshal(mustJSON(settings.Upstreams[s.id]), &policy); err != nil {
			return s, err
		}
		s.values = map[string]any{"!invocationSecurity": policy}
		projectSecurity(s.values, policy)
	}
	return s, nil
}

func (t *Tx) WatchLocalAudit(ctx context.Context, kind, slug string) {
	t.watch(ctx, strings.ReplaceAll(kind, "_", "-"), slug)
}

// Revocations historically emit admission and outcome only. Keep that audit
// contract while committing the revocation and its history together.
func (s *Store) DoRevocation(ctx context.Context, fn func(*Tx) error) error {
	req, ok := ctx.Value(managementKey{}).(managementRequest)
	if !ok {
		return errors.New("missing revocation actor")
	}
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		t := &Tx{q: tx, history: &historyWrite{request: req, before: map[historyTarget]historyState{}}}
		if _, err := t.LockRevision(ctx); err != nil {
			return err
		}
		if err := fn(t); err != nil {
			return err
		}
		return t.flushHistory(ctx)
	})
}
func (t *Tx) RevokeManagementJWT(ctx context.Context, hash []byte, expires time.Time) error {
	t.watch(ctx, "jwt", hex.EncodeToString(hash))
	_, err := t.q.Exec(ctx, `INSERT INTO revoked_jwts(token_hash,expires_at) VALUES($1,$2) ON CONFLICT(token_hash) DO UPDATE SET expires_at=GREATEST(revoked_jwts.expires_at,EXCLUDED.expires_at)`, hash, expires)
	return err
}
func (t *Tx) RevokeManagementSessions(ctx context.Context, issuer, subject string) error {
	key, _ := json.Marshal([]string{issuer, subject})
	t.watch(ctx, "sessions", string(key))
	_, err := t.q.Exec(ctx, `UPDATE browser_sessions SET revoked_at=now() WHERE issuer=$1 AND subject=$2 AND revoked_at IS NULL`, issuer, subject)
	return err
}

// Split public policy fields from private service configuration. The caller
// keeps the remaining object under a redacted key for equality checks only.
func projectSecurity(out, policy map[string]any) {
	if tools, ok := policy["tools"].(map[string]any); ok {
		for name, raw := range tools {
			rule, _ := raw.(map[string]any)
			for _, field := range []string{"retry", "readOnly", "identity", "stepUp", "approvalServices", "shareFields"} {
				if v, ok := rule[field]; ok {
					out["tools."+name+"."+field] = v
					delete(rule, field)
				}
			}
		}
	}
	if services, ok := policy["services"].(map[string]any); ok {
		for name, raw := range services {
			service, _ := raw.(map[string]any)
			for _, field := range []string{"authType", "timeoutSeconds"} {
				if v, ok := service[field]; ok {
					out["services."+name+"."+field] = v
					delete(service, field)
				}
			}
		}
	}
}
