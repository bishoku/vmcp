package controlplane_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/store"
)

// A tiny reactor with a configurable reset result for admission and rollout tests.
func reactor(reset byte, exports ...string) []byte {
	wasm := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, b string) { wasm = append(wasm, id, byte(len(b))); wasm = append(wasm, b...) }
	section(1, "\x03\x60\x05\x7f\x7f\x7f\x7f\x7f\x01\x7f\x60\x00\x00\x60\x00\x01\x7f")
	section(2, "\x01\x07vmcp_c0\x08exchange\x00\x00")
	section(3, "\x02\x01\x02")
	section(5, "\x01\x00\x11")
	table := string([]byte{byte(len(exports) + 3)}) + "\x0b_initialize\x00\x01"
	for _, name := range exports {
		table += string([]byte{byte(len(name))}) + name + "\x00\x01"
	}
	section(7, table+"\x0avmcp_reset\x00\x02\x06memory\x02\x00")
	section(10, "\x02\x02\x00\x0b\x04\x00\x41"+string([]byte{reset})+"\x0b")
	return wasm
}

func testPackage(t *testing.T) []byte {
	tools := json.RawMessage(`[
 {"name":"overview","dependencies":["lookup"],"inputSchema":{"type":"object"},
 "outputSchema":{"type":"object","required":["result"],"properties":{"result":{"type":"object"}}}},
 {"name":"account","dependencies":["customer"],"inputSchema":{"type":"object"},
 "outputSchema":{"type":"object","required":["result"],"properties":{"result":{"type":"string"}}}}
 ]`)
	raw, err := json.Marshal(map[string]any{
		"sourceCheck": contract.StatelessProfile,
		"manifest":    map[string]any{"abi": "c1", "name": "example", "tools": tools, "version": "1.0.0"},
		"wasm":        reactor(0, "vmcp_tool_account", "vmcp_tool_overview"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func upload(t *testing.T, a *api, auth, metadata string, raw []byte, want int) plugins.Version {
	t.Helper()
	return uploadExpect(t, a, auth, metadata, raw, want, "")
}

func uploadExpect(t *testing.T, a *api, auth, metadata string, raw []byte, want int, detail string) plugins.Version {
	t.Helper()
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	if err := m.WriteField("metadata", metadata); err != nil {
		t.Fatal(err)
	}
	f, err := m.CreateFormFile("package", "plugin.vmcp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", a.srv.URL+"/api/v1/plugins", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+auth)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != want {
		t.Fatalf("upload got %d want %d: %s", resp.StatusCode, want, b)
	}
	if detail != "" && !bytes.Contains(b, []byte(detail)) {
		t.Fatalf("expected %q in upload response: %s", detail, b)
	}
	var v plugins.Version
	if want == 201 {
		if err = json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		if v.ID == "" || v.Digest != fmt.Sprintf("%x", sha256.Sum256(raw)) || resp.Header.Get("ETag") != "\"1\"" || bytes.Contains(b, []byte(`"wasm"`)) {
			t.Fatalf("bad upload response %s", b)
		}
	}
	return v
}

const tenantUpload = `{"repository":"https://git.example/org/project","scope":"tenant"}`
const teamUpload = `{"repository":"https://git.example/org/project","scope":"team","team":"crm"}`

func TestPluginLifecycle(t *testing.T) {
	a := setup(t)
	ctx := t.Context()
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://idp.example", "group": "owners"}, 200)
	for _, slug := range []string{"owned", "other"} {
		up := map[string]any{"slug": slug, "name": slug, "url": a.fixture.URL}
		if slug == "owned" {
			up["ownerTeam"] = "crm"
		}
		a.want("POST", "/api/v1/upstreams", up, 201)
	}
	reader, _ := payloadReader(t, a)
	raw := testPackage(t)
	upload(t, a, reader, tenantUpload, raw, 403)
	before, err := store.Revision(ctx, a.pool)
	if err != nil {
		t.Fatal(err)
	}
	v := upload(t, a, token, teamUpload, raw, 201)
	if v.Settings != plugins.Defaults() || v.UploadedBy.ID != "bootstrap" || !v.Enabled || v.Team != "crm" {
		t.Fatalf("unexpected defaults %+v", v)
	}
	after, err := store.Revision(ctx, a.pool)
	if err != nil || after <= before {
		t.Fatal("missing revision", err)
	}
	upload(t, a, token, teamUpload, append(raw, ' '), 409)
	shared := upload(t, a, token, tenantUpload, raw, 201)
	path := "/api/v1/plugins/" + v.ID
	for _, tc := range []struct{ method, path string }{{"GET", "/api/v1/plugins"}, {"GET", path}, {"GET", path + "/changes"}, {"PUT", path}, {"DELETE", path}} {
		status, _, _ := a.do(tc.method, tc.path, nil, map[string]string{"Authorization": "Bearer " + reader})
		if status != 403 {
			t.Fatalf("reader %s %d", tc.path, status)
		}
	}
	items := a.want("GET", "/api/v1/plugins", nil, 200)["items"].([]any)
	if len(items) != 2 {
		t.Fatal(items)
	}
	a.want("GET", path, nil, 200)
	check := func(id, slug string, want bool) {
		t.Helper()
		var uid string
		if err := a.pool.QueryRow(ctx, "SELECT id::text FROM upstreams WHERE slug=$1", slug).Scan(&uid); err != nil {
			t.Fatal(err)
		}
		_, err := a.control.Store.Reader().ResolvePlugin(ctx, id, uid)
		if (err == nil) != want {
			t.Fatalf("scope %s %s: %v", id, slug, err)
		}
	}
	check(v.ID, "owned", true)
	check(v.ID, "other", false)
	check(shared.ID, "other", true)
	for slug, n := range map[string]int{"owned": 2, "other": 1} {
		url := "/api/v1/upstreams/" + slug + "/plugin-options"
		status, _, _ := a.do("GET", url, nil, map[string]string{"Authorization": "Bearer " + reader})
		if status != 403 {
			t.Fatalf("reader options %d", status)
		}
		options := a.want("GET", url, nil, 200)["items"].([]any)
		if len(options) != n {
			t.Fatal(options)
		}
		for _, item := range options {
			o := item.(map[string]any)
			if len(o) != 5 || o["repository"] != nil || len(o["tools"].([]any)) != 2 || slug == "other" && o["id"] != shared.ID {
				t.Fatal(o)
			}
		}
	}
	if !v.BindingEligible || len(v.Tools) != 2 || v.Tools[1].Dependencies[0] != "customer" {
		t.Fatal(v.Tools)
	}
	save := func(rev string, c plugins.Configuration, want int) map[string]any {
		t.Helper()
		code, _, result := a.do("PUT", path, c, map[string]string{"If-Match": rev})
		if code != want {
			t.Fatalf("update %d want %d %+v", code, want, result)
		}
		return result
	}
	cfg := v.Configuration
	// Reject retired fields even alongside a valid dynamic pool.
	legacy, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{`"pool":{`, `"pool":{"instances":1,`},
		{`"pool":{`, `"pool":{"waiting":1,`},
		{`"settings":{`, `"settings":{"mode":"isolated",`},
		{`"settings":{`, `"settings":{"acceptSharedState":true,`},
	} {
		body := json.RawMessage(bytes.Replace(legacy, []byte(pair[0]), []byte(pair[1]), 1))
		if code, _, out := a.do("PUT", path, body, map[string]string{"If-Match": `"1"`}); code != 422 {
			t.Fatal(code, out)
		}
	}
	save("", cfg, 428)
	cfg.Scope = "tenant"
	cfg.Team = ""
	save("\"1\"", cfg, 409)
	cfg = v.Configuration
	cfg.Settings.MemoryMiB = 1
	save("\"1\"", cfg, 422)
	cfg.Settings.MemoryMiB = 32
	cfg.Settings.Pool.RetainMiB = 33
	save("\"1\"", cfg, 422)
	cfg.Settings.Pool.RetainMiB = 16
	cfg.Settings.Pool.MinIdle = new(0)
	save("\"1\"", cfg, 200)
	save("\"1\"", cfg, 412)
	cfg.Enabled = false
	saved := save("\"2\"", cfg, 200)
	if saved["bindingEligible"] != false || saved["settingsRevision"] != float64(2) || saved["revision"] != float64(3) {
		t.Fatal(saved)
	}
	check(v.ID, "owned", false)
	changes := a.want("GET", path+"/changes?before=3", nil, 200)["items"].([]any)
	if len(changes) != 2 || changes[0].(map[string]any)["revision"] != float64(2) {
		t.Fatal(changes)
	}
	a.want("GET", path+"/changes?before=-1", nil, 422)
	var blobs, history, mutations int
	if err := a.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plugin_artifacts),(SELECT count(*) FROM plugin_changes WHERE plugin_id=$1),(SELECT count(*) FROM audit_events WHERE stage='mutation' AND target=$2)`, v.ID, "plugin:"+v.ID).Scan(&blobs, &history, &mutations); err != nil || blobs != 1 || history != 3 || mutations != 3 {
		t.Fatal(blobs, history, mutations, err)
	}
	for _, tc := range []struct {
		id, rev     string
		want, count int
	}{{v.ID, "1", 412, 1}, {v.ID, "3", 204, 1}, {shared.ID, "1", 204, 0}} {
		if code, _, out := a.do("DELETE", "/api/v1/plugins/"+tc.id, nil, map[string]string{"If-Match": `"` + tc.rev + `"`}); code != tc.want {
			t.Fatalf("delete %d %+v", code, out)
		}
		if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM plugin_artifacts").Scan(&blobs); err != nil || blobs != tc.count {
			t.Fatal(blobs, err)
		}
	}
	a.want("GET", path, nil, 404)
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE stage='mutation' AND target=$1`, "plugin:"+v.ID).Scan(&mutations); err != nil || mutations != 4 {
		t.Fatal(mutations, err)
	}
}

func TestPluginInvalidUpload(t *testing.T) {
	a := setup(t)
	raw := testPackage(t)
	for _, meta := range []string{`{"scope":"tenant"}`, teamUpload, strings.Replace(tenantUpload, "git.example", "user:secret@git.example", 1), strings.Replace(tenantUpload, "project", "project?token=x", 1), strings.Replace(tenantUpload, "tenant", "team", 1), `{"scope":"tenant","Scope":"team","repository":"https://git.example/org/project"}`} {
		upload(t, a, token, meta, raw, 422)
	}
	for _, pair := range [][2]string{{"account", "unknown"}, {"account", "overview"}, {"inputSchema", "unknownSchema"}, {`"required":["result"]`, `"required":[]`}, {`"name":"overview"`, `"name":"overview","Name":"overview"`}} {
		upload(t, a, token, tenantUpload, bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1), 422)
	}
	var badImport struct {
		SourceCheck string          `json:"sourceCheck"`
		Manifest    json.RawMessage `json:"manifest"`
		WASM        []byte          `json:"wasm"`
	}
	if err := json.Unmarshal(raw, &badImport); err != nil {
		t.Fatal(err)
	}
	uploadExpect(t, a, token, tenantUpload, bytes.Replace(raw, []byte(contract.StatelessProfile), nil, 1), 422, "vmcp-tools build")
	for _, replacement := range []string{"nope_reset\x00\x02", "vmcp_reset\x00\x01"} {
		bad := badImport
		bad.WASM = bytes.Replace(bad.WASM, []byte("vmcp_reset\x00\x02"), []byte(replacement), 1)
		payload, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		uploadExpect(t, a, token, tenantUpload, payload, 422, "vmcp_reset() i32")
	}
	badImport.WASM = bytes.Replace(badImport.WASM, []byte("vmcp_c0"), []byte("network"), 1)
	denied, err := json.Marshal(badImport)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{denied, []byte("{}"), append(raw, 'x'), bytes.Replace(raw, []byte(`"c1"`), []byte(`"other"`), 1), bytes.Replace(raw, []byte(`"wasm":"`), []byte(`"wasm":"AAAA`), 1)} {
		upload(t, a, token, tenantUpload, bad, 422)
	}
	if items := a.want("GET", "/api/v1/plugins", nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatal(items)
	}
}

func TestPluginCLIArtifact(t *testing.T) {
	path := os.Getenv("VMCP_TEST_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_PLUGIN to a CLI package")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a := setup(t)
	v := upload(t, a, token, tenantUpload, raw, 201)
	stored, err := a.control.Store.Reader().Plugin(t.Context(), v.ID)
	if err != nil || !stored.BindingEligible || len(stored.Tools) != 2 || stored.Tools[0].Name != "overview" || stored.Tools[1].Name != "account" || len(stored.Tools[1].Dependencies) != 1 {
		t.Fatalf("CLI tool roundtrip failed %v", err)
	}
}

func TestPluginScopeChangesAndAudit(t *testing.T) {
	a := setup(t)
	settings := settingsFor(t, a)
	settings.Mode = "strict"
	settings.Scopes["control"] = audit.Capture{Request: true, Response: true}
	settings.Scopes["reads"] = audit.Capture{Response: true}
	a.expect(200, "PUT", "/api/v1/audit-settings", settings)
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://idp.example", "group": "owners"}, 200)
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "owned", "name": "owned", "url": a.fixture.URL, "ownerTeam": "crm"}, 201)
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	path := "/api/v1/plugins/" + v.ID
	cfg := v.Configuration
	cfg.Scope = "team"
	cfg.Team = "crm"
	code, _, saved := a.do("PUT", path, cfg, map[string]string{"If-Match": "\"1\""})
	if code != 200 || saved["settingsRevision"] != float64(1) {
		t.Fatal(code, saved)
	}
	a.want("GET", path, nil, 200)
	var id string
	if err := a.pool.QueryRow(t.Context(), "SELECT id::text FROM upstreams WHERE slug='owned'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.control.Store.Reader().ResolvePlugin(t.Context(), v.ID, id); err != nil {
		t.Fatal(err)
	}
	a.want("PATCH", "/api/v1/upstreams/owned", map[string]any{"ownerTeam": ""}, 200)
	if _, err := a.control.Store.Reader().ResolvePlugin(t.Context(), v.ID, id); err == nil {
		t.Fatal("ownership transfer retained team access")
	}
	assignmentCall(t, a, 409, "DELETE", "/api/v1/teams/crm", nil, `"`+ownershipRow(t, a, "teams", "crm")["etag"].(string)+`"`)
	if _, err := a.pool.Exec(t.Context(), "DELETE FROM teams WHERE slug='crm'"); err == nil {
		t.Fatal("team removal widened plugin scope")
	}
	var events, payloads int
	err := a.pool.QueryRow(t.Context(), `SELECT count(*),count(*) FILTER(WHERE payload_state<>'disabled') FROM audit_events WHERE action LIKE '% /api/v1/plugins%'`).Scan(&events, &payloads)
	if err != nil || events < 6 || payloads != 0 {
		t.Fatalf("metadata %d payloads %d err %v", events, payloads, err)
	}
}

func TestPluginLegacyRequiresRebuild(t *testing.T) {
	a := setup(t)
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "owned", "name": "Owner", "url": a.fixture.URL}, 201)
	raw, err := json.Marshal(map[string]any{"manifest": map[string]any{"abi": "c0", "name": "legacy", "version": "1", "dependencies": []string{"lookup"}}, "wasm": reactor(0, "run")})
	if err != nil {
		t.Fatal(err)
	}
	uploadExpect(t, a, token, tenantUpload, raw, 422, "vmcp-tools build")
	if items := a.want("GET", "/api/v1/upstreams/owned/plugin-options", nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatal(items)
	}
}
