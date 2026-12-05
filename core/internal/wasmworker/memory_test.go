package wasmworker

import "testing"

func TestIsolatedStorageClearedBeforeReuse(t *testing.T) {
	pool := make(chan []byte, 1)
	// A smaller intervening instance must not expose a previous caller's tail
	// when the next instance grows into the retained capacity.
	for _, size := range []uint64{65536, 16, 65536} {
		b := &memoryLease{pool: pool, max: 65536}
		select {
		case b.buf = <-pool:
		default:
		}
		raw := b.Reallocate(size)
		if len(raw) != int(size) {
			t.Fatal("unexpected allocation")
		}
		for i, v := range raw {
			if v != 0 {
				t.Fatal("retained guest data")
			}
			raw[i] = 255
		}
		b.Free()
		if len(pool) != 0 {
			t.Fatal("released before invocation returned")
		}
		b.release()
		if len(pool) != 1 {
			t.Fatal("storage was not recycled")
		}
	}
}
