package restapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const importFixture = `openapi: 3.0.3
info: {title: Orders}
servers: [{url: 'https://orders.example/api'}]
security: [{service: []}]
paths:
  /orders/{id}:
    parameters:
      - {$ref: '#/components/parameters/id'}
    get:
      operationId: getOrder
      summary: Retrieve order
      responses:
        '200':
          description: OK
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Order'}
    post:
      operationId: updateOrder
      requestBody:
        required: true
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Order'}
      responses:
        '204': {description: Updated}
  /upload:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object}
      responses: {'204': {description: OK}}
components:
  parameters:
    id:
      name: id
      in: path
      required: true
      schema: {type: integer, minimum: 1}
  schemas:
    Order:
      type: object
      required: [id, name]
      properties:
        id: {type: integer, readOnly: true}
        name: {type: string, nullable: true}
        total: {type: number, minimum: 0, exclusiveMinimum: true}
        token: {type: string, default: DO_NOT_COPY, example: DO_NOT_COPY}
`

func TestImportOpenAPILocalReferencesAndSchemaConversion(t *testing.T) {
	result, err := Import(importFixture)
	if err != nil {
		t.Fatal(err)
	}
	if result.Title != "Orders" || len(result.Operations) != 3 || result.Servers[0] != "https://orders.example/api" {
		t.Fatalf("%+v", result)
	}
	get, post, upload := result.Operations[0], result.Operations[1], result.Operations[2]
	if len(get.Errors) > 0 || get.Operation == nil || get.Operation.ReadOnly || len(get.Warnings) == 0 || len(post.Errors) > 0 || upload.Operation != nil || len(upload.Errors) == 0 {
		t.Fatalf("%+v", result.Operations)
	}
	if get.Operation.Parameters[0].Name != "id" || !get.Operation.Parameters[0].Required {
		t.Fatal("path parameter missing")
	}
	compiled, err := Compile("https://example.com", Config{Auth: Auth{Type: "none"}, TimeoutSeconds: 30, Operations: []Operation{*post.Operation}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compiled.Build("https://example.com", "updateOrder", json.RawMessage(`{"id":1,"name":null,"total":2}`), nil, Identity{}); err != nil {
		t.Fatal("read-only request property was required", err)
	}
	if _, err := compiled.Build("https://example.com", "updateOrder", json.RawMessage(`{"id":1,"name":"a","total":0}`), nil, Identity{}); err == nil {
		t.Fatal("exclusiveMinimum lost")
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "DO_NOT_COPY") || strings.Contains(string(encoded), `"$ref"`) {
		t.Fatal("examples or references leaked into imported operations")
	}
}
func TestImportSwaggerAndInheritedOverrides(t *testing.T) {
	document := `{"swagger":"2.0","info":{"title":"Legacy"},"host":"legacy.example","basePath":"/v2","schemes":["https"],"consumes":["application/json"],"produces":["application/json"],"paths":{"/items":{"parameters":[{"name":"q","in":"query","type":"integer"}],"post":{"operationId":"create item","parameters":[{"name":"q","in":"query","type":"string"},{"name":"payload","in":"body","required":false,"schema":{"$ref":"#/definitions/Input"}}],"responses":{"201":{"description":"created","schema":{"type":"object"}},"204":{"description":"empty"}}}}},"definitions":{"Input":{"type":"object","properties":{"name":{"type":"string"}}}}}`
	result, err := Import(document)
	if err != nil {
		t.Fatal(err)
	}
	candidate := result.Operations[0]
	if candidate.Operation == nil {
		t.Fatal(candidate.Errors)
	}
	op := candidate.Operation
	if op.Name != "create_item" || len(op.Parameters) != 1 || !strings.Contains(string(op.Parameters[0].Schema), "string") || op.BodySchema == nil || len(op.SuccessStatuses) != 2 || len(candidate.Warnings) == 0 {
		t.Fatalf("%+v", candidate)
	}
	if result.Servers[0] != "https://legacy.example/v2" {
		t.Fatal(result.Servers)
	}
}
func TestImportUntrustedDocumentsAndUnsupportedOperations(t *testing.T) {
	for _, document := range []string{
		`openapi: 9.0.0`,
		`{"openapi":"3.1.0","jsonSchemaDialect":"https://example.com/custom","paths":{}}`,
		`{"openapi":"3.1.0","paths": !custom {"/x":{"get":{"responses":{"204":{}}}}}}`,
		"openapi: 3.1.0\npaths: {}\npaths: {}",
		"openapi: 3.1.0\npaths: &p {}\ncopy: *p",
		"openapi: 3.1.0\npaths: {}\n---\npaths: {}",
		strings.Repeat("x", MaxImportBytes+1),
	} {
		if _, err := Import(document); err == nil {
			t.Fatal("unsafe or invalid document accepted")
		}
	}
	for _, schema := range []string{`{"$ref":"http://127.0.0.1/secret"}`, `{"$ref":"file:///etc/passwd"}`, `{"$ref":"#/components/schemas/Loop"}`, `{"type":"string","writeOnly":true}`, `{"$dynamicRef":"#anchor"}`} {
		document := `{"openapi":"3.1.0","paths":{"/x":{"get":{"responses":{"200":{"content":{"application/json":{"schema":` + schema + `}}}}}}},"components":{"schemas":{"Loop":{"type":"object","properties":{"next":{"$ref":"#/components/schemas/Loop"}}}}}}`
		result, err := Import(document)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Operations) != 1 || result.Operations[0].Operation != nil || len(result.Operations[0].Errors) == 0 {
			t.Fatal("unsupported schema published", schema)
		}
	}
}
func TestImportNameCollisionsAreStableAndUnique(t *testing.T) {
	result, err := Import(`{"openapi":"3.1.0","paths":{"/a":{"get":{"operationId":"lookup_2","responses":{"204":{}}}},"/b":{"get":{"operationId":"lookup","responses":{"204":{}}}},"/c":{"get":{"operationId":"lookup","responses":{"204":{}}}},"/d":{"get":{"operationId":"lookup","responses":{"204":{}}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, candidate := range result.Operations {
		if candidate.Operation == nil || seen[candidate.Operation.Name] {
			t.Fatalf("name collision: %+v", result)
		}
		seen[candidate.Operation.Name] = true
	}
	if !seen["lookup_3"] || !seen["lookup_4"] {
		t.Fatal(seen)
	}
}
func TestImportComplexityAndExternalPathReferences(t *testing.T) {
	result, err := Import(`{"openapi":"3.1.0","paths":{"/remote":{"$ref":"https://example.com/paths","get":{"responses":{"204":{}}}},"/ok":{"get":{"responses":{"204":{}}}}}}`)
	if err != nil || len(result.Operations) != 2 || result.Operations[0].Operation == nil || len(result.Operations[1].Errors) == 0 {
		t.Fatalf("%+v %v", result, err)
	}
	paths := map[string]any{}
	for n := 0; n < 1001; n++ {
		paths[fmt.Sprintf("/p%d", n)] = map[string]any{"get": map[string]any{"responses": map[string]any{"204": map[string]any{}}}}
	}
	document := raw(map[string]any{"openapi": "3.1.0", "paths": paths})
	if _, err := Import(string(document)); err == nil {
		t.Fatal("operation limit not enforced")
	}
}
func TestImportNullableRetainsEnumAndLargeNumbers(t *testing.T) {
	document := `{"openapi":"3.0.3","paths":{"/x":{"post":{"requestBody":{"required":true,"content":{"application/json":{"schema":{"type":"string","nullable":true,"enum":["allowed"]}}}},"responses":{"200":{"content":{"application/json":{"schema":{"type":"integer","minimum":9007199254740993}}}}}}}}}`
	result, err := Import(document)
	if err != nil {
		t.Fatal(err)
	}
	op := result.Operations[0].Operation
	if op == nil {
		t.Fatal(result.Operations[0].Errors)
	}
	compiled := compile(t, "https://example.com", Config{Auth: Auth{Type: "none"}, TimeoutSeconds: 30, Operations: []Operation{*op}})
	if _, err := compiled.Build("https://example.com", op.Name, json.RawMessage(`{"body":null}`), nil, Identity{}); err == nil {
		t.Fatal("nullable bypassed enum restriction")
	}
	if !strings.Contains(string(op.ResponseSchema), "9007199254740993") {
		t.Fatal("integer rounded")
	}
}

func TestImportNeverFetchesServersOrExternalReferences(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); _, _ = w.Write([]byte(`{"type":"object"}`)) }))
	defer server.Close()
	doc := fmt.Sprintf(`{"openapi":"3.1.0","servers":[{"url":%q}],"paths":{"/x":{"get":{"responses":{"200":{"content":{"application/json":{"schema":{"$ref":%q}}}}}}}}}`, server.URL, server.URL+"/schema")
	result, err := Import(doc)
	if err != nil {
		t.Fatal(err)
	}
	if result.Operations[0].Operation != nil || len(result.Operations[0].Errors) == 0 || hits.Load() != 0 {
		t.Fatal("external reference fetched or accepted")
	}
}

func TestImportBlockedResponseShowsPropertyLocation(t *testing.T) {
	result, err := Import(`{"openapi":"3.1.0","paths":{"/orders":{"get":{"operationId":"orders","responses":{"200":{"content":{"application/json":{"schema":{"type":"object","properties":{"customer":{"type":"object","properties":{"secret":{"type":"string","writeOnly":true}}}}}}}}}}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Operations) != 1 || len(result.Operations[0].Errors) != 1 || result.Operations[0].Operation != nil {
		t.Fatal("unsupported operation imported")
	}
	detail := result.Operations[0].Errors[0]
	if !strings.Contains(detail, "response HTTP 200") || !strings.Contains(detail, "properties.customer") || !strings.Contains(detail, "properties.secret") {
		t.Fatal(detail)
	}
}

func TestImportedCompositionFiltersAfterValidation(t *testing.T) {
	result, err := Import(`openapi: 3.0.3
paths:
  /customers:
    get:
      operationId: customers
      responses:
        '200':
          content:
            application/json:
              schema:
                allOf:
                  - {$ref: '#/components/schemas/Base'}
                  - {properties: {private: {type: string}}, required: [private]}
        '204': {description: Empty}
components:
  schemas:
    Base: {type: object, properties: {id: {type: integer}}, required: [id]}
`)
	if err != nil {
		t.Fatal(err)
	}
	candidate := result.Operations[0]
	if candidate.Operation == nil {
		t.Fatal(candidate.Errors)
	}
	op := *candidate.Operation
	op.Enabled = true
	op.ResponseFieldPaths = [][]string{{"id"}}
	cfg := baseConfig()
	cfg.Operations = []Operation{op}
	prepared, err := Compile("https://example.com", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := prepared.Operations[op.Name]
	got := handler.decodeResponse(200, []byte(`{"id":1,"private":"hidden","future":true}`))
	data, _ := json.Marshal(got.Value)
	if got.IsError() || string(data) != `{"id":1}` {
		t.Fatal(got)
	}
	if !handler.decodeResponse(200, []byte(`{"id":1}`)).IsError() {
		t.Fatal("lost original required constraint")
	}
	if empty := handler.decodeResponse(204, nil); empty.IsError() || empty.Value != nil {
		t.Fatal(empty)
	}
}

func TestDiscriminatedResponseImport(t *testing.T) {
	const document = `openapi: 3.0.3
paths:
  /records:
    get:
      operationId: records
      responses:
        '200':
          content:
            application/json:
              schema:
                discriminator:
                  propertyName: kind
                  mapping: {a: Alpha, b: '#/components/schemas/Beta'}
                oneOf:
                  - {$ref: '#/components/schemas/Alpha'}
                  - {$ref: '#/components/schemas/Beta'}
components:
  schemas:
    Alpha: {type: object, required: [kind], properties: {kind: {type: string, enum: [a]}, left: {type: string}}}
    Beta: {type: object, required: [kind], properties: {kind: {type: string, enum: [b]}, right: {type: string}}}
`
	result, err := Import(document)
	if err != nil {
		t.Fatal(err)
	}
	candidate := result.Operations[0]
	if candidate.Operation == nil {
		t.Fatal(candidate.Errors)
	}
	op := *candidate.Operation
	if !strings.Contains(string(op.ResponseSchema), "Alpha") || !strings.Contains(string(op.ResponseSchema), "propertyName") {
		t.Fatal(string(op.ResponseSchema))
	}
	op.Enabled = true
	op.ResponseFieldPaths = [][]string{{"left"}, {"right"}}
	cfg := baseConfig()
	cfg.Operations = []Operation{op}
	compiled, err := Compile("https://example.com", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := compiled.Operations[op.Name]
	got := handler.decodeResponse(200, []byte(`{"kind":"a","left":"ok","right":"private"}`))
	if string(raw(got.Value)) != `{"left":"ok"}` {
		t.Fatal(got)
	}
	if !handler.decodeResponse(200, []byte(`{"kind":"unknown"}`)).IsError() {
		t.Fatal("invalid variant accepted")
	}
	rejected, err := Import(strings.Replace(document, "a: Alpha", "a: 'https://example.org/external'", 1))
	if err != nil || rejected.Operations[0].Operation != nil {
		t.Fatal("external discriminator mapping accepted", err)
	}
}

const annotationFixture = `openapi: 3.1.0
components:
  schemas:
    State: {type: string, enum: [OPEN, CLOSED], description: Base, title: Base, example: SECRET}
    Alias: {$ref: '#/components/schemas/State', default: SECRET, title: Alias}
    ID: {type: integer, readOnly: true}
    Request:
      type: object
      required: [id, count]
      properties:
        id: {$ref: '#/components/schemas/ID', example: SECRET}
        count: {type: integer, minimum: 1}
        state: {$ref: '#/components/schemas/Alias', description: Filter, summary: State, deprecated: true, default: OPEN}
paths:
  /a:
    post:
      parameters:
        - {in: query, name: q, schema: {$ref: '#/components/schemas/State', examples: [SECRET]}}
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Request', xml: {name: SECRET}}
      responses:
        '200':
          content:
            application/json:
              schema: {type: array, items: {$ref: '#/components/schemas/State', description: Result, externalDocs: {url: SECRET}}}
  /b:
    get:
      responses:
        '200':
          content:
            application/json:
              schema: {$ref: '#/components/schemas/State', title: Other, description: Payment}
`

func TestImportSchemaAnnotations(t *testing.T) {
	r, err := Import(annotationFixture)
	if err != nil {
		t.Fatal(err)
	}
	var ops []Operation
	for _, o := range r.Operations {
		if o.Operation == nil {
			t.Fatal(o.Errors)
		}
		ops = append(ops, *o.Operation)
	}
	c, err := Compile("https://example.com", Config{Auth: Auth{Type: "none"}, TimeoutSeconds: 30, Operations: ops}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, encoded := range []string{string(raw(r)), string(raw(c.Tools))} {
		if strings.Contains(encoded, "SECRET") || strings.Contains(encoded, `"default":`) {
			t.Fatal(encoded)
		}
	}
	var body map[string]any
	if err := json.Unmarshal(ops[0].BodySchema, &body); err != nil {
		t.Fatal(err)
	}
	p := obj(body["properties"])
	if p["id"] != nil || string(raw(body["required"])) != `["count"]` {
		t.Fatal(body)
	}
	if string(raw(p["state"])) != `{"deprecated":true,"description":"Filter","enum":["OPEN","CLOSED"],"summary":"State","title":"Alias","type":"string"}` {
		t.Fatal(body)
	}
	if !strings.Contains(string(ops[0].Parameters[0].Schema), `"description":"Base"`) ||
		!strings.Contains(string(ops[0].ResponseSchema), `"description":"Result"`) ||
		!strings.Contains(string(ops[1].ResponseSchema), `"description":"Payment"`) {
		t.Fatal(string(raw(ops)))
	}
	for _, tc := range []struct {
		input string
		valid bool
	}{{`{"count":1}`, true}, {`{"count":0}`, false}, {`{"count":1,"state":"unknown"}`, false}} {
		req, err := c.Build("https://example.com", ops[0].Name, json.RawMessage(tc.input), nil, Identity{})
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.input, err)
		}
		if tc.valid {
			data, err := io.ReadAll(req.Body)
			req.Body.Close()
			if err != nil || strings.Contains(string(data), `"state"`) {
				t.Fatalf("unexpected request body %s: %v", data, err)
			}
		}
	}
}

func TestImportSchemaSiblingDiagnostic(t *testing.T) {
	doc := strings.Replace(annotationFixture, "default: OPEN", "default: SECRET, pattern: SECRET, minLength: 2", 1)
	for range 10 {
		r, err := Import(doc)
		if err != nil {
			t.Fatal(err)
		}
		first := r.Operations[0]
		if first.Operation != nil || first.RepairDraft == nil || r.Operations[1].Operation == nil {
			t.Fatal("expected one disabled repair draft and one selectable operation")
		}
		const want = `request body: properties.state: unsupported reference sibling "minLength" for #/components/schemas/Alias`
		if strings.Contains(string(raw(r)), "SECRET") || !strings.Contains(strings.Join(first.Errors, " "), want) {
			t.Fatal(first.Errors)
		}
	}
}

func TestReferenceAnnotationIsolationAndComposition(t *testing.T) {
	var target map[string]any
	if err := json.Unmarshal([]byte(`{
  "type":"object","properties":{
    "name":{"type":"string","minLength":2,"maxLength":10,"pattern":"a","format":"email"},
    "scores":{"type":"array","minItems":1,"maxItems":3,"uniqueItems":true,
      "items":{"type":"number","minimum":1,"exclusiveMinimum":2,"maximum":9,"exclusiveMaximum":8}}},
  "required":["name"],"additionalProperties":false,
  "allOf":[{"not":{"const":null}}],"if":{"required":["scores"]},"then":{"required":["name"]},"else":true}`), &target); err != nil {
		t.Fatal(err)
	}
	original := string(raw(target))
	imp := importer{root: map[string]any{"Target": target}}
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		for _, desc := range []string{"A", "B", "A"} {
			ref := map[string]any{"$ref": "#/Target", "description": desc, "examples": []any{"SECRET"}}
			v, err := imp.schema(map[string]any{key: []any{ref}}, "input", map[string]bool{}, 0)
			if err != nil {
				t.Fatal(err)
			}
			got := obj(array(obj(v)[key])[0])
			if got["description"] != desc || string(raw(target)) != original {
				t.Fatal(got, target)
			}
			delete(got, "description")
			if string(raw(got)) != original {
				t.Fatal(got)
			}
		}
	}
}

func TestReferenceBoundaries(t *testing.T) {
	root := map[string]any{
		"State":   map[string]any{"type": "string"},
		"Loop":    map[string]any{"$ref": "#/Loop", "default": "SECRET"},
		"Private": map[string]any{"writeOnly": true},
		"Bad":     map[string]any{"$schema": "unknown"},
		"Dynamic": map[string]any{"$dynamicRef": "#x"},
		"~2":      map[string]any{},
		"array":   []any{map[string]any{}},
	}
	for n := range 34 {
		root[fmt.Sprint(n)] = map[string]any{"$ref": fmt.Sprintf("#/%d", n+1), "default": "SECRET"}
	}
	imp := importer{root: root}
	for _, ref := range []string{"http://user:SECRET@example.com", "https://example.com?key=SECRET", "file:///SECRET", "#/Loop", "#/missing", "#/Bad", "#/Dynamic", "#/Private", "#/~2", "#/array/00", "#/0"} {
		_, err := imp.schema(map[string]any{"$ref": ref, "default": "SECRET"}, "output", map[string]bool{}, 0)
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", ref, err)
		}
	}
	for _, key := range []string{"readOnly", "writeOnly", "pattern", "title", "deprecated", "description", "summary"} {
		_, err := imp.schema(map[string]any{"$ref": "#/State", key: 42}, "input", map[string]bool{}, 0)
		if err == nil {
			t.Error(key)
		}
	}
	ref := map[string]any{"$ref": "#/State", "default": "SECRET"}
	for _, kind := range []referenceKind{objectReference, pathReference} {
		if _, err := imp.reference(kind, ref, map[string]bool{}, 0); err == nil {
			t.Error(kind)
		}
	}
	for _, imp := range []importer{{root: root, nodes: 99999}, {root: root, bytes: 16 << 20}} {
		if _, err := imp.schema(ref, "input", map[string]bool{}, 0); err == nil || !strings.Contains(err.Error(), "limit exceeded") {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"swagger: '2.0'", "openapi: 3.0.3"} {
		doc := version + `
produces: [application/json]
paths:
  /state:
    get:
      responses:
        '200':
          schema: {$ref: '#/State', default: SECRET}
          content:
            application/json:
              schema: {$ref: '#/State', default: SECRET}
State: {type: string}`
		r, err := Import(doc)
		if err != nil || !strings.Contains(strings.Join(r.Operations[0].Errors, " "), "reference siblings") {
			t.Fatal(version, err, r)
		}
	}
}
