package callercontext

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"golang.org/x/net/http/httpguts"
)

// Metadata uses upstream slugs in management documents and immutable IDs in snapshots.
type Metadata map[string]map[string]string

// Reject JSON null instead of silently turning it into an empty string.
func (m *Metadata) UnmarshalJSON(data []byte) error {
	var raw map[string]map[string]*string
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return errors.New("expected upstream metadata object")
	}
	result := Metadata{}
	for target, fields := range raw {
		if fields == nil {
			return errors.New("expected metadata fields")
		}
		values := map[string]string{}
		for name, value := range fields {
			if value == nil {
				return errors.New("expected metadata string")
			}
			values[name] = *value
		}
		result[target] = values
	}
	*m = result
	return nil
}

func ValidateValues(values map[string]string) error {
	if len(values) == 0 || len(values) > 16 {
		return errors.New("configure between 1 and 16 metadata fields per target")
	}
	for name, value := range values {
		if !fieldRE.MatchString(name) || len(value) > 8192 || !httpguts.ValidHeaderFieldValue(value) {
			return errors.New("invalid metadata field name or header value")
		}
	}
	if raw, _ := json.Marshal(values); len(raw) > MaxBytes {
		return errors.New("metadata exceeds 32 KiB for target")
	}
	return nil
}

func (c *Config) InternalFields() []Field {
	if c != nil && c.Enabled {
		for _, group := range c.Namespaces {
			if group.MetaKey == Internal {
				return group.Fields
			}
		}
	}
	return nil
}

// ApplyInternal is shared by publication checks and per-target dispatch. The
// values never enter the caller metadata used by identity verification.
func ApplyInternal(fields []Field, values map[string]string, headers http.Header) error {
	for _, f := range fields {
		value := values[f.Name]
		if value == "" {
			if f.Required {
				return fmt.Errorf("required virtual server field %s is missing", f.Name)
			}
			continue
		}
		if f.Bearer {
			value = "Bearer " + value
		}
		if len(value) > 8192 || !httpguts.ValidHeaderFieldValue(value) {
			return fmt.Errorf("invalid virtual server header for field %s", f.Name)
		}
		if headers != nil {
			headers.Set(f.Header, value)
		}
	}
	return nil
}
