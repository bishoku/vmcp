package main

import (
	"slices"
	"testing"
)

func TestParseAgentScopes(t *testing.T) {
	for raw, want := range map[string][]string{"": nil, "  ": nil, "openid": {"openid"}, "openid, mcp:read": {"openid", "mcp:read"}} {
		got, err := parseAgentScopes(raw)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("parseAgentScopes(%q) = %v, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"a,,b", "a b", "a\r\nb", `a"b`, `a\b`, "é"} {
		if _, err := parseAgentScopes(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
