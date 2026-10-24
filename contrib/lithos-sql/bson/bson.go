// Package bson implements the subset of BSON that lithos-sql needs to talk to
// a Lithos server: double, string, embedded document, array, boolean, null,
// int32, int64, and the 12-byte object id. Anything else is rejected with an
// explicit error rather than silently skipped, so a protocol change shows up
// as a failure instead of a wrong value.
package bson

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// Type codes from the BSON specification.
const (
	TypeDouble   byte = 0x01
	TypeString   byte = 0x02
	TypeDocument byte = 0x03
	TypeArray    byte = 0x04
	TypeBinary   byte = 0x05
	TypeObjectID byte = 0x07
	TypeBool     byte = 0x08
	TypeDateTime byte = 0x09
	TypeNull     byte = 0x0A
	TypeInt32    byte = 0x10
	TypeInt64    byte = 0x12
)

// ObjectID is the 12-byte identifier Lithos assigns to _id.
type ObjectID [12]byte

func (o ObjectID) String() string {
	const hex = "0123456789abcdef"
	out := make([]byte, 24)
	for i, b := range o {
		out[i*2] = hex[b>>4]
		out[i*2+1] = hex[b&0x0F]
	}
	return string(out)
}

// Field is one key/value pair. Documents keep insertion order.
type Field struct {
	Key   string
	Value any
}

// Doc is an ordered document.
type Doc []Field

// F builds a field.
func F(key string, value any) Field { return Field{Key: key, Value: value} }

// D builds a document from fields.
func D(fields ...Field) Doc { return Doc(fields) }

// Get returns the value for a key.
func (d Doc) Get(key string) (any, bool) {
	for _, f := range d {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// Set returns a copy of the document with the key set, replacing an existing
// field in place and appending otherwise.
func (d Doc) Set(key string, value any) Doc {
	out := make(Doc, len(d))
	copy(out, d)
	for i := range out {
		if out[i].Key == key {
			out[i].Value = value
			return out
		}
	}
	return append(out, F(key, value))
}

// Array is a BSON array, which encodes as a document with numeric keys.
type Array []any

// Marshal encodes a document.
func Marshal(d Doc) ([]byte, error) {
	body := make([]byte, 0, 64)
	for _, f := range d {
		enc, err := encodeField(f.Key, f.Value)
		if err != nil {
			return nil, err
		}
		body = append(body, enc...)
	}
	total := 4 + len(body) + 1
	out := make([]byte, 4, total)
	binary.LittleEndian.PutUint32(out, uint32(total))
	out = append(out, body...)
	out = append(out, 0x00)
	return out, nil
}

func encodeField(key string, value any) ([]byte, error) {
	if key == "" {
		return nil, fmt.Errorf("bson: empty field key")
	}
	head := func(t byte) []byte {
		b := []byte{t}
		b = append(b, key...)
		return append(b, 0x00)
	}
	switch v := value.(type) {
	case float64:
		b := head(TypeDouble)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
		return append(b, buf[:]...), nil
	case string:
		b := head(TypeString)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(len(v)+1))
		b = append(b, buf[:]...)
		b = append(b, v...)
		return append(b, 0x00), nil
	case Doc:
		sub, err := Marshal(v)
		if err != nil {
			return nil, err
		}
		return append(head(TypeDocument), sub...), nil
	case Array:
		asDoc := make(Doc, len(v))
		for i, item := range v {
			asDoc[i] = F(fmt.Sprintf("%d", i), item)
		}
		sub, err := Marshal(asDoc)
		if err != nil {
			return nil, err
		}
		return append(head(TypeArray), sub...), nil
	case bool:
		b := head(TypeBool)
		if v {
			return append(b, 1), nil
		}
		return append(b, 0), nil
	case nil:
		return head(TypeNull), nil
	case int:
		b := head(TypeInt32)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(int32(v)))
		return append(b, buf[:]...), nil
	case int32:
		b := head(TypeInt32)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(v))
		return append(b, buf[:]...), nil
	case int64:
		b := head(TypeInt64)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], uint64(v))
		return append(b, buf[:]...), nil
	case ObjectID:
		return append(head(TypeObjectID), v[:]...), nil
	}
	return nil, fmt.Errorf("bson: cannot encode value of type %T for key %q", value, key)
}

// Unmarshal decodes one document and returns it with the number of bytes read.
func Unmarshal(data []byte) (Doc, int, error) {
	if len(data) < 5 {
		return nil, 0, fmt.Errorf("bson: need at least 5 bytes, have %d", len(data))
	}
	total := int(int32(binary.LittleEndian.Uint32(data[:4])))
	if total < 5 || total > len(data) {
		return nil, 0, fmt.Errorf("bson: document length %d is out of range for %d bytes", total, len(data))
	}
	if data[total-1] != 0x00 {
		return nil, 0, fmt.Errorf("bson: document is not null terminated")
	}
	doc, err := decodeDoc(data[:total])
	if err != nil {
		return nil, 0, err
	}
	return doc, total, nil
}

func decodeDoc(buf []byte) (Doc, error) {
	pos := 4
	end := len(buf) - 1 // the final null byte
	doc := Doc{}
	for pos < end {
		t := buf[pos]
		pos++
		keyStart := pos
		for pos < end && buf[pos] != 0x00 {
			pos++
		}
		if pos >= end {
			return nil, fmt.Errorf("bson: unterminated field name at offset %d", keyStart)
		}
		key := string(buf[keyStart:pos])
		pos++ // the null terminator
		value, next, err := decodeValue(t, buf, pos, end)
		if err != nil {
			return nil, fmt.Errorf("bson: field %q: %w", key, err)
		}
		doc = append(doc, F(key, value))
		pos = next
	}
	if pos != end {
		return nil, fmt.Errorf("bson: document ended at %d but the length says %d", pos, end)
	}
	return doc, nil
}

func decodeValue(t byte, buf []byte, pos, end int) (any, int, error) {
	switch t {
	case TypeDouble:
		if pos+8 > end {
			return nil, 0, fmt.Errorf("truncated double")
		}
		bits := binary.LittleEndian.Uint64(buf[pos : pos+8])
		return math.Float64frombits(bits), pos + 8, nil
	case TypeString:
		if pos+4 > end {
			return nil, 0, fmt.Errorf("truncated string length")
		}
		n := int(int32(binary.LittleEndian.Uint32(buf[pos : pos+4])))
		if n < 1 || pos+4+n > end+1 {
			return nil, 0, fmt.Errorf("string length %d out of range", n)
		}
		s := string(buf[pos+4 : pos+4+n-1])
		return s, pos + 4 + n, nil
	case TypeDocument, TypeArray:
		if pos+4 > end {
			return nil, 0, fmt.Errorf("truncated embedded document")
		}
		n := int(int32(binary.LittleEndian.Uint32(buf[pos : pos+4])))
		if n < 5 || pos+n > end+1 {
			return nil, 0, fmt.Errorf("embedded document length %d out of range", n)
		}
		sub, err := decodeDoc(buf[pos : pos+n])
		if err != nil {
			return nil, 0, err
		}
		if t == TypeDocument {
			return sub, pos + n, nil
		}
		arr := make(Array, 0, len(sub))
		keys := make([]string, 0, len(sub))
		byKey := make(map[string]any, len(sub))
		for _, f := range sub {
			keys = append(keys, f.Key)
			byKey[f.Key] = f.Value
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		for _, k := range keys {
			arr = append(arr, byKey[k])
		}
		return arr, pos + n, nil
	case TypeBinary:
		if pos+5 > end {
			return nil, 0, fmt.Errorf("truncated binary")
		}
		n := int(int32(binary.LittleEndian.Uint32(buf[pos : pos+4])))
		if n < 0 || pos+5+n > end+1 {
			return nil, 0, fmt.Errorf("binary length %d out of range", n)
		}
		return append([]byte(nil), buf[pos+5:pos+5+n]...), pos + 5 + n, nil
	case TypeObjectID:
		if pos+12 > end {
			return nil, 0, fmt.Errorf("truncated object id")
		}
		var id ObjectID
		copy(id[:], buf[pos:pos+12])
		return id, pos + 12, nil
	case TypeBool:
		if pos+1 > end {
			return nil, 0, fmt.Errorf("truncated boolean")
		}
		return buf[pos] != 0, pos + 1, nil
	case TypeDateTime:
		if pos+8 > end {
			return nil, 0, fmt.Errorf("truncated datetime")
		}
		return int64(binary.LittleEndian.Uint64(buf[pos : pos+8])), pos + 8, nil
	case TypeNull:
		return nil, pos, nil
	case TypeInt32:
		if pos+4 > end {
			return nil, 0, fmt.Errorf("truncated int32")
		}
		return int32(binary.LittleEndian.Uint32(buf[pos : pos+4])), pos + 4, nil
	case TypeInt64:
		if pos+8 > end {
			return nil, 0, fmt.Errorf("truncated int64")
		}
		return int64(binary.LittleEndian.Uint64(buf[pos : pos+8])), pos + 8, nil
	}
	return nil, 0, fmt.Errorf("unsupported BSON type 0x%02x", t)
}
