package bson

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// Decode parses a single BSON document. Trailing bytes are rejected.
func Decode(b []byte) (Doc, error) {
	d, n, err := DecodeOne(b)
	if err != nil {
		return nil, err
	}
	if n != len(b) {
		return nil, fmt.Errorf("%w: %d trailing bytes", ErrInvalid, len(b)-n)
	}
	return d, nil
}

// DecodeOne parses one document and returns the number of bytes consumed.
func DecodeOne(b []byte) (Doc, int, error) {
	if len(b) < 5 {
		return nil, 0, fmt.Errorf("%w: document shorter than 5 bytes", ErrInvalid)
	}
	size := int(int32(binary.LittleEndian.Uint32(b[:4])))
	if size < 5 {
		return nil, 0, fmt.Errorf("%w: declared size %d", ErrInvalid, size)
	}
	if size > len(b) {
		return nil, 0, fmt.Errorf("%w: declared size %d exceeds buffer %d", ErrInvalid, size, len(b))
	}
	if b[size-1] != 0 {
		return nil, 0, fmt.Errorf("%w: missing terminator", ErrInvalid)
	}
	d := make(Doc, 0, 8)
	i := 4
	for i < size-1 {
		t := b[i]
		i++
		key, ni, err := readCString(b, i, size)
		if err != nil {
			return nil, 0, err
		}
		i = ni
		var v any
		v, i, err = decodeValue(b, i, size, t)
		if err != nil {
			return nil, 0, fmt.Errorf("field %q: %w", key, err)
		}
		d = append(d, Field{Key: key, Value: v})
	}
	if i != size-1 {
		return nil, 0, fmt.Errorf("%w: body ended at %d, expected %d", ErrInvalid, i, size-1)
	}
	return d, size, nil
}

func readCString(b []byte, i, limit int) (string, int, error) {
	j := i
	for j < limit && b[j] != 0 {
		j++
	}
	if j >= limit {
		return "", 0, fmt.Errorf("%w: unterminated cstring", ErrInvalid)
	}
	return string(b[i:j]), j + 1, nil
}

func decodeValue(b []byte, i, limit int, t byte) (any, int, error) {
	need := func(n int) error {
		if i+n > limit {
			return fmt.Errorf("%w: truncated value (need %d bytes)", ErrInvalid, n)
		}
		return nil
	}
	switch t {
	case 0x01:
		if err := need(8); err != nil {
			return nil, 0, err
		}
		return math.Float64frombits(binary.LittleEndian.Uint64(b[i:])), i + 8, nil
	case 0x02, 0x0D, 0x0E:
		if err := need(4); err != nil {
			return nil, 0, err
		}
		n := int(int32(binary.LittleEndian.Uint32(b[i:])))
		if n < 1 || i+4+n > limit {
			return nil, 0, fmt.Errorf("%w: bad string length %d", ErrInvalid, n)
		}
		s := string(b[i+4 : i+4+n-1])
		if b[i+4+n-1] != 0 {
			return nil, 0, fmt.Errorf("%w: string missing terminator", ErrInvalid)
		}
		return s, i + 4 + n, nil
	case 0x03:
		if err := need(4); err != nil {
			return nil, 0, err
		}
		s := int(int32(binary.LittleEndian.Uint32(b[i:])))
		if s < 5 || i+s > limit {
			return nil, 0, fmt.Errorf("%w: bad document length %d", ErrInvalid, s)
		}
		d, _, err := DecodeOne(b[i : i+s])
		if err != nil {
			return nil, 0, err
		}
		return d, i + s, nil
	case 0x04:
		if err := need(4); err != nil {
			return nil, 0, err
		}
		s := int(int32(binary.LittleEndian.Uint32(b[i:])))
		if s < 5 || i+s > limit {
			return nil, 0, fmt.Errorf("%w: bad array length %d", ErrInvalid, s)
		}
		d, _, err := DecodeOne(b[i : i+s])
		if err != nil {
			return nil, 0, err
		}
		arr := make(Array, len(d))
		for k := range d {
			arr[k] = d[k].Value
		}
		return arr, i + s, nil
	case 0x05:
		if err := need(5); err != nil {
			return nil, 0, err
		}
		n := int(int32(binary.LittleEndian.Uint32(b[i:])))
		if n < 0 || i+5+n > limit {
			return nil, 0, fmt.Errorf("%w: bad binary length %d", ErrInvalid, n)
		}
		sub := b[i+4]
		data := append([]byte(nil), b[i+5:i+5+n]...)
		return Binary{Subtype: sub, Data: data}, i + 5 + n, nil
	case 0x06:
		return Null{}, i, nil
	case 0x07:
		if err := need(12); err != nil {
			return nil, 0, err
		}
		var o ObjectID
		copy(o[:], b[i:i+12])
		return o, i + 12, nil
	case 0x08:
		if err := need(1); err != nil {
			return nil, 0, err
		}
		return b[i] != 0, i + 1, nil
	case 0x09:
		if err := need(8); err != nil {
			return nil, 0, err
		}
		ms := int64(binary.LittleEndian.Uint64(b[i:]))
		return DateTime(ms), i + 8, nil
	case 0x0A:
		return Null{}, i, nil
	case 0x0B:
		pat, ni, err := readCString(b, i, limit)
		if err != nil {
			return nil, 0, err
		}
		opt, ni2, err := readCString(b, ni, limit)
		if err != nil {
			return nil, 0, err
		}
		return Regex{Pattern: pat, Options: opt}, ni2, nil
	case 0x10:
		if err := need(4); err != nil {
			return nil, 0, err
		}
		return int32(binary.LittleEndian.Uint32(b[i:])), i + 4, nil
	case 0x11:
		if err := need(8); err != nil {
			return nil, 0, err
		}
		inc := binary.LittleEndian.Uint32(b[i:])
		ts := binary.LittleEndian.Uint32(b[i+4:])
		return Timestamp{T: ts, I: inc}, i + 8, nil
	case 0x12:
		if err := need(8); err != nil {
			return nil, 0, err
		}
		return int64(binary.LittleEndian.Uint64(b[i:])), i + 8, nil
	case 0x13:
		if err := need(16); err != nil {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("%w: decimal128", ErrUnsupported)
	case 0xFF:
		return MinKey{}, i, nil
	case 0x7F:
		return MaxKey{}, i, nil
	default:
		return nil, 0, fmt.Errorf("%w: type 0x%02x", ErrUnsupported, t)
	}
}

// DateTimeFromTime converts a time.Time to BSON DateTime.
func DateTimeFromTime(t time.Time) DateTime { return DateTime(t.UnixMilli()) }

// Time converts a BSON DateTime to time.Time.
func (d DateTime) Time() time.Time { return time.UnixMilli(int64(d)) }
