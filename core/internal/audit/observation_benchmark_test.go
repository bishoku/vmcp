package audit

import (
	"context"
	"testing"
)

func BenchmarkAuditAdmissionPreparation(b *testing.B) {
	r := &Runtime{Strict: &Durable{write: func(context.Context, Event) error { return nil }}, fallback: "strict"}
	settings := DefaultSettings()
	r.current.Store(&settings)
	e := Event{Scope: "virtual", Method: "tools/call", Access: &AccessContext{Tenant: "default", Origin: "virtual", Classification: "tenant", Revision: 1}}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.Admit(b.Context(), e); err != nil {
			b.Fatal(err)
		}
	}
}
