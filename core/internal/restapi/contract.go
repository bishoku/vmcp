package restapi

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sort"

	"github.com/bishoku/vmcp/core/internal/toolschema"
)

// DependencyContract is computed at publication time. Only Public may be
// advertised. Keep fixed hidden argument values bound to the internal grant.
type DependencyContract struct {
	Public  [32]byte
	private [32]byte
}

// InternalDigest binds hidden defaults as well as the public contract.
// Store it only in internal configuration. Never expose it in API or audit data.
func (c DependencyContract) InternalDigest() [32]byte {
	var b [64]byte
	copy(b[:32], c.Public[:])
	copy(b[32:], c.private[:])
	return sha256.Sum256(b[:])
}

// PrepareDependency is only needed for bound operations. Ordinary REST tools
// retain no extra validator or digest. The snapshot owns this immutable plan.
type PreparedDependency struct {
	Contract  DependencyContract
	projected *toolschema.Compiled
}

func (c *Compiled) PrepareDependency(name string) (*PreparedDependency, error) {
	op := c.Operations[name]
	if op == nil || !op.Definition.Enabled {
		return nil, errors.New("unknown dependency")
	}
	for _, tool := range c.Tools {
		if tool.Name != name {
			continue
		}
		var input, output map[string]any
		if decodeJSON(tool.InputSchema, &input) != nil || decodeJSON(tool.OutputSchema, &output) != nil {
			return nil, errors.New("invalid dependency schema")
		}
		normalizeRequired(input)
		normalizeRequired(output)
		d := op.Definition
		format := d.ResponseFormat
		if format == "" {
			format = "json"
		}
		statuses := append([]int{}, d.SuccessStatuses...)
		slices.Sort(statuses)
		// A schema default annotation alone does not enable REST substitution.
		type parameter struct {
			In, PathMode string
			Fallback     bool
		}
		routing := map[string]parameter{}
		fixed := map[string]any{}
		for _, p := range d.Parameters {
			value, has := op.ParameterDefaults[p.Name]
			if p.ExposeToMCP != nil && !*p.ExposeToMCP {
				var schema any
				if err := decodeJSON(p.Schema, &schema); err != nil {
					return nil, err
				}
				normalizeRequired(schema)
				fixed[p.Name] = []any{p.In, p.PathMode, schema, value}
				continue
			}
			routing[p.Name] = parameter{p.In, p.PathMode, has}
		}
		public, err := json.Marshal(struct {
			Version, Method, Path, Format, BodyArgument string
			ReadOnly                                    bool
			Statuses                                    []int
			Routing                                     map[string]parameter
			Input, Output                               map[string]any
		}{"rest-v1", d.Method, d.Path, format, op.BodyArgument, d.ReadOnly, slices.Compact(statuses), routing, input, output})
		if err != nil {
			return nil, err
		}
		hidden, err := json.Marshal(fixed)
		if err != nil {
			return nil, err
		}
		validator := toolschema.Compile(tool.OutputSchema)
		if err := validator.Err(); err != nil {
			return nil, err
		}
		return &PreparedDependency{Contract: DependencyContract{Public: sha256.Sum256(public), private: sha256.Sum256(hidden)}, projected: validator}, nil
	}
	return nil, errors.New("missing dependency tool")
}

// Required is a set. Preserve ordering inside defaults, constants and tuple schemas.
func normalizeRequired(schema any) {
	m, _ := schema.(map[string]any)
	if names, ok := m["required"].([]any); ok {
		sort.Slice(names, func(i, j int) bool { a, _ := names[i].(string); b, _ := names[j].(string); return a < b })
	}
	for _, key := range []string{"properties", "patternProperties", "dependentSchemas", "$defs", "definitions"} {
		children, _ := m[key].(map[string]any)
		for _, v := range children {
			normalizeRequired(v)
		}
	}
	for _, key := range []string{"items", "contains", "additionalProperties", "propertyNames", "not", "if", "then", "else", "unevaluatedItems", "unevaluatedProperties"} {
		if child, ok := m[key]; ok {
			normalizeRequired(child)
		}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		children, _ := m[key].([]any)
		for _, v := range children {
			normalizeRequired(v)
		}
	}
}

// ValidateProjected checks the exact JSON handed to the guest after masking.
// The published MCP schema wraps the projected value in a result property.
func (d *PreparedDependency) ValidateProjected(raw json.RawMessage) error {
	wrapped, err := json.Marshal(map[string]json.RawMessage{"result": raw})
	if d == nil || len(raw) == 0 || err != nil || d.projected.Validate(wrapped) != nil {
		return errors.New("dependency result violates projected schema")
	}
	return nil
}

// ValidArguments checks guest input before masking. REST preparation validates
// the transformed document again and applies the normal parameter rules.
func (op *PreparedOperation) ValidArguments(raw json.RawMessage) bool {
	var args map[string]any
	return op != nil && op.Input != nil && decodeJSON(raw, &args) == nil && args != nil && op.Input.Validate(args) == nil
}
