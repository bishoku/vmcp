// Package workerwire transports a single composite invocation per authenticated
// HTTP/2 stream. No credentials, provider locations or snapshot objects cross it.
package workerwire

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/bishoku/vmcp/core/internal/plugins"
)

const (
	prefix             = "/internal/composite/v1/"
	maxMessage         = 256 << 10
	maxPackage         = 16 << 20
	maxMetadata        = 4096
	maxDuration        = time.Minute
	keyHeader          = "Vmcp-Publication"
	callHeader         = "Vmcp-Invocation"
	timeoutHeader      = "Vmcp-Timeout-Ms"
	start         byte = 1
	steps         byte = 2
	answers       byte = 3
	finish        byte = 4
)

var (
	ErrProtocol    = errors.New("invalid composite exchange")
	ErrUnavailable = errors.New("composite worker unavailable")
	ErrBusy        = errors.New("composite worker at capacity")
	ErrRejected    = errors.New("composite invocation rejected")
)

type Call struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}
type Batch func(context.Context, []Call) ([]json.RawMessage, error)

// Spec excludes all routing and authorization data. Key commits to the exact
// gateway plan. A receipt additionally identifies a particular worker load.
type Spec struct {
	Key      string           `json:"key"`
	Digest   string           `json:"digest"`
	Tool     string           `json:"tool"`
	Settings plugins.Settings `json:"settings"`
}

func Digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func randomID() string         { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == id
}

func strict(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrProtocol
	}
	return nil
}

// Fixed header prevents an untrusted length from driving an unbounded allocation.
// Sequence counts complete batches. A reply always repeats its request sequence.
type frame struct {
	kind byte
	seq  uint32
	data []byte
}

func writeFrame(w io.Writer, f frame) error {
	if len(f.data) == 0 || len(f.data) > maxMessage {
		return ErrProtocol
	}
	var h [9]byte
	h[0] = f.kind
	binary.BigEndian.PutUint32(h[1:5], f.seq)
	binary.BigEndian.PutUint32(h[5:], uint32(len(f.data)))
	if _, err := w.Write(h[:]); err != nil {
		return err
	}
	_, err := w.Write(f.data)
	return err
}
func readFrame(r io.Reader) (frame, error) {
	var h [9]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return frame{}, err
	}
	n := binary.BigEndian.Uint32(h[5:])
	if n == 0 || n > maxMessage {
		return frame{}, ErrProtocol
	}
	f := frame{h[0], binary.BigEndian.Uint32(h[1:5]), make([]byte, n)}
	if _, err := io.ReadFull(r, f.data); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return frame{}, err
	}
	return f, nil
}

type budget struct{ bytes, calls int }

func (b *budget) take(data []byte) bool {
	if len(data) > b.bytes || len(data) > maxMessage || !json.Valid(data) {
		return false
	}
	b.bytes -= len(data)
	return true
}
func (b *budget) batch(raw []byte) ([]Call, error) {
	var calls []Call
	if !b.take(raw) || strict(raw, &calls) != nil || len(calls) == 0 || len(calls) > b.calls {
		return nil, ErrProtocol
	}
	for _, c := range calls {
		if !plugins.ValidIdentifier(c.Name) || !json.Valid(c.Args) {
			return nil, ErrProtocol
		}
	}
	b.calls -= len(calls)
	return calls, nil
}
