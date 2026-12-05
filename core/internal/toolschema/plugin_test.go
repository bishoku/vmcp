package toolschema

import (
	"encoding/json"
	"testing"
)

func TestPluginEnvelope(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"tools":[{"inputSchema":{"properties":{"İ":{},"A":{},"a":{"const":null}}}}]}`: true,
		`{"name":"a","Name":"b"}`:            false,
		`{"inputSchema":{"a":1,"\u0061":2}}`: false,
		`{"tools":[null]}`:                   false,
	} {
		if UnambiguousJSON([]byte(raw)) != want {
			t.Error(raw)
		}
	}
}

func TestPluginSchemas(t *testing.T) {
	tool := PluginTool{Name: "account", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object","properties":{"result":{"type":"integer"}},"required":["result"]}`)}
	if err := tool.Validate(); err != nil {
		t.Fatal(err)
	}
	if tool.ValidateOutput([]byte("42")) != nil || tool.ValidateOutput([]byte(`{"result":42}`)) == nil {
		t.Fatal("host must wrap the raw result exactly once")
	}
	tool.InputSchema = json.RawMessage(`{"type":"object","$ref":"https://example.org/schema"}`)
	if tool.Validate() == nil {
		t.Fatal("accepted external schema")
	}
}
