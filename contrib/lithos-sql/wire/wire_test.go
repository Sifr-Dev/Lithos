package wire

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/Sifr-Dev/lithos-sql/bson"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	body := bson.D(bson.F("find", "people"), bson.F("limit", int32(5)))
	raw, err := Encode(7, body)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	msg, err := Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if msg.RequestID != 7 {
		t.Errorf("request id = %d, want 7", msg.RequestID)
	}
	if msg.ResponseTo != 0 {
		t.Errorf("responseTo = %d, want 0", msg.ResponseTo)
	}
	if v, _ := msg.Body.Get("find"); v != "people" {
		t.Errorf("find = %v", v)
	}
	if v, _ := msg.Body.Get("limit"); v != int32(5) {
		t.Errorf("limit = %v (%T)", v, v)
	}
}

func TestEncodeHeaderIsWellFormed(t *testing.T) {
	raw, err := Encode(1, bson.D(bson.F("ping", int32(1))))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if got := int(binary.LittleEndian.Uint32(raw[0:4])); got != len(raw) {
		t.Errorf("header length = %d, actual = %d", got, len(raw))
	}
	if op := int32(binary.LittleEndian.Uint32(raw[12:16])); op != OpMsg {
		t.Errorf("opcode = %d, want %d", op, OpMsg)
	}
	if raw[20] != 0x00 {
		t.Errorf("first section kind = %d, want 0", raw[20])
	}
}

func TestDecodeRejectsShortInput(t *testing.T) {
	if _, err := Decode(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("expected an error for a short header")
	}
}

func TestDecodeRejectsBadLength(t *testing.T) {
	raw, err := Encode(1, bson.D(bson.F("ping", int32(1))))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	binary.LittleEndian.PutUint32(raw[0:4], 4)
	if _, err := Decode(bytes.NewReader(raw)); err == nil {
		t.Fatal("expected an error for an out-of-range length")
	}
}

func TestDecodeRejectsWrongOpcode(t *testing.T) {
	raw, err := Encode(1, bson.D(bson.F("ping", int32(1))))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	binary.LittleEndian.PutUint32(raw[12:16], 2004)
	if _, err := Decode(bytes.NewReader(raw)); err == nil {
		t.Fatal("expected an error for a non-OP_MSG opcode")
	}
}

func TestDecodeRejectsUnknownSectionKind(t *testing.T) {
	raw, err := Encode(1, bson.D(bson.F("ping", int32(1))))
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	raw[20] = 0x07
	if _, err := Decode(bytes.NewReader(raw)); err == nil {
		t.Fatal("expected an error for an unknown section kind")
	}
}

func TestDecodeReadsDocumentSequence(t *testing.T) {
	// Build a reply shaped like a find: body carries the cursor, and the batch
	// arrives as a kind-1 sequence, which is how a server may send it.
	first, err := bson.Marshal(bson.D(bson.F("_id", int32(1)), bson.F("name", "a")))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	second, err := bson.Marshal(bson.D(bson.F("_id", int32(2)), bson.F("name", "b")))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	id := []byte("firstBatch\x00")
	seqPayload := append(append([]byte{}, first...), second...)
	seqSize := 4 + len(id) + len(seqPayload) + 1
	seq := make([]byte, 4, seqSize)
	binary.LittleEndian.PutUint32(seq[0:4], uint32(seqSize))
	seq = append(seq, id...)
	seq = append(seq, seqPayload...)
	seq = append(seq, 0x00)

	body, err := bson.Marshal(bson.D(bson.F("ok", int32(1))))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	total := 16 + 4 + 1 + len(body) + 1 + len(seq)
	msg := make([]byte, 16, total)
	binary.LittleEndian.PutUint32(msg[0:4], uint32(total))
	binary.LittleEndian.PutUint32(msg[4:8], 9)
	binary.LittleEndian.PutUint32(msg[8:12], 3)
	binary.LittleEndian.PutUint32(msg[12:16], OpMsg)
	msg = append(msg, 0, 0, 0, 0) // flags
	msg = append(msg, 0x00)
	msg = append(msg, body...)
	msg = append(msg, 0x01)
	msg = append(msg, seq...)

	decoded, err := Decode(bytes.NewReader(msg))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.ResponseTo != 3 {
		t.Errorf("responseTo = %d, want 3", decoded.ResponseTo)
	}
	if len(decoded.Sequences) != 1 {
		t.Fatalf("sequences = %d, want 1", len(decoded.Sequences))
	}
	got := decoded.Sequences[0]
	if got.Identifier != "firstBatch" {
		t.Errorf("identifier = %q", got.Identifier)
	}
	if len(got.Docs) != 2 {
		t.Fatalf("docs = %d, want 2", len(got.Docs))
	}
	if v, _ := got.Docs[1].Get("name"); v != "b" {
		t.Errorf("second doc name = %v", v)
	}
}
