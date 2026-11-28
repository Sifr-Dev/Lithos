// Package wire implements the OP_MSG subset of the MongoDB wire protocol used
// by Lithos. It is not a complete MongoDB driver compatibility layer.
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

const (
	// OpMsg is the only opcode Lithos accepts or emits.
	OpMsg = 2013
	// MaxMessageSize mirrors MongoDB's 48MB message limit.
	MaxMessageSize = 48_000_000
	// MaxBsonObjectSize mirrors MongoDB's 16MB document limit.
	MaxBsonObjectSize = 16 * 1024 * 1024

	flagChecksum   = 1 << 0
	flagMoreToCome = 1 << 1
	flagExhaustAll = 1 << 16
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Sequence is an OP_MSG document sequence (section kind 1).
type Sequence struct {
	Identifier string
	Docs       []bson.Doc
}

// Message is a decoded OP_MSG.
type Message struct {
	RequestID  int32
	ResponseTo int32
	Flags      uint32
	Body       bson.Doc
	Sequences  []Sequence
}

// ProtocolError describes a malformed wire message.
type ProtocolError struct{ Message string }

func (e *ProtocolError) Error() string { return "wire: " + e.Message }

func protoErr(format string, args ...any) error {
	return &ProtocolError{Message: fmt.Sprintf(format, args...)}
}

// ReadMessage reads one OP_MSG from r.
func ReadMessage(r io.Reader) (*Message, error) {
	hdr := make([]byte, 16)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	length := int32(binary.LittleEndian.Uint32(hdr[0:4]))
	reqID := int32(binary.LittleEndian.Uint32(hdr[4:8]))
	respTo := int32(binary.LittleEndian.Uint32(hdr[8:12]))
	opCode := int32(binary.LittleEndian.Uint32(hdr[12:16]))
	if length < 21 || length > MaxMessageSize {
		return nil, protoErr("invalid message length %d", length)
	}
	if opCode != OpMsg {
		return nil, protoErr("unsupported opcode %d (only OP_MSG %d)", opCode, OpMsg)
	}
	buf := make([]byte, int(length)-16)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	msg := &Message{RequestID: reqID, ResponseTo: respTo}
	if len(buf) < 5 {
		return nil, protoErr("message body too short")
	}
	msg.Flags = binary.LittleEndian.Uint32(buf[0:4])
	payload := buf[4:]
	if msg.Flags&flagChecksum != 0 {
		if len(payload) < 4 {
			return nil, protoErr("checksum flag set but message too short")
		}
		want := binary.LittleEndian.Uint32(payload[len(payload)-4:])
		got := crc32.Checksum(append(append([]byte{}, hdr...), buf[:len(buf)-4]...), crcTable)
		if want != got {
			return nil, protoErr("message checksum mismatch")
		}
		payload = payload[:len(payload)-4]
	}
	seenBody := false
	for len(payload) > 0 {
		kind := payload[0]
		payload = payload[1:]
		switch kind {
		case 0:
			d, n, err := bson.DecodeOne(payload)
			if err != nil {
				return nil, protoErr("body document: %v", err)
			}
			if seenBody {
				return nil, protoErr("multiple body sections")
			}
			msg.Body = d
			seenBody = true
			payload = payload[n:]
		case 1:
			if len(payload) < 4 {
				return nil, protoErr("truncated document sequence")
			}
			size := int(int32(binary.LittleEndian.Uint32(payload[0:4])))
			if size < 5 || size > len(payload) {
				return nil, protoErr("invalid document sequence size %d", size)
			}
			seq := payload[:size]
			payload = payload[size:]
			id, off, err := readCString(seq, 4)
			if err != nil {
				return nil, err
			}
			docs := []bson.Doc{}
			for off < len(seq) {
				d, n, err := bson.DecodeOne(seq[off:])
				if err != nil {
					return nil, protoErr("document sequence %q: %v", id, err)
				}
				docs = append(docs, d)
				off += n
			}
			msg.Sequences = append(msg.Sequences, Sequence{Identifier: id, Docs: docs})
		default:
			return nil, protoErr("unknown section kind %d", kind)
		}
	}
	if !seenBody {
		return nil, protoErr("message has no body section")
	}
	return msg, nil
}

func readCString(b []byte, off int) (string, int, error) {
	for i := off; i < len(b); i++ {
		if b[i] == 0 {
			return string(b[off:i]), i + 1, nil
		}
	}
	return "", 0, protoErr("unterminated cstring")
}

// EncodeMessage serializes an OP_MSG with a single body section.
func EncodeMessage(requestID, responseTo int32, body bson.Doc) ([]byte, error) {
	enc, err := bson.Encode(body)
	if err != nil {
		return nil, err
	}
	total := 16 + 4 + 1 + len(enc)
	if total > MaxMessageSize {
		return nil, protoErr("reply exceeds maximum message size")
	}
	out := make([]byte, total)
	binary.LittleEndian.PutUint32(out[0:4], uint32(total))
	binary.LittleEndian.PutUint32(out[4:8], uint32(requestID))
	binary.LittleEndian.PutUint32(out[8:12], uint32(responseTo))
	binary.LittleEndian.PutUint32(out[12:16], OpMsg)
	binary.LittleEndian.PutUint32(out[16:20], 0) // flags
	out[20] = 0                                  // section kind 0
	copy(out[21:], enc)
	return out, nil
}

// WriteMessage writes an OP_MSG reply.
func WriteMessage(w io.Writer, requestID, responseTo int32, body bson.Doc) error {
	b, err := EncodeMessage(requestID, responseTo, body)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// MergeSequences moves document sequences into body fields, which is how
// commands are consumed after decoding.
func (m *Message) MergeSequences() {
	for _, seq := range m.Sequences {
		arr := make(bson.Array, len(seq.Docs))
		for i := range seq.Docs {
			arr[i] = seq.Docs[i]
		}
		if existing, ok := m.Body.Get(seq.Identifier); ok {
			if ea, ok := existing.(bson.Array); ok {
				arr = append(ea, arr...)
			}
		}
		m.Body = m.Body.Set(seq.Identifier, arr)
	}
}

// ErrClosed is returned when the transport is closed.
var ErrClosed = errors.New("wire: connection closed")
