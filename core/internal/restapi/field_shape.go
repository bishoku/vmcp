package restapi

import (
	"errors"
	"maps"
	"reflect"
)

// Resolve only the container being traversed. Whole children and the upstream
// validator retain their original constraints, including intersecting rules.
func fieldShape(s map[string]any, depth int) (map[string]any, error) {
	if depth > 64 {
		return nil, errors.New("response composition nesting exceeds 64 levels")
	}
	if variants, ok := s["anyOf"].([]any); ok {
		var first any
		nullable := false
		for _, v := range variants {
			m := obj(v)
			if len(m) == 1 && m["type"] == "null" {
				nullable = true
				continue
			}
			if first == nil {
				first = v
			} else if !reflect.DeepEqual(first, v) {
				return nil, errors.New("different anyOf variants cannot be traversed")
			}
		}
		branch, err := fieldShape(obj(first), depth+1)
		if err != nil {
			return nil, err
		}
		branch = maps.Clone(branch)
		if branch == nil {
			return nil, errors.New("missing anyOf container")
		}
		if nullable && containerType(branch) != "" {
			branch["type"] = []any{containerType(branch), "null"}
		}
		rest := maps.Clone(s)
		delete(rest, "anyOf")
		return fieldShape(map[string]any{"allOf": []any{rest, branch}}, depth+1)
	}
	parts, ok := s["allOf"].([]any)
	if !ok {
		return s, nil
	}
	base := maps.Clone(s)
	delete(base, "allOf")
	out := map[string]any{}
	props := map[string]any{}
	required := []any{}
	seen := map[string]bool{}
	kind := ""
	nullable := true
	join := func(dst map[string]any, k string, v any) {
		if prev, exists := dst[k]; exists {
			v = map[string]any{"allOf": []any{prev, v}}
		}
		dst[k] = v
	}
	for _, part := range append([]any{base}, parts...) {
		if part == true {
			continue
		}
		if obj(part) == nil {
			return nil, errors.New("unsupported allOf branch")
		}
		m, err := fieldShape(obj(part), depth+1)
		if err != nil {
			return nil, err
		}
		if _, typed := m["type"]; typed {
			t := containerType(m)
			if t == "" || kind != "" && kind != t {
				return nil, errors.New("incompatible allOf types")
			}
			kind = t
			nullable = nullable && m["type"] != t
		}
		for k, v := range obj(m["properties"]) {
			join(props, k, v)
		}
		if v, ok := m["items"]; ok {
			join(out, "items", v)
		}
		names, _ := m["required"].([]any)
		for _, v := range names {
			n, _ := v.(string)
			if !seen[n] {
				required = append(required, n)
				seen[n] = true
			}
		}
		for _, k := range []string{"title", "description", "minItems", "maxItems", "oneOf", "not", "if", "then", "else", "prefixItems", "dependentSchemas", "dependencies"} {
			if v, ok := m[k]; ok {
				out[k] = v
			}
		}
	}
	if kind != "" {
		out["type"] = kind
		if nullable {
			out["type"] = []any{kind, "null"}
		}
	}
	out["properties"] = props
	out["required"] = required
	return out, nil
}
