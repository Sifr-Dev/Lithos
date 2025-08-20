package bson

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	oid := NewObjectID()
	d := D(
		F("_id", oid),
		F("name", "lithos"),
		F("n", 42),
		F("big", int64(1)<<40),
		F("pi", 3.14159),
		F("ok", true),
		F("nothing", nil),
		F("when", DateTime(1700000000123)),
		F("tags", Array{"a", "b", int32(3)}),
		F("nested", D(F("x", 1), F("y", D(F("z", "deep"))))),
		F("bin", Binary{Subtype: 4, Data: []byte{1, 2, 3}}),
		F("regex", Regex{Pattern: "^ab", Options: "i"}),
		F("ts", Timestamp{T: 7, I: 9}),
	)
	b, err := Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(d) {
		t.Fatalf("field count: got %d want %d", len(got), len(d))
	}
	for i := range d {
		if got[i].Key != d[i].Key {
			t.Fatalf("field %d key: got %q want %q", i, got[i].Key, d[i].Key)
		}
		if c := Compare(got[i].Value, d[i].Value); c != 0 {
			t.Fatalf("field %q: got %#v want %#v", d[i].Key, got[i].Value, d[i].Value)
		}
	}
	// Re-encoding must be stable.
	b2, err := Encode(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, b2) {
		t.Fatal("re-encoded bytes differ")
	}
}

func TestDecodeTruncated(t *testing.T) {
	d := D(F("a", "value"), F("b", int32(5)))
	b, _ := Encode(d)
	for i := 0; i < len(b); i++ {
		if _, err := Decode(b[:i]); err == nil {
			t.Fatalf("expected error decoding %d-byte prefix", i)
		}
	}
	if _, err := Decode(append(b, 0)); err == nil {
		t.Fatal("expected error on trailing byte")
	}
	bad := append([]byte(nil), b...)
	bad[4] = 0x99 // invalid element type
	if _, err := Decode(bad); err == nil {
		t.Fatal("expected error on bad element type")
	}
}

func TestCompareOrdering(t *testing.T) {
	ordered := []any{
		MinKey{}, nil, int32(-5), int64(3), 3.5, "a", "b",
		D(F("a", 1)), D(F("a", 2)), Array{1}, Array{1, 2},
		Binary{Data: []byte{1}}, NewObjectID(), false, true,
		DateTime(1), Timestamp{T: 1}, Regex{Pattern: "a"}, MaxKey{},
	}
	for i := 0; i < len(ordered)-1; i++ {
		if Compare(ordered[i], ordered[i+1]) >= 0 {
			t.Fatalf("expected %#v < %#v", ordered[i], ordered[i+1])
		}
	}
	if Compare(int32(5), int64(5)) != 0 || Compare(5.0, int64(5)) != 0 {
		t.Fatal("numeric equality across representations failed")
	}
}

func TestObjectID(t *testing.T) {
	a := NewObjectID()
	b := NewObjectID()
	if a == b {
		t.Fatal("object ids must be unique")
	}
	hex := a.Hex()
	if len(hex) != 24 {
		t.Fatalf("hex length %d", len(hex))
	}
	back, err := ObjectIDFromHex(hex)
	if err != nil || back != a {
		t.Fatalf("hex roundtrip failed: %v", err)
	}
	if _, err := ObjectIDFromHex("zz"); err == nil {
		t.Fatal("expected invalid hex error")
	}
	if time.Since(a.Timestamp()) > time.Minute {
		t.Fatalf("object id timestamp looks wrong: %v", a.Timestamp())
	}
}

func TestKeyStringNumericNormalization(t *testing.T) {
	if KeyString(1) != KeyString(int64(1)) || KeyString(1) != KeyString(1.0) {
		t.Fatal("numeric keys should normalize")
	}
	if KeyString("1") == KeyString(1) {
		t.Fatal("string and number keys must differ")
	}
}

func TestJSONRoundTrip(t *testing.T) {
	oid := NewObjectID()
	src := `{"_id":{"$oid":"` + oid.Hex() + `"},"n":{"$numberLong":"9007199254740993"},"tags":["a",1],"when":{"$date":{"$numberLong":"1700000000000"}}}`
	d, err := ParseJSON([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := d.Get("_id")
	if !ok || got.(ObjectID) != oid {
		t.Fatalf("oid mismatch: %#v", got)
	}
	n, _ := d.Get("n")
	if n.(int64) != 9007199254740993 {
		t.Fatalf("big int mismatch: %#v", n)
	}
	out, err := d.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	d2, err := ParseJSON(out)
	if err != nil {
		t.Fatalf("reparse %s: %v", out, err)
	}
	if c := Compare(d[0].Value, d2[0].Value); c != 0 {
		t.Fatalf("oid reparse mismatch: %s", out)
	}
}

func TestSetDeletePath(t *testing.T) {
	d := D(F("a", D(F("b", 1))))
	d = SetPath(d, "a.c", "x")
	v, ok := Lookup(d, "a.c")
	if !ok || v != "x" {
		t.Fatalf("set path failed: %#v", v)
	}
	d, removed := DeletePath(d, "a.b")
	if !removed {
		t.Fatal("delete path should report removal")
	}
	if _, ok := Lookup(d, "a.b"); ok {
		t.Fatal("field still present")
	}
}

func TestDocSizeHeader(t *testing.T) {
	d := D(F("hello", "world"))
	b, _ := Encode(d)
	if int(binary.LittleEndian.Uint32(b)) != len(b) {
		t.Fatal("length prefix mismatch")
	}
}

func BenchmarkEncode(b *testing.B) {
	d := D(F("_id", NewObjectID()), F("name", "document"), F("n", 12), F("tags", Array{"a", "b"}))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Encode(d); err != nil {
			b.Fatal(err)
		}
	}
}
