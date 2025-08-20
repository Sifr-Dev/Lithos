package wire

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

func TestMessageRoundTrip(t *testing.T) {
	body := bson.D(bson.F("find", "docs"), bson.F("$db", "test"), bson.F("filter", bson.D(bson.F("a", int32(1)))))
	raw, err := EncodeMessage(11, 3, body)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if msg.RequestID != 11 || msg.ResponseTo != 3 || msg.Flags != 0 {
		t.Fatalf("header: %+v", msg)
	}
	if msg.Body.MustGet("find") != "docs" {
		t.Fatalf("body: %s", msg.Body.String())
	}
}

func TestDocumentSequenceDecoding(t *testing.T) {
	body, _ := bson.Encode(bson.D(bson.F("insert", "c"), bson.F("$db", "d")))
	one, _ := bson.Encode(bson.D(bson.F("_id", int32(1))))
	two, _ := bson.Encode(bson.D(bson.F("_id", int32(2))))
	var seq bytes.Buffer
	seq.WriteString("documents")
	seq.WriteByte(0)
	seq.Write(one)
	seq.Write(two)

	raw := make([]byte, 16)
	binary.LittleEndian.PutUint32(raw[4:8], 5)
	binary.LittleEndian.PutUint32(raw[12:16], OpMsg)
	raw = append(raw, 0, 0, 0, 0) // flags
	raw = append(raw, 0)          // kind 0
	raw = append(raw, body...)
	raw = append(raw, 1) // kind 1
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], uint32(4+seq.Len()))
	raw = append(raw, sz[:]...)
	raw = append(raw, seq.Bytes()...)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(len(raw)))

	msg, err := ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Sequences) != 1 || msg.Sequences[0].Identifier != "documents" || len(msg.Sequences[0].Docs) != 2 {
		t.Fatalf("sequence: %+v", msg.Sequences)
	}
	msg.MergeSequences()
	if arr, ok := msg.Body.MustGet("documents").(bson.Array); !ok || len(arr) != 2 {
		t.Fatalf("merged: %s", msg.Body.String())
	}
}

func TestChecksumFlag(t *testing.T) {
	body, _ := bson.Encode(bson.D(bson.F("ping", int32(1))))
	raw := make([]byte, 16+4+1+len(body)+4)
	binary.LittleEndian.PutUint32(raw[0:4], uint32(len(raw)))
	binary.LittleEndian.PutUint32(raw[4:8], 9)
	binary.LittleEndian.PutUint32(raw[12:16], OpMsg)
	binary.LittleEndian.PutUint32(raw[16:20], flagChecksum)
	raw[20] = 0
	copy(raw[21:], body)
	sum := crc32.Checksum(raw[:len(raw)-4], crcTable)
	binary.LittleEndian.PutUint32(raw[len(raw)-4:], sum)
	if _, err := ReadMessage(bytes.NewReader(raw)); err != nil {
		t.Fatalf("valid checksum rejected: %v", err)
	}
	raw[len(raw)-5] ^= 0xff
	if _, err := ReadMessage(bytes.NewReader(raw)); err == nil {
		t.Fatal("corrupt checksum accepted")
	}
}

func TestMalformedMessages(t *testing.T) {
	cases := [][]byte{
		{1, 0, 0, 0},
		func() []byte {
			b := make([]byte, 16)
			binary.LittleEndian.PutUint32(b[0:4], 16)
			binary.LittleEndian.PutUint32(b[12:16], OpMsg)
			return b
		}(),
		func() []byte {
			b := make([]byte, 21)
			binary.LittleEndian.PutUint32(b[0:4], 21)
			binary.LittleEndian.PutUint32(b[12:16], 2004) // OP_QUERY
			return b
		}(),
	}
	for i, b := range cases {
		if _, err := ReadMessage(bytes.NewReader(b)); err == nil {
			t.Fatalf("case %d: expected error", i)
		}
	}
}

func TestMergeSequencesAppends(t *testing.T) {
	m := &Message{
		Body: bson.D(bson.F("update", "c"), bson.F("updates", bson.Array{bson.D(bson.F("q", bson.New()))})),
		Sequences: []Sequence{{Identifier: "updates", Docs: []bson.Doc{
			bson.D(bson.F("q", bson.New())),
		}}},
	}
	m.MergeSequences()
	arr := m.Body.MustGet("updates").(bson.Array)
	if len(arr) != 2 {
		t.Fatalf("merged length %d", len(arr))
	}
}
