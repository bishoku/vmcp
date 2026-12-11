package managedcerts

import (
	"strings"
	"testing"
)

func TestImportRejectsDistinctInputErrors(t *testing.T) {
	const block = "-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n"
	for _, tc := range []struct{ input, reason string }{
		{strings.Repeat(" ", 65537), "64 KiB"},
		{block + block, "multiple certificates"},
		{block + "-----BEGIN PRIVATE KEY-----", "private key"},
		{"not a PEM", "no PEM certificate"},
		{block, "invalid X.509"},
	} {
		_, err := Parse(tc.input)
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("want %q, got %v", tc.reason, err)
		}
	}
}
