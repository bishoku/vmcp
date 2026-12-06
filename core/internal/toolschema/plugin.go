package toolschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// PluginTool describes one exported handler in a reactor. OutputSchema
// describes MCP structuredContent, including the host-owned result wrapper.
type PluginTool struct {
	Dependencies []string        `json:"dependencies"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
}

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

// UnambiguousJSON rejects duplicate envelope fields (including case aliases).
// JSON Schema property names are case sensitive and schema literals may be null.
func UnambiguousJSON(raw []byte) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int, bool) bool
	walk = func(depth int, schema bool) bool {
		if depth > 64 {
			return false
		}
		tok, err := d.Token()
		if err != nil || tok == nil && !schema {
			return false
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			child := schema
			if delim == '{' {
				k, err := d.Token()
				name, ok := k.(string)
				if err != nil || !ok {
					return false
				}
				if !schema {
					for _, ch := range name {
						if ch > 127 {
							return false
						}
					}
					name = strings.ToLower(name)
					child = name == "inputschema" || name == "outputschema"
				}
				if seen[name] {
					return false
				}
				seen[name] = true
			}
			if !walk(depth+1, child) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	return walk(0, false)
}

func (t PluginTool) Validate() error {
	if !toolName.MatchString(t.Name) || len(t.Description) > 4096 || strings.ContainsRune(t.Description, 0) {
		return errors.New("invalid tool name, description or fields")
	}
	if Compile(t.InputSchema).Err() != nil {
		return errors.New("invalid tool.inputSchema")
	}
	var shape struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if Compile(t.OutputSchema).Err() != nil || json.Unmarshal(t.OutputSchema, &shape) != nil || len(shape.Properties["result"]) == 0 || len(shape.Required) != 1 || !slices.Contains(shape.Required, "result") {
		return errors.New("tool.outputSchema must describe an MCP object requiring result")
	}
	return nil
}

func (t *PluginTool) ValidateOutput(raw json.RawMessage) error {
	if !json.Valid(raw) {
		return errors.New("invalid guest output")
	}
	wrapped, err := json.Marshal(map[string]json.RawMessage{"result": raw})
	if err != nil || Compile(t.OutputSchema).Validate(wrapped) != nil {
		return errors.New("guest output violates tool.outputSchema")
	}
	return nil
}
