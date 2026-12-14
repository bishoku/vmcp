package callercontext

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func testConfig() *Config {
	return &Config{Enabled: true, Namespaces: []Namespace{{MetaKey: "bank/context", Fields: []Field{{Name: "token", Header: "Authorization", Bearer: true, Required: true}, {Name: "session", Header: "X-Chat-Session"}}}}}
}
func TestValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Config)
		static  []map[string]string
		managed bool
		kind    string
	}{
		{name: "reserved", change: func(c *Config) { c.Namespaces[0].Fields[0].Header = "X-VMCP-Agent-Id" }},
		{name: "transport", change: func(c *Config) { c.Namespaces[0].Fields[0].Header = "Host" }},
		{name: "duplicate", change: func(c *Config) { c.Namespaces[0].Fields[1].Header = "authorization" }},
		{name: "static", static: []map[string]string{{"authorization": "secret"}}},
		{name: "managed", managed: true},
		{name: "namespace", change: func(c *Config) { c.Namespaces[0].MetaKey = "progressToken" }},
		{name: "mcp headers", kind: "mcp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig()
			if tc.change != nil {
				tc.change(c)
			}
			kind := tc.kind
			if kind == "" {
				kind = "rest"
			}
			if c.Validate(kind, tc.static, tc.managed) == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
	if err := testConfig().Validate("rest", nil, false); err != nil {
		t.Fatal(err)
	}
}
func TestPrepare(t *testing.T) {
	c := testConfig()
	for _, raw := range []string{`{}`, `{"bank/context":null}`, `{"bank/context":{"token":42}}`, `{"bank/context":{"token":null}}`, `{"bank/context":{"token":""}}`, `{"bank/context":{"token":"secret\r\nInjected: value"}}`, strings.Repeat(" ", MaxBytes+1)} {
		_, _, err := c.Prepare(json.RawMessage(raw), "rest")
		if err == nil {
			t.Fatalf("accepted %q", raw)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatal("value in error")
		}
	}
	meta, h, err := c.Prepare(json.RawMessage(`{"progressToken":"p","other":"no","bank/context":{"token":"t","session":"s","ignored":"no"}}`), "rest")
	if err != nil || h.Get("Authorization") != "Bearer t" || h.Get("X-Chat-Session") != "s" || strings.Contains(string(meta), "ignored") || strings.Contains(string(meta), "progressToken") {
		t.Fatalf("%s %v %v", meta, h, err)
	}
	c.Enabled = false
	if m, h, err := c.Prepare(json.RawMessage(`{"bank/context":{"token":false}}`), "rest"); err != nil || m != nil || h != nil {
		t.Fatal("disabled config processed metadata")
	}
	c.Enabled = true
	c.Namespaces[0].Fields[0].Required = false
	if _, h, err := c.Prepare(nil, "rest"); err != nil || len(h) != 0 {
		t.Fatal("optional context required")
	}
}
func TestConcurrentHeadersAreRequestScoped(t *testing.T) {
	c := testConfig()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			token := fmt.Sprintf("token-%d", i)
			raw, _ := json.Marshal(map[string]any{"bank/context": map[string]string{"token": token}})
			_, h, err := c.Prepare(raw, "rest")
			if err != nil {
				t.Error(err)
				return
			}
			ctx := WithHeaders(context.Background(), h)
			h.Set("Authorization", "mutated")
			req := httptest.NewRequest("GET", "https://example.com", nil)
			ApplyHeaders(ctx, req)
			if req.Header.Get("Authorization") != "Bearer "+token {
				t.Error("context mixed")
			}
		}(i)
	}
	wg.Wait()
}

func TestNamespaceIsolation(t *testing.T) {
	c := Config{Enabled: true, Namespaces: []Namespace{
		{MetaKey: "com.acme/user", Fields: []Field{{Name: "id", Required: true}}},
		{MetaKey: "acme/org", Fields: []Field{{Name: "id"}}},
	}}
	if err := c.Validate("mcp", nil, false); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"com.acme/user":{"id":"u","other":"ignored"},"acme/org":{"id":"o"},"vmcp/internal":{"id":"spoof"}}`)
	m, _, err := c.Prepare(raw, "mcp")
	if err != nil || string(m) != `{"acme/org":{"id":"o"},"com.acme/user":{"id":"u"}}` {
		t.Fatalf("%s %v", m, err)
	}
	if _, _, err = c.Prepare(json.RawMessage(`{"acme/org":{"id":"o"}}`), "mcp"); err == nil {
		t.Fatal("sibling satisfied required field")
	}
	if ns, name, ok := SplitIdentityField("com.acme/user.id"); !ok || ns != "com.acme/user" || name != "id" {
		t.Fatal("invalid qualified selection")
	}
	if _, _, ok := SplitIdentityField("vmcp/internal.id"); ok {
		t.Fatal("internal identity")
	}
	c.Namespaces[0].Fields[0].Header = "X-User"
	c.Namespaces[1].Fields[0].Header = "X-Org"
	if err = c.Validate("rest", nil, false); err != nil {
		t.Fatal(err)
	}
	_, h, err := c.Prepare(raw, "rest")
	if err != nil || h.Get("X-User") != "u" || h.Get("X-Org") != "o" {
		t.Fatalf("%v %v", h, err)
	}
	if ValidateHeaderMappings([]HeaderMapping{{Source: "X-Ref", Target: "x-org"}}, nil, &c, "rest") == nil {
		t.Fatal("request header collision")
	}
	c.Namespaces[1].Fields[0].Header = "x-user"
	if c.Validate("rest", nil, false) == nil {
		t.Fatal("duplicate target")
	}
	c.Namespaces[1].Fields[0].Header = "X-Org"
	c.Namespaces[1].MetaKey = "com.acme/user"
	if c.Validate("rest", nil, false) == nil {
		t.Fatal("accepted duplicate namespace")
	}
	c.Namespaces[1].MetaKey = "acme/org"
	for i := 0; i < 15; i++ {
		c.Namespaces[1].Fields = append(c.Namespaces[1].Fields, Field{Name: fmt.Sprint(i), Header: fmt.Sprintf("X-%d", i)})
	}
	if c.Validate("rest", nil, false) == nil {
		t.Fatal("aggregate limit ignored")
	}
}

func TestLegacyNamespaceInput(t *testing.T) {
	var c Config
	if err := json.Unmarshal([]byte(`{"enabled":true,"metaKey":"a/b","fields":[{"name":"token","header":"Authorization","bearer":true}]}`), &c); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(c)
	if string(data) != `{"enabled":true,"namespaces":[{"metaKey":"a/b","fields":[{"name":"token","header":"Authorization","bearer":true}]}]}` {
		t.Fatal(string(data))
	}
	for _, bad := range []string{`{"metaKey":"a/b","namespaces":[]}`, `{"namespaces":[{"other":true}]}`} {
		if json.Unmarshal([]byte(bad), &c) == nil {
			t.Fatal(bad)
		}
	}
}

func TestVirtualServerNamespace(t *testing.T) {
	c := Config{Enabled: true, Namespaces: []Namespace{
		{MetaKey: Internal, Fields: []Field{{Name: "token", Header: "Authorization", Bearer: true, Required: true}, {Name: "channel", Header: "X-Channel"}}},
		{MetaKey: "bank/user", Fields: []Field{{Name: "token", Header: "X-User", Required: true}}},
	}}
	if c.Validate("rest", nil, false) != nil || c.Validate("rest", nil, true) == nil {
		t.Fatal("invalid auth handling")
	}
	if err := (&Config{Enabled: true, Namespaces: []Namespace{{MetaKey: Internal, Fields: []Field{{Name: "token"}}}}}).Validate("mcp", nil, false); err == nil {
		t.Fatal("internal accepted for MCP")
	}
	if got := c.IdentityFields(); len(got) != 1 || got[0] != "bank/user.token" {
		t.Fatal(got)
	}
	raw := json.RawMessage(`{"vmcp/internal":{"token":"override","channel":"fake"},"bank/user":{"token":"user"}}`)
	if _, _, err := c.Prepare(raw, "rest"); err == nil {
		t.Fatal("caller filled required internal field")
	}
	meta, h, err := c.PrepareTarget(raw, "rest", map[string]string{"token": "private", "unused": "hidden"})
	if err != nil || string(meta) != `{"bank/user":{"token":"user"}}` || h.Get("X-User") != "user" || h.Get("Authorization") != "Bearer private" || len(h) != 2 {
		t.Fatal("internal value escaped its mapping")
	}
	if _, _, err := c.PrepareTarget(nil, "rest", map[string]string{"token": "private"}); err == nil {
		t.Fatal("internal value satisfied caller identity")
	}
	if err := ApplyInternal(c.InternalFields(), map[string]string{"token": strings.Repeat("a", 8192)}, nil); err == nil {
		t.Fatal("header overflow")
	}
}
