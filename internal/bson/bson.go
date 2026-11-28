// Package bson implements the subset of BSON needed by Lithos: encoding,
// decoding, ordered documents, values, comparison and object ids.
package bson

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Field is a single key/value pair in a document.
type Field struct {
	Key   string
	Value any
}

// Doc is an ordered BSON document. Document order is preserved end to end.
type Doc []Field

// Array is a BSON array.
type Array []any

// ObjectID is the 12-byte MongoDB-compatible object id.
type ObjectID [12]byte

// Regex is a BSON regular expression.
type Regex struct {
	Pattern string
	Options string
}

// Binary is BSON binary data with a subtype.
type Binary struct {
	Subtype byte
	Data    []byte
}

// Timestamp is the BSON internal timestamp type.
type Timestamp struct {
	T uint32
	I uint32
}

// DateTime is milliseconds since the Unix epoch.
type DateTime int64

// Null is the BSON null value.
type Null struct{}

// Int32 and Int64 are explicit BSON integer values. Plain Go ints are encoded
// as int32 when they fit and int64 otherwise.
type Int32 int32
type Int64 int64

// MinKey and MaxKey are the BSON comparison sentinels.
type MinKey struct{}
type MaxKey struct{}

// F builds a Field.
func F(k string, v any) Field { return Field{Key: k, Value: v} }

// D builds a Doc from fields.
func D(fields ...Field) Doc { return Doc(fields) }

// New returns an empty document.
func New() Doc { return Doc{} }

// Get returns the value for k.
func (d Doc) Get(k string) (any, bool) {
	for i := range d {
		if d[i].Key == k {
			return d[i].Value, true
		}
	}
	return nil, false
}

// Has reports whether k exists.
func (d Doc) Has(k string) bool {
	_, ok := d.Get(k)
	return ok
}

// MustGet returns the value for k or panics. It is used for invariants such as
// documents that are known to carry an _id.
func (d Doc) MustGet(k string) any {
	v, ok := d.Get(k)
	if !ok {
		panic("bson: missing required field " + k)
	}
	return v
}

// Set sets k to v, replacing in place or appending.
func (d Doc) Set(k string, v any) Doc {
	for i := range d {
		if d[i].Key == k {
			d[i].Value = v
			return d
		}
	}
	return append(d, Field{Key: k, Value: v})
}

// Delete removes k.
func (d Doc) Delete(k string) Doc {
	for i := range d {
		if d[i].Key == k {
			return append(d[:i], d[i+1:]...)
		}
	}
	return d
}

// Keys returns the document's keys in order.
func (d Doc) Keys() []string {
	out := make([]string, len(d))
	for i := range d {
		out[i] = d[i].Key
	}
	return out
}

// Copy returns a deep copy.
func (d Doc) Copy() Doc {
	out := make(Doc, len(d))
	for i := range d {
		out[i] = Field{Key: d[i].Key, Value: CopyValue(d[i].Value)}
	}
	return out
}

// CopyValue deep-copies a BSON value.
func CopyValue(v any) any {
	switch x := v.(type) {
	case Doc:
		return x.Copy()
	case Array:
		out := make(Array, len(x))
		for i := range x {
			out[i] = CopyValue(x[i])
		}
		return out
	case Binary:
		return Binary{Subtype: x.Subtype, Data: append([]byte(nil), x.Data...)}
	case []byte:
		return append([]byte(nil), x...)
	default:
		return v
	}
}

// Lookup resolves a dotted path. It returns the value and whether the path
// existed. Arrays may be indexed with a numeric path component.
func Lookup(d Doc, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = d
	for _, p := range parts {
		switch x := cur.(type) {
		case Doc:
			v, ok := x.Get(p)
			if !ok {
				return nil, false
			}
			cur = v
		case *Doc:
			v, ok := x.Get(p)
			if !ok {
				return nil, false
			}
			cur = v
		case Array:
			idx, err := strconv.Atoi(p)
			if err != nil || idx < 0 || idx >= len(x) {
				return nil, false
			}
			cur = x[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// LookupAll resolves a path and expands a terminal array into its elements.
func LookupAll(d Doc, path string) []any {
	v, ok := Lookup(d, path)
	if !ok {
		return nil
	}
	if a, isArr := v.(Array); isArr {
		return []any(a)
	}
	return []any{v}
}

// SetPath sets a dotted path, creating intermediate documents.
func SetPath(d Doc, path string, v any) Doc {
	parts := strings.Split(path, ".")
	if len(parts) == 1 {
		return d.Set(path, v)
	}
	head, ok := d.Get(parts[0])
	var sub Doc
	if ok {
		if x, isDoc := head.(Doc); isDoc {
			sub = x
		} else {
			sub = New()
		}
	} else {
		sub = New()
	}
	sub = SetPath(sub, strings.Join(parts[1:], "."), v)
	return d.Set(parts[0], sub)
}

// DeletePath removes a dotted path.
func DeletePath(d Doc, path string) (Doc, bool) {
	parts := strings.Split(path, ".")
	if len(parts) == 1 {
		for i := range d {
			if d[i].Key == parts[0] {
				return append(d[:i], d[i+1:]...), true
			}
		}
		return d, false
	}
	head, ok := d.Get(parts[0])
	if !ok {
		return d, false
	}
	sub, isDoc := head.(Doc)
	if !isDoc {
		return d, false
	}
	newSub, removed := DeletePath(sub, strings.Join(parts[1:], "."))
	if !removed {
		return d, false
	}
	return d.Set(parts[0], newSub), true
}

// IsOperatorDoc reports whether v is a document whose first key starts with $.
func IsOperatorDoc(v any) bool {
	d, ok := v.(Doc)
	return ok && len(d) > 0 && strings.HasPrefix(d[0].Key, "$")
}

// TypeRank orders BSON types for comparison (MongoDB order).
func TypeRank(v any) int {
	switch v.(type) {
	case MinKey:
		return -1
	case nil, Null:
		return 1
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, Int32, Int64:
		return 2
	case string:
		return 3
	case Doc:
		return 4
	case Array:
		return 5
	case Binary:
		return 6
	case ObjectID:
		return 7
	case bool:
		return 8
	case DateTime, time.Time:
		return 9
	case Timestamp:
		return 10
	case Regex:
		return 11
	case MaxKey:
		return 12
	default:
		return 13
	}
}

// Number converts numeric values to float64 and reports success. Large int64
// values lose precision; Compare handles integer pairs exactly.
func Number(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	case Int32:
		return float64(x), true
	case Int64:
		return float64(x), true
	default:
		return 0, false
	}
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		return int64(x), true
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		return int64(x), true
	case Int32:
		return int64(x), true
	case Int64:
		return int64(x), true
	default:
		return 0, false
	}
}

// Compare orders two BSON values using MongoDB's type ordering.
func Compare(a, b any) int {
	ra, rb := TypeRank(a), TypeRank(b)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	switch ra {
	case -1, 1, 12:
		return 0
	case 2:
		ia, aok := asInt64(a)
		ib, bok := asInt64(b)
		if aok && bok {
			if ia < ib {
				return -1
			}
			if ia > ib {
				return 1
			}
			return 0
		}
		fa, _ := Number(a)
		fb, _ := Number(b)
		if fa < fb {
			return -1
		}
		if fa > fb {
			return 1
		}
		return 0
	case 3:
		return strings.Compare(a.(string), b.(string))
	case 4:
		return compareDocs(a.(Doc), b.(Doc))
	case 5:
		aa, ba := a.(Array), b.(Array)
		for i := 0; i < len(aa) && i < len(ba); i++ {
			if c := Compare(aa[i], ba[i]); c != 0 {
				return c
			}
		}
		return cmpInt(len(aa), len(ba))
	case 6:
		ab, bb := a.(Binary), b.(Binary)
		if c := strings.Compare(string(ab.Data), string(bb.Data)); c != 0 {
			return c
		}
		return cmpInt(int(ab.Subtype), int(bb.Subtype))
	case 7:
		ao, bo := a.(ObjectID), b.(ObjectID)
		return strings.Compare(string(ao[:]), string(bo[:]))
	case 8:
		ab, bb := a.(bool), b.(bool)
		if ab == bb {
			return 0
		}
		if !ab {
			return -1
		}
		return 1
	case 9:
		return cmpInt64(dateMillis(a), dateMillis(b))
	case 10:
		at, bt := a.(Timestamp), b.(Timestamp)
		if at.T != bt.T {
			return cmpInt64(int64(at.T), int64(bt.T))
		}
		return cmpInt64(int64(at.I), int64(bt.I))
	case 11:
		ar, br := a.(Regex), b.(Regex)
		if c := strings.Compare(ar.Pattern, br.Pattern); c != 0 {
			return c
		}
		return strings.Compare(ar.Options, br.Options)
	}
	return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
}

func dateMillis(v any) int64 {
	switch x := v.(type) {
	case DateTime:
		return int64(x)
	case time.Time:
		return x.UnixMilli()
	}
	return 0
}

func compareDocs(a, b Doc) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := strings.Compare(a[i].Key, b[i].Key); c != 0 {
			return c
		}
		if c := Compare(a[i].Value, b[i].Value); c != 0 {
			return c
		}
	}
	return cmpInt(len(a), len(b))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func cmpInt64(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// Equal reports value equality using Compare.
func Equal(a, b any) bool { return Compare(a, b) == 0 }

// KeyString returns a deterministic map key for a BSON value. Numeric values
// are normalized so 1, int64(1) and 1.0 share a key.
func KeyString(v any) string {
	var b strings.Builder
	appendKey(&b, v)
	return b.String()
}

func appendKey(b *strings.Builder, v any) {
	rank := TypeRank(v)
	b.WriteByte(byte(rank))
	switch rank {
	case 1:
		return
	case 2:
		if i, ok := asInt64(v); ok {
			b.WriteString("i")
			var buf [8]byte
			binary.BigEndian.PutUint64(buf[:], uint64(i))
			b.Write(buf[:])
			return
		}
		f, _ := Number(v)
		// Integral floats inside int64 range share keys with integers so that
		// 1 and 1.0 are the same document id / group key.
		if f == math.Trunc(f) && f >= -9223372036854775808.0 && f < 9223372036854775808.0 {
			b.WriteString("i")
			var buf [8]byte
			binary.BigEndian.PutUint64(buf[:], uint64(int64(f)))
			b.Write(buf[:])
			return
		}
		b.WriteString("f")
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], math.Float64bits(f))
		b.Write(buf[:])
	case 3:
		s := v.(string)
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	case 4:
		d := v.(Doc)
		for _, f := range d {
			b.WriteString(strconv.Itoa(len(f.Key)))
			b.WriteByte(':')
			b.WriteString(f.Key)
			appendKey(b, f.Value)
		}
	case 5:
		a := v.(Array)
		for _, e := range a {
			appendKey(b, e)
		}
	case 6:
		bin := v.(Binary)
		b.WriteByte(bin.Subtype)
		b.WriteString(string(bin.Data))
	case 7:
		o := v.(ObjectID)
		b.Write(o[:])
	case 8:
		if v.(bool) {
			b.WriteByte(1)
		} else {
			b.WriteByte(0)
		}
	case 9:
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], uint64(dateMillis(v)))
		b.Write(buf[:])
	case 10:
		t := v.(Timestamp)
		var buf [8]byte
		binary.BigEndian.PutUint32(buf[0:], t.T)
		binary.BigEndian.PutUint32(buf[4:], t.I)
		b.Write(buf[:])
	case 11:
		r := v.(Regex)
		b.WriteString(r.Pattern)
		b.WriteByte(0)
		b.WriteString(r.Options)
	default:
		b.WriteString(fmt.Sprint(v))
	}
}

// SortValues sorts values in place using BSON order.
func SortValues(vals []any) {
	sort.SliceStable(vals, func(i, j int) bool { return Compare(vals[i], vals[j]) < 0 })
}

var (
	oidCounter  uint32
	oidProcess  [5]byte
	oidInitOnce atomic.Bool
)

// NewObjectID returns a new 12-byte object id: 4-byte timestamp, 5-byte
// process-unique value, 3-byte counter.
func NewObjectID() ObjectID {
	if !oidInitOnce.Load() {
		initOID()
	}
	var o ObjectID
	binary.BigEndian.PutUint32(o[0:4], uint32(time.Now().Unix()))
	copy(o[4:9], oidProcess[:])
	c := atomic.AddUint32(&oidCounter, 1)
	o[9] = byte(c >> 16)
	o[10] = byte(c >> 8)
	o[11] = byte(c)
	return o
}

func initOID() {
	// Benign race: worst case two goroutines compute different random values
	// and one wins; both are valid.
	var seed [5]byte
	for i := range seed {
		seed[i] = byte(time.Now().UnixNano() >> (i * 8))
	}
	seed[0] ^= byte(atomic.AddUint32(&oidCounter, 1))
	copy(oidProcess[:], seed[:])
	oidInitOnce.Store(true)
}

// Hex returns the 24-character hex form.
func (o ObjectID) Hex() string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 24)
	for i, b := range o {
		out[i*2] = hexdigits[b>>4]
		out[i*2+1] = hexdigits[b&0xf]
	}
	return string(out)
}

// String implements fmt.Stringer.
func (o ObjectID) String() string { return "ObjectId(" + o.Hex() + ")" }

// ObjectIDFromHex parses a 24-character hex object id.
func ObjectIDFromHex(s string) (ObjectID, error) {
	var o ObjectID
	if len(s) != 24 {
		return o, fmt.Errorf("objectid: expected 24 hex characters, got %d", len(s))
	}
	for i := 0; i < 12; i++ {
		hi, err := hexNibble(s[i*2])
		if err != nil {
			return o, err
		}
		lo, err := hexNibble(s[i*2+1])
		if err != nil {
			return o, err
		}
		o[i] = hi<<4 | lo
	}
	return o, nil
}

func hexNibble(c byte) (byte, error) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', nil
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, nil
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, nil
	}
	return 0, fmt.Errorf("objectid: invalid hex character %q", c)
}

// Timestamp returns the object id creation time.
func (o ObjectID) Timestamp() time.Time {
	return time.Unix(int64(binary.BigEndian.Uint32(o[0:4])), 0)
}

// ErrInvalid is returned for malformed BSON.
var ErrInvalid = errors.New("bson: invalid document")

// ErrUnsupported is returned for BSON types Lithos does not implement.
var ErrUnsupported = errors.New("bson: unsupported type")
