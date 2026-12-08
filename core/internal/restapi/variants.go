package restapi

import (
	"errors"
	"maps"
	"reflect"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

// A branch is matched against its original constraints. Sibling constraints
// already passed full validation and only contribute to field discovery.
type alternative struct{ match, shape any }
type variantPlan struct {
	validator *jsonschema.Schema
	plan      *projectionNode
}

// Split one union at a time. Keep the compact nullable representation where
// fieldShape can already resolve identical alternatives.
func alternatives(s map[string]any, depth int) ([]alternative, error) {
	if depth > 64 {
		return nil, errors.New("response composition nesting exceeds 64 levels")
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		parts, ok := s[key].([]any)
		if !ok {
			continue
		}
		if key == "anyOf" {
			var first any
			same := true
			for _, p := range parts {
				if isNull(p) {
					continue
				}
				if first == nil {
					first = p
				} else if !reflect.DeepEqual(first, p) {
					same = false
					break
				}
			}
			if same && first != nil {
				nested, err := alternatives(obj(first), depth+1)
				if err != nil {
					return nil, err
				}
				if len(nested) == 0 {
					rest := maps.Clone(s)
					delete(rest, key)
					other, err := alternatives(rest, depth+1)
					if err != nil {
						return nil, err
					}
					if len(other) == 0 {
						return nil, nil
					}
				}
			}
		}
		rest := maps.Clone(s)
		delete(rest, key)
		if len(parts) > 128 {
			return nil, errors.New("response projection exceeds 128 variant branches")
		}
		result := make([]alternative, 0, len(parts))
		for _, p := range parts {
			shape := p
			if len(rest) > 0 && !isNull(p) {
				shape = map[string]any{"allOf": []any{rest, p}}
			}
			result = append(result, alternative{p, shape})
		}
		return result, nil
	}
	parts, _ := s["allOf"].([]any)
	for i, p := range parts {
		branches, err := alternatives(obj(p), depth+1)
		if err != nil {
			return nil, err
		}
		if len(branches) == 0 {
			continue
		}
		for j, b := range branches {
			if isNull(b.shape) {
				continue
			}
			copyParts := append([]any(nil), parts...)
			copyParts[i] = b.shape
			copySchema := maps.Clone(s)
			copySchema["allOf"] = copyParts
			branches[j].shape = copySchema
		}
		return branches, nil
	}
	return nil, nil
}
func isNull(v any) bool { m := obj(v); return len(m) == 1 && m["type"] == "null" }

type projectionBuilder struct {
	used      map[*projectionNode]bool
	remaining int
}

func (b *projectionBuilder) variants(plan, requested *projectionNode, branches []alternative, depth int) (any, error) {
	outputs := []any{}
	seen := map[string]bool{}
	for _, branch := range branches {
		b.remaining--
		if b.remaining < 0 {
			return nil, errors.New("response projection exceeds 128 variant branches")
		}
		validator, err := compileSchema(raw(branch.match))
		if err != nil {
			return nil, err
		}
		child := &projectionNode{}
		var output any = branch.shape
		if !isNull(branch.shape) {
			output, err = b.project(branch.shape, requested, child, depth+1)
			if err != nil {
				return nil, err
			}
		}
		plan.variants = append(plan.variants, variantPlan{validator, child})
		key := string(raw(output))
		if !seen[key] {
			seen[key] = true
			outputs = append(outputs, output)
		}
	}
	if len(outputs) == 1 {
		return outputs[0], nil
	}
	// Removing the distinguishing fields can make formerly exclusive outputs overlap.
	return map[string]any{"anyOf": outputs}, nil
}
