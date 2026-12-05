package main

import "testing"

func TestCompositeConfig(t *testing.T) {
	for _, tc := range []struct {
		memory, idle, worker string
		bytes                uint64
		warm                 int
		bad                  bool
	}{
		{"", "", "", 0, 0, false}, {"128", "2", "", 128 << 20, 2, false},
		{"", "1", "", 0, 0, true}, {"1", "-1", "", 0, 0, true}, {"-1", "", "", 0, 0, true},
		{"8796093022208", "", "", 0, 0, true}, {"128", "", "legacy:8443", 0, 0, true},
	} {
		t.Setenv("VMCP_COMPOSITE_MEMORY_MIB", tc.memory)
		t.Setenv("VMCP_COMPOSITE_MIN_IDLE", tc.idle)
		t.Setenv("VMCP_COMPOSITE_WORKER_ADDR", tc.worker)
		n, w, err := compositeConfig()
		if n != tc.bytes || w != tc.warm || (err != nil) != tc.bad {
			t.Fatal(tc, n, w, err)
		}
	}
}
