package audit

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"

	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/klauspost/compress/zstd"
)

// JSON cannot start with NUL. Authenticate the version, length and independent
// Zstandard frame inside the ciphertext. Rotation preserves these opaque bytes.
const compressedPayload = "\x00vmcp-audit\x02"
const maxCaptureBytes = 1 << 20

// Bound codec concurrency independently of the number of request goroutines.
// EncodeAll and DecodeAll reset their history between events.
var payloadEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(2), zstd.WithWindowSize(maxCaptureBytes))
})
var payloadDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(2), zstd.WithDecoderMaxMemory(maxCaptureBytes), zstd.WithDecoderMaxWindow(maxCaptureBytes), zstd.WithDecodeAllCapLimit(true))
})

func packPayload(raw []byte) []byte {
	if len(raw) < 4096 {
		return raw
	}
	enc, err := payloadEncoder()
	if err != nil {
		return raw
	}
	header := binary.BigEndian.AppendUint32([]byte(compressedPayload), uint32(len(raw)))
	encoded := enc.EncodeAll(raw, header)
	if len(encoded) >= len(raw) {
		return raw
	}
	return encoded
}

// OpenPayload authenticates before inspecting the frame or allocating output.
func OpenPayload(box *secrets.Box, id string, cipher []byte) ([]byte, error) {
	raw, err := box.OpenBound(cipher, id, "audit.payload")
	if err != nil {
		return nil, err
	}
	invalid := errors.New("invalid audit payload")
	if bytes.HasPrefix(raw, []byte(compressedPayload)) {
		block := raw[len(compressedPayload):]
		if len(block) < 4 {
			return nil, invalid
		}
		n := binary.BigEndian.Uint32(block)
		if n == 0 || n > maxCaptureBytes {
			return nil, invalid
		}
		dec, err := payloadDecoder()
		if err != nil {
			return nil, invalid
		}
		raw, err = dec.DecodeAll(block[4:], make([]byte, 0, n))
		if err != nil || len(raw) != int(n) {
			return nil, invalid
		}
	}
	if len(raw) > maxCaptureBytes || !json.Valid(raw) {
		return nil, invalid
	}
	return raw, nil
}
