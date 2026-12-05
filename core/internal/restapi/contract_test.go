package restapi

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestDependencyContract(t *testing.T) {
	hidden := false
	base := func() Operation {
		return Operation{Name: "lookup", Method: "GET", Path: "/lookup", Enabled: true, ReadOnly: true,
			Parameters: []Parameter{
				{Name: "a", In: "query", Required: true, Schema: json.RawMessage(`{"type":"string"}`)},
				{Name: "b", In: "query", Required: true, Schema: json.RawMessage(`{"type":"integer"}`)},
				{Name: "n", In: "query", Schema: json.RawMessage(`{"type":"integer"}`), DefaultValue: json.RawMessage("9007199254740992")},
				{Name: "fixed", In: "query", ExposeToMCP: &hidden, Schema: json.RawMessage(`{"type":"string"}`), DefaultValue: json.RawMessage(`"private"`)},
			}, ResponseSchema: json.RawMessage(`{"type":"object","required":["id","internal"],"properties":{"id":{"type":"string","pattern":"^A$"},"internal":{"type":"integer"}}}`), ResponseFields: []string{"id"}, SuccessStatuses: []int{200, 201}}
	}
	prepare := func(op Operation) *PreparedDependency {
		t.Helper()
		c, err := Compile("https://example.org", Config{Auth: Auth{Type: "none"}, TimeoutSeconds: 3, Operations: []Operation{op}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d, err := c.PrepareDependency(op.Name)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := prepare(base())
	equivalent := base()
	slices.Reverse(equivalent.Parameters)
	equivalent.SuccessStatuses = []int{201, 200, 200}
	equivalent.Headers = map[string]string{"X-Secret": "rotated"}
	equivalent.ResponseFormat = "json"
	equivalent.ResponseSchema = json.RawMessage(`{"properties":{"internal":{"type":"boolean"},"id":{"pattern":"^A$", "type":"string"}},"required":["internal","id"],"type":"object"}`)
	if prepare(equivalent).Contract != d.Contract {
		t.Fatal("order, credentials or unprojected fields changed contract")
	}
	private := base()
	private.Parameters[3].DefaultValue = json.RawMessage(`"other"`)
	changed := prepare(private).Contract
	if changed.Public != d.Contract.Public || changed == d.Contract {
		t.Fatal("hidden defaults must only affect the private grant")
	}
	for name, change := range map[string]func(*Operation){
		"path":       func(o *Operation) { o.Path = "/other" },
		"default":    func(o *Operation) { o.Parameters[2].DefaultValue = json.RawMessage("9007199254740993") },
		"projection": func(o *Operation) { o.ResponseFields = []string{"internal"} },
		"type":       func(o *Operation) { o.Parameters[1].Schema = json.RawMessage(`{"type":"string"}`) },
		"statuses":   func(o *Operation) { o.SuccessStatuses = nil },
	} {
		op := base()
		change(&op)
		if prepare(op).Contract.Public == d.Contract.Public {
			t.Errorf("missed %s change", name)
		}
	}
	if d.ValidateProjected([]byte(`{"id":"A"}`)) != nil {
		t.Fatal("projected validation required removed field")
	}
	for _, bad := range []string{`{}`, `{"id":"masked"}`, `{"id":"A","internal":1}`, `null`} {
		if d.ValidateProjected([]byte(bad)) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
