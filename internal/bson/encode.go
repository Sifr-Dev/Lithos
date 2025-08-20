package bson

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
)

// Encode serializes a document.
func Encode(d Doc) ([]byte, error) {
	out := make([]byte, 0, 128)
	return AppendEncode(out, d)
}

// AppendEncode appends the BSON encoding of d to dst.
func AppendEncode(dst []byte, d Doc) ([]byte, error) {
	start := len(dst)
	dst = append(dst, 0, 0, 0, 0)
	var err error
	for _, f := range d {
		if strings.IndexByte(f.Key, 0) >= 0 {
			return nil, fmt.Errorf("%w: field name contains NUL", ErrInvalid)
		}
		dst, err = appendValue(dst, f.Key, f.Value)
		if err != nil {
			return nil, err
		}
	}
	dst = append(dst, 0)
	binary.LittleEndian.PutUint32(dst[start:start+4], uint32(len(dst)-start))
	return dst, nil
}

func appendValue(dst []byte, key string, v any) ([]byte, error) {
	switch x := v.(type) {
	case float64:
		dst = appendTypeKey(dst, 0x01, key)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(x))
		dst = append(dst, buf[:]...)
	case float32:
		dst = appendTypeKey(dst, 0x01, key)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(float64(x)))
		dst = append(dst, buf[:]...)
	case string:
		dst = appendTypeKey(dst, 0x02, key)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(len(x)+1))
		dst = append(dst, buf[:]...)
		dst = append(dst, x...)
		dst = append(dst, 0)
	case Doc:
		dst = appendTypeKey(dst, 0x03, key)
		var err error
		dst, err = AppendEncode(dst, x)
		if err != nil {
			return nil, err
		}
	case Array:
		dst = appendTypeKey(dst, 0x04, key)
		ad := make(Doc, len(x))
		for i := range x {
			ad[i] = Field{Key: fmt.Sprint(i), Value: x[i]}
		}
		var err error
		dst, err = AppendEncode(dst, ad)
		if err != nil {
			return nil, err
		}
	case Binary:
		dst = appendTypeKey(dst, 0x05, key)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(len(x.Data)))
		dst = append(dst, buf[:]...)
		dst = append(dst, x.Subtype)
		dst = append(dst, x.Data...)
	case []byte:
		return appendValue(dst, key, Binary{Subtype: 0, Data: x})
	case ObjectID:
		dst = appendTypeKey(dst, 0x07, key)
		dst = append(dst, x[:]...)
	case bool:
		dst = appendTypeKey(dst, 0x08, key)
		if x {
			dst = append(dst, 1)
		} else {
			dst = append(dst, 0)
		}
	case DateTime:
		dst = appendTypeKey(dst, 0x09, key)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], uint64(int64(x)))
		dst = append(dst, buf[:]...)
	case time.Time:
		dst = appendTypeKey(dst, 0x09, key)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], uint64(x.UnixMilli()))
		dst = append(dst, buf[:]...)
	case nil, Null:
		dst = appendTypeKey(dst, 0x0A, key)
	case Regex:
		dst = appendTypeKey(dst, 0x0B, key)
		dst = append(dst, x.Pattern...)
		dst = append(dst, 0)
		dst = append(dst, x.Options...)
		dst = append(dst, 0)
	case int:
		if x >= math.MinInt32 && x <= math.MaxInt32 {
			return appendValue(dst, key, int32(x))
		}
		return appendValue(dst, key, int64(x))
	case int8:
		return appendValue(dst, key, int32(x))
	case int16:
		return appendValue(dst, key, int32(x))
	case int32:
		dst = appendTypeKey(dst, 0x10, key)
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(x))
		dst = append(dst, buf[:]...)
	case Int32:
		return appendValue(dst, key, int32(x))
	case int64:
		dst = appendTypeKey(dst, 0x12, key)
		var buf [8]byte
		binary.LittleEndian.PutUint64(buf[:], uint64(x))
		dst = append(dst, buf[:]...)
	case Int64:
		return appendValue(dst, key, int64(x))
	case uint:
		if x > math.MaxInt64 {
			return nil, fmt.Errorf("%w: uint %d overflows int64", ErrUnsupported, x)
		}
		return appendValue(dst, key, int64(x))
	case uint8:
		return appendValue(dst, key, int32(x))
	case uint16:
		return appendValue(dst, key, int32(x))
	case uint32:
		return appendValue(dst, key, int64(x))
	case uint64:
		if x > math.MaxInt64 {
			return nil, fmt.Errorf("%w: uint64 %d overflows int64", ErrUnsupported, x)
		}
		return appendValue(dst, key, int64(x))
	case Timestamp:
		dst = appendTypeKey(dst, 0x11, key)
		var buf [8]byte
		binary.LittleEndian.PutUint32(buf[0:], x.I)
		binary.LittleEndian.PutUint32(buf[4:], x.T)
		dst = append(dst, buf[:]...)
	case MinKey:
		dst = appendTypeKey(dst, 0xFF, key)
	case MaxKey:
		dst = appendTypeKey(dst, 0x7F, key)
	default:
		return nil, fmt.Errorf("%w: %T", ErrUnsupported, v)
	}
	return dst, nil
}

func appendTypeKey(dst []byte, t byte, key string) []byte {
	dst = append(dst, t)
	dst = append(dst, key...)
	return append(dst, 0)
}

// Size returns the encoded size of d.
func Size(d Doc) (int, error) {
	b, err := Encode(d)
	if err != nil {
		return 0, err
	}
	return len(b), nil
}
