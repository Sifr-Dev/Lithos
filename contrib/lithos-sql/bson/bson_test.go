package bson

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestMarshalEmptyDocument(t *testing.T) {
	got, err := Marshal(Doc{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, _ := hex.DecodeString("0500000000")
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestRoundTripScalars(t *testing.T) {
	id := ObjectID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	in := D(
		F("name", "sifr"),
		F("count", int32(42)),
		F("big", int64(1)<<40),
		F("score", 2.5),
		F("ok", true),
		F("none", nil),
		F("_id", id),
	)
	raw, err := Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out, n, err := Unmarshal(raw)
	if err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n != len(raw) {
		t.Errorf("read %d bytes, want %d", n, len(raw))
	}
	if v, _ := out.Get("name"); v != "sifr" {
		t.Errorf("name = %v", v)
	}
	if v, _ := out.Get("count"); v != int32(42) {
		t.Errorf("count = %v (%T)", v, v)
	}
	if v, _ := out.Get("big"); v != int64(1)<<40 {
		t.Errorf("big = %v (%T)", v, v)
	}
	if v, _ := out.Get("score"); v != 2.5 {
		t.Errorf("score = %v", v)
	}
	if v, _ := out.Get("ok"); v != true {
		t.Errorf("ok = %v", v)
	}
	if v, ok := out.Get("none"); !ok || v != nil {
		t.Errorf("none = %v present=%v", v, ok)
	}
	if v, _ := out.Get("_id"); v != id {
		t.Errorf("_id = %v, want %v", v, id)
	}
}

func TestRoundTripNested(t *testing.T) {
	in := D(
		F("doc", D(F("inner", "x"), F("n", int32(1)))),
		F("arr", Array{"a", int32(2), D(F("k", "v"))}),
	)
	raw, err := Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	out, _, err := Unmarshal(raw)
	if err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	sub, _ := out.Get("doc")
	subDoc, ok := sub.(Doc)
	if !ok {
		t.Fatalf("doc field is %T", sub)
	}
	if v, _ := subDoc.Get("inner"); v != "x" {
		t.Errorf("inner = %v", v)
	}
	arrAny, _ := out.Get("arr")
	arr, ok := arrAny.(Array)
	if !ok || len(arr) != 3 {
		t.Fatalf("arr = %#v", arrAny)
	}
	if arr[0] != "a" || arr[1] != int32(2) {
		t.Errorf("arr values = %#v", arr)
	}
	if _, ok := arr[2].(Doc); !ok {
		t.Errorf("arr[2] is %T, want Doc", arr[2])
	}
}

func TestUnmarshalRejectsShortInput(t *testing.T) {
	if _, _, err := Unmarshal([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected an error for short input")
	}
}

func TestUnmarshalRejectsBadLength(t *testing.T) {
	bad := []byte{0xFF, 0xFF, 0x00, 0x00, 0x00}
	if _, _, err := Unmarshal(bad); err == nil {
		t.Fatal("expected an error for an out-of-range length")
	}
}

func TestUnmarshalRejectsMissingTerminator(t *testing.T) {
	raw, err := Marshal(D(F("a", int32(1))))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	raw[len(raw)-1] = 0x01
	if _, _, err := Unmarshal(raw); err == nil {
		t.Fatal("expected an error for a missing terminator")
	}
}

func TestUnmarshalRejectsUnsupportedType(t *testing.T) {
	// length 12: int32, type 0x13 (decimal128, unsupported), "a\0", 16 bytes... use a
	// minimal well-formed frame around an unsupported type instead.
	bad := []byte{
		0x0A, 0x00, 0x00, 0x00, // length 10
		0x13,                   // unsupported type
		'a', 0x00,              // key "a"
		0x00, 0x00,             // two bytes of payload
		0x00,                   // terminator
	}
	if _, _, err := Unmarshal(bad); err == nil {
		t.Fatal("expected an error for an unsupported type")
	}
}

func TestMarshalRejectsUnsupportedValue(t *testing.T) {
	if _, err := Marshal(D(F("bad", struct{}{}))); err == nil {
		t.Fatal("expected an error for an unsupported value type")
	}
}

func TestSetReplacesAndAppends(t *testing.T) {
	d := D(F("a", int32(1)))
	d = d.Set("a", int32(2))
	if len(d) != 1 {
		t.Fatalf("Set appended instead of replacing: %v", d)
	}
	if v, _ := d.Get("a"); v != int32(2) {
		t.Errorf("a = %v", v)
	}
	d = d.Set("b", "x")
	if len(d) != 2 {
		t.Errorf("Set did not append: %v", d)
	}
}

func TestObjectIDString(t *testing.T) {
	id := ObjectID{0xde, 0xad, 0xbe, 0xef}
	if got := id.String(); got[:8] != "deadbeef" {
		t.Errorf("String() = %q", got)
	}
}

func TestMatchesSpecExample(t *testing.T) {
	// The BSON specification's own example document {"hello": "world"}.
	raw, err := Marshal(D(F("hello", "world")))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, _ := hex.DecodeString("160000000268656c6c6f0006000000776f726c640000")
	if !bytes.Equal(raw, want) {
		t.Fatalf("got %x, want %x", raw, want)
	}
}
