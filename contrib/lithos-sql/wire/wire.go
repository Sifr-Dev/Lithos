// Package wire implements the OP_MSG subset of the MongoDB wire protocol that
// a Lithos server speaks: a 16-byte header, a 32-bit flag word, and one or more
// sections. Only section kind 0 (a single body document) is written. Section
// kind 1 (document sequences) is read because a server may answer a find with
// one, and skipping it would silently drop rows.
package wire

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/Sifr-Dev/lithos-sql/bson"
)

// OpMsg is the only opcode a Lithos server accepts or emits.
const OpMsg = 2013

// MaxMessageSize mirrors the server's 48 MB ceiling.
const MaxMessageSize = 48_000_000

// headerLen is the fixed size of the message header.
const headerLen = 16

// Message is a decoded OP_MSG.
type Message struct {
	RequestID  int32
	ResponseTo int32
	Flags      uint32
	Body       bson.Doc
	Sequences  []Sequence
}

// Sequence is one kind-1 section: an identifier and the documents under it.
type Sequence struct {
	Identifier string
	Docs       []bson.Doc
}

// Encode builds one OP_MSG carrying a single body document.
func Encode(requestID int32, body bson.Doc) ([]byte, error) {
	doc, err := bson.Marshal(body)
	if err != nil {
		return nil, err
	}
	// header + flags + section kind + document
	total := headerLen + 4 + 1 + len(doc)
	if total > MaxMessageSize {
		return nil, fmt.Errorf("wire: message of %d bytes exceeds the %d byte limit", total, MaxMessageSize)
	}
	out := make([]byte, headerLen, total)
	binary.LittleEndian.PutUint32(out[0:4], uint32(total))
	binary.LittleEndian.PutUint32(out[4:8], uint32(requestID))
	binary.LittleEndian.PutUint32(out[8:12], 0)
	binary.LittleEndian.PutUint32(out[12:16], OpMsg)
	var flags [4]byte
	out = append(out, flags[:]...)
	out = append(out, 0x00) // section kind 0: body
	out = append(out, doc...)
	return out, nil
}

// Decode reads exactly one OP_MSG from r.
func Decode(r io.Reader) (*Message, error) {
	hdr := make([]byte, headerLen)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	length := int(int32(binary.LittleEndian.Uint32(hdr[0:4])))
	if length < headerLen+5 || length > MaxMessageSize {
		return nil, fmt.Errorf("wire: invalid message length %d", length)
	}
	if op := int32(binary.LittleEndian.Uint32(hdr[12:16])); op != OpMsg {
		return nil, fmt.Errorf("wire: unsupported opcode %d, only OP_MSG %d is handled", op, OpMsg)
	}
	msg := &Message{
		RequestID:  int32(binary.LittleEndian.Uint32(hdr[4:8])),
		ResponseTo: int32(binary.LittleEndian.Uint32(hdr[8:12])),
	}
	rest := make([]byte, length-headerLen)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, err
	}
	if len(rest) < 5 {
		return nil, fmt.Errorf("wire: message body of %d bytes is too short", len(rest))
	}
	msg.Flags = binary.LittleEndian.Uint32(rest[0:4])
	payload := rest[4:]
	seenBody := false
	for len(payload) > 0 {
		kind := payload[0]
		payload = payload[1:]
		switch kind {
		case 0:
			doc, n, err := bson.Unmarshal(payload)
			if err != nil {
				return nil, fmt.Errorf("wire: body document: %w", err)
			}
			if seenBody {
				return nil, fmt.Errorf("wire: message has more than one body section")
			}
			msg.Body = doc
			seenBody = true
			payload = payload[n:]
		case 1:
			if len(payload) < 5 {
				return nil, fmt.Errorf("wire: truncated document sequence")
			}
			size := int(int32(binary.LittleEndian.Uint32(payload[0:4])))
			if size < 5 || size > len(payload) {
				return nil, fmt.Errorf("wire: document sequence size %d is out of range", size)
			}
			seqBytes := payload[:size]
			payload = payload[size:]
			id, off, err := readCString(seqBytes, 4)
			if err != nil {
				return nil, err
			}
			seq := Sequence{Identifier: id}
			for off < len(seqBytes)-1 {
				doc, n, err := bson.Unmarshal(seqBytes[off:])
				if err != nil {
					return nil, fmt.Errorf("wire: sequence %q: %w", id, err)
				}
				seq.Docs = append(seq.Docs, doc)
				off += n
			}
			msg.Sequences = append(msg.Sequences, seq)
		default:
			return nil, fmt.Errorf("wire: unknown section kind %d", kind)
		}
	}
	if !seenBody {
		return nil, fmt.Errorf("wire: message has no body section")
	}
	return msg, nil
}

func readCString(buf []byte, off int) (string, int, error) {
	start := off
	for off < len(buf) && buf[off] != 0x00 {
		off++
	}
	if off >= len(buf) {
		return "", 0, fmt.Errorf("wire: unterminated identifier at offset %d", start)
	}
	return string(buf[start:off]), off + 1, nil
}
