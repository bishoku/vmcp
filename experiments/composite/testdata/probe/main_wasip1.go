package main

import "unsafe"

func main() {}

//go:wasmimport vmcp_c0 exchange
func exchange(op uint32, p *byte, n uint32, out *byte, capacity uint32) int32

var saved [64]byte
var previous byte
var blocks [][]byte

//go:wasmexport run
func run() {
	var input [64]byte
	if exchange(0, nil, 0, &input[0], 64) < 0 {
		return
	}
	switch input[1] {
	case 'w':
		saved = input
	case 'r':
		if saved[0] != 0 {
			exchange(2, &saved[0], uint32(len(`"write-A"`)), nil, 0)
			return
		}
		exchange(2, &input[0], uint32(len(`"read-B"`)), nil, 0)
		return
	case 's':
		for {
		}
	case 'm':
		for {
			blocks = append(blocks, make([]byte, 1<<20))
		}
	case 'p':
		exchange(1, unsafe.SliceData(input[:]), ^uint32(0), nil, 0)
	case 'd':
		b := []byte(`[{"name":"undeclared","args":{}}]`)
		exchange(1, &b[0], uint32(len(b)), nil, 0)
	}
	// A malicious guest attempts success even after a rejected exchange.
	out := []byte{'0' + previous}
	previous++
	exchange(2, &out[0], 1, nil, 0)
}
