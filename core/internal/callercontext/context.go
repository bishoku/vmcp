// Package callercontext carries caller-supplied data, not verified identity.
package callercontext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const MaxBytes = 32768

type Field struct {
	Name     string `json:"name"`
	Header   string `json:"header,omitempty"`
	Bearer   bool   `json:"bearer,omitempty"`
	Required bool   `json:"required,omitempty"`
}
type Namespace struct {
	MetaKey string  `json:"metaKey"`
	Fields  []Field `json:"fields"`
}

type Config struct {
	Enabled    bool        `json:"enabled"`
	Namespaces []Namespace `json:"namespaces,omitempty"`
}

// UnmarshalJSON normalizes pre-3.1.3 rows and management inputs at the boundary.
// Keep strict field validation even when called by a DisallowUnknownFields decoder.
func (c *Config) UnmarshalJSON(data []byte) error {
	var input struct {
		Enabled    bool        `json:"enabled"`
		Namespaces []Namespace `json:"namespaces"`
		MetaKey    *string     `json:"metaKey"`
		Fields     []Field     `json:"fields"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return err
	}
	if input.MetaKey != nil || input.Fields != nil {
		if input.Namespaces != nil {
			return errors.New("cannot mix namespaces and legacy caller context fields")
		}
		group := Namespace{Fields: input.Fields}
		if input.MetaKey != nil {
			group.MetaKey = *input.MetaKey
		}
		input.Namespaces = []Namespace{group}
	}
	for i := range input.Namespaces {
		if input.Namespaces[i].Fields == nil {
			input.Namespaces[i].Fields = []Field{}
		}
	}
	*c = Config{Enabled: input.Enabled, Namespaces: input.Namespaces}
	return nil
}

const Internal = "vmcp/internal"

// SplitIdentityField splits at the last dot because namespaces can contain dots.
func SplitIdentityField(key string) (string, string, bool) {
	i := strings.LastIndexByte(key, '.')
	if i < 0 {
		return "", "", false
	}
	ns, name := key[:i], key[i+1:]
	return ns, name, validNamespace(ns) && fieldRE.MatchString(name)
}

func validNamespace(key string) bool {
	return key != Internal && len(key) <= 256 && namespaceRE.MatchString(key)
}

func (c *Config) IdentityFields() []string {
	fields := []string{}
	if c != nil && c.Enabled {
		for _, g := range c.Namespaces {
			if !validNamespace(g.MetaKey) {
				continue
			}
			for _, f := range g.Fields {
				fields = append(fields, g.MetaKey+"."+f.Name)
			}
		}
	}
	return fields
}

var namespaceRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._/-]*$`)
var fieldRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var headerRE = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$")

// Validate checks destinations, never token contents. Static headers and managed
// authentication must not compete with dynamic headers.
func (c *Config) Validate(kind string, static []map[string]string, managedAuth bool) error {
	if c == nil || !c.Enabled {
		return nil
	}
	if len(c.Namespaces) == 0 {
		return errors.New("configure at least one caller context namespace")
	}
	keys, headers := map[string]bool{}, map[string]bool{}
	count := 0
	for _, g := range c.Namespaces {
		if (!validNamespace(g.MetaKey) && !(kind == "rest" && g.MetaKey == Internal)) || keys[g.MetaKey] {
			return errors.New("invalid, reserved or duplicate metadata namespace")
		}
		keys[g.MetaKey] = true
		count += len(g.Fields)
		if len(g.Fields) == 0 || count > 16 {
			return errors.New("configure at least one field per namespace and at most 16 in total")
		}
		names := map[string]bool{}
		for _, f := range g.Fields {
			if !fieldRE.MatchString(f.Name) || names[f.Name] {
				return errors.New("invalid or duplicate field name")
			}
			names[f.Name] = true
			if kind != "rest" {
				if f.Header != "" || f.Bearer {
					return errors.New("header mappings are only supported for REST upstreams")
				}
				continue
			}
			h := strings.ToLower(f.Header)
			if !headerRE.MatchString(f.Header) || headers[h] {
				return errors.New("invalid or duplicate target header")
			}
			headers[h] = true
			switch h {
			case "host", "content-length", "connection", "transfer-encoding", "upgrade", "proxy-authorization", "proxy-connection", "te", "trailer", "keep-alive", "content-type", "accept":
				return errors.New("target header is transport managed")
			}
			if strings.HasPrefix(h, "x-vmcp-") {
				return errors.New("X-VMCP headers are reserved")
			}
			if f.Bearer && h != "authorization" {
				return errors.New("Bearer prefix requires Authorization header")
			}
			if managedAuth && h == "authorization" {
				return errors.New("Authorization conflicts with managed authentication")
			}
			for _, values := range static {
				for key := range values {
					if strings.EqualFold(key, f.Header) {
						return fmt.Errorf("target header %s conflicts with a static header", f.Header)
					}
				}
			}
		}
	}
	return nil
}

// Prepare selects string fields from configured namespaces. Unknown metadata is omitted.
// Errors never contain caller-provided values.
func (c *Config) Prepare(raw json.RawMessage, kind string) (json.RawMessage, http.Header, error) {
	return c.PrepareTarget(raw, kind, nil)
}

func (c *Config) PrepareTarget(raw json.RawMessage, kind string, internal map[string]string) (json.RawMessage, http.Header, error) {
	if c == nil || !c.Enabled {
		return nil, nil, nil
	}
	if len(raw) > MaxBytes {
		return nil, nil, errors.New("caller metadata exceeds 32 KiB")
	}
	var meta map[string]json.RawMessage
	if len(raw) > 0 && json.Unmarshal(raw, &meta) != nil {
		return nil, nil, errors.New("caller metadata must be an object")
	}
	groups := map[string]map[string]string{}
	headers := http.Header{}
	for _, g := range c.Namespaces {
		if g.MetaKey == Internal {
			if kind != "rest" {
				return nil, nil, errors.New("reserved metadata namespace")
			}
			if err := ApplyInternal(g.Fields, internal, headers); err != nil {
				return nil, nil, err
			}
			continue
		}
		var values map[string]json.RawMessage
		if value, ok := meta[g.MetaKey]; ok {
			if string(value) == "null" || json.Unmarshal(value, &values) != nil || values == nil {
				return nil, nil, errors.New("caller context must be an object")
			}
		}
		selected := map[string]string{}
		for _, f := range g.Fields {
			value, ok := values[f.Name]
			if !ok {
				if f.Required {
					return nil, nil, fmt.Errorf("required caller context field %s is missing", f.Name)
				}
				continue
			}
			var s string
			if string(value) == "null" || json.Unmarshal(value, &s) != nil || len(s) > 8192 || strings.ContainsAny(s, "\r\n\x00") {
				return nil, nil, fmt.Errorf("invalid caller context field %s", f.Name)
			}
			if s == "" {
				if f.Required {
					return nil, nil, fmt.Errorf("required caller context field %s is empty", f.Name)
				}
				continue
			}
			selected[f.Name] = s
			if kind == "rest" {
				if f.Bearer {
					s = "Bearer " + s
				}
				if len(s) > 8192 {
					return nil, nil, errors.New("caller context header exceeds 8 KiB")
				}
				headers.Set(f.Header, s)
			}
		}
		if len(selected) > 0 {
			groups[g.MetaKey] = selected
		}
	}
	if len(groups) == 0 {
		return nil, headers, nil
	}
	out, _ := json.Marshal(groups)
	return out, headers, nil
}

type headerKey struct{}

func WithHeaders(ctx context.Context, headers http.Header) context.Context {
	return context.WithValue(ctx, headerKey{}, headers.Clone())
}
func ApplyHeaders(ctx context.Context, req *http.Request) {
	if h, ok := ctx.Value(headerKey{}).(http.Header); ok {
		for k, v := range h {
			req.Header[k] = append([]string(nil), v...)
		}
	}
}
