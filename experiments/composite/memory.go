package composite

import (
	"context"

	"github.com/tetratelabs/wazero/experimental"
)

// Bound idle storage across all hosts, including installations with many packages.
// Active calls never share a buffer. Oversized allocations are left to GC.
var idleMemory = make(chan []byte, 4)

const maxIdleBuffer = 16 << 20

// One lease per synchronous invocation. C0 uses private wasm32 memory only.
// Free can be called during cancellation, before the guest stack has unwound.
// Only the owner of Run can recycle storage, after module close and return.
type memoryLease struct {
	pool chan []byte
	buf  []byte
	max  uint64
}

func (l *memoryLease) bind(ctx context.Context) context.Context {
	return experimental.WithMemoryAllocator(ctx, experimental.MemoryAllocatorFunc(func(_, max uint64) experimental.LinearMemory {
		l.max = max
		select {
		case l.buf = <-l.pool:
		default:
		}
		return l
	}))
}

func (l *memoryLease) Reallocate(size uint64) []byte {
	if size > l.max || size < uint64(len(l.buf)) {
		return nil
	}
	if size > uint64(cap(l.buf)) {
		next := make([]byte, size, min(l.max, max(size, 2*uint64(cap(l.buf)))))
		copy(next, l.buf)
		l.buf = next
	}
	l.buf = l.buf[:size]
	return l.buf[:size:size]
}

func (l *memoryLease) Free() {}

func (l *memoryLease) release() {
	b := l.buf
	l.buf = nil
	if cap(b) == 0 || cap(b) > maxIdleBuffer {
		return
	}
	// Only the exposed prefix can have been written. Capacity beyond it was
	// zeroed before checkout or came from make. WASM memory never shrinks.
	clear(b)
	select {
	case l.pool <- b[:0]:
	default:
	}
}
