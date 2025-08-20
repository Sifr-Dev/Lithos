package bson

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ParseJSON parses an extended-JSON document into a Doc, preserving field
// order. Supported extensions: $oid, $date, $numberLong, $numberInt,
// $numberDouble, $regex/$options, $binary.
func ParseJSON(b []byte) (Doc, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("bson: top-level JSON value must be an object")
	}
	d, err := parseObject(dec)
	if err != nil {
		return nil, err
	}
	if err := consumeEOF(dec); err != nil {
		return nil, err
	}
	return d, nil
}

// ParseJSONArray parses a JSON array of documents.
func ParseJSONArray(b []byte) ([]Doc, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, fmt.Errorf("bson: top-level JSON value must be an array")
	}
	var out []Doc
	for dec.More() {
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		d, ok := v.(Doc)
		if !ok {
			return nil, fmt.Errorf("bson: array element is not a document")
		}
		out = append(out, d)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if err := consumeEOF(dec); err != nil {
		return nil, err
	}
	return out, nil
}

func consumeEOF(dec *json.Decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("bson: trailing JSON content")
		}
		return err
	}
	return nil
}

func parseObject(dec *json.Decoder) (Doc, error) {
	var d Doc
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, fmt.Errorf("bson: object key is not a string")
		}
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		d = append(d, Field{Key: key, Value: v})
	}
	if _, err := dec.Token(); err != nil { // closing }
		return nil, err
	}
	return d, nil
}

func parseArray(dec *json.Decoder) (Array, error) {
	var a Array
	for dec.More() {
		v, err := parseValue(dec)
		if err != nil {
			return nil, err
		}
		a = append(a, v)
	}
	if _, err := dec.Token(); err != nil { // closing ]
		return nil, err
	}
	return a, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj, err := parseObject(dec)
			if err != nil {
				return nil, err
			}
			return fromExtJSON(obj)
		case '[':
			return parseArray(dec)
		}
		return nil, fmt.Errorf("bson: unexpected delimiter %q", t)
	case string:
		return t, nil
	case json.Number:
		s := t.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return i, nil
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, err
		}
		return f, nil
	case bool, nil:
		return t, nil
	}
	return nil, fmt.Errorf("bson: unsupported JSON token %v", tok)
}

func fromExtJSON(d Doc) (any, error) {
	if len(d) == 0 {
		return d, nil
	}
	if !strings.HasPrefix(d[0].Key, "$") {
		return d, nil
	}
	switch d[0].Key {
	case "$oid":
		s, _ := d[0].Value.(string)
		return ObjectIDFromHex(s)
	case "$date":
		switch v := d[0].Value.(type) {
		case int64:
			return DateTime(v), nil
		case float64:
			return DateTime(int64(v)), nil
		case string:
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return nil, fmt.Errorf("bson: invalid $date: %w", err)
			}
			return DateTimeFromTime(t), nil
		case Doc:
			if inner, ok := v.Get("$numberLong"); ok {
				s, _ := inner.(string)
				ms, err := strconv.ParseInt(s, 10, 64)
				if err != nil {
					return nil, err
				}
				return DateTime(ms), nil
			}
		}
		return nil, fmt.Errorf("bson: invalid $date")
	case "$numberLong":
		s, _ := d[0].Value.(string)
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, err
		}
		return i, nil
	case "$numberInt":
		s, _ := d[0].Value.(string)
		i, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return nil, err
		}
		return int32(i), nil
	case "$numberDouble":
		s, _ := d[0].Value.(string)
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, err
		}
		return f, nil
	case "$regex":
		pat, _ := d[0].Value.(string)
		opts := ""
		if v, ok := d.Get("$options"); ok {
			opts, _ = v.(string)
		}
		return Regex{Pattern: pat, Options: opts}, nil
	case "$binary":
		inner, ok := d[0].Value.(Doc)
		if !ok {
			return nil, fmt.Errorf("bson: invalid $binary")
		}
		b64, _ := inner.Get("base64")
		s, _ := b64.(string)
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, err
		}
		return Binary{Data: raw}, nil
	}
	return d, nil
}

// MarshalJSON renders a Doc as extended JSON.
func (d Doc) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	if err := writeJSONDoc(&b, d); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// String returns extended JSON.
func (d Doc) String() string {
	b, err := d.MarshalJSON()
	if err != nil {
		return "<invalid bson>"
	}
	return string(b)
}

func writeJSONDoc(b *bytes.Buffer, d Doc) error {
	b.WriteByte('{')
	for i, f := range d {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(f.Key)
		b.Write(kb)
		b.WriteByte(':')
		if err := writeJSONValue(b, f.Value); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}

func writeJSONValue(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case Doc:
		return writeJSONDoc(b, x)
	case Array:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSONValue(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case string:
		j, _ := json.Marshal(x)
		b.Write(j)
	case int32, int64, int, Int32, Int64:
		fmt.Fprintf(b, "%d", x)
	case float64:
		if x == float64(int64(x)) {
			fmt.Fprintf(b, "%d", int64(x))
		} else {
			j, _ := json.Marshal(x)
			b.Write(j)
		}
	case float32:
		j, _ := json.Marshal(float64(x))
		b.Write(j)
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case nil, Null:
		b.WriteString("null")
	case ObjectID:
		fmt.Fprintf(b, `{"$oid":%q}`, x.Hex())
	case DateTime:
		fmt.Fprintf(b, `{"$date":{"$numberLong":"%d"}}`, int64(x))
	case Regex:
		fmt.Fprintf(b, `{"$regex":%q,"$options":%q}`, x.Pattern, x.Options)
	case Binary:
		fmt.Fprintf(b, `{"$binary":{"base64":%q,"subType":%q}}`, base64.StdEncoding.EncodeToString(x.Data), fmt.Sprintf("%02x", x.Subtype))
	case Timestamp:
		fmt.Fprintf(b, `{"$timestamp":{"t":%d,"i":%d}}`, x.T, x.I)
	case MinKey:
		b.WriteString(`{"$minKey":1}`)
	case MaxKey:
		b.WriteString(`{"$maxKey":1}`)
	default:
		j, err := json.Marshal(x)
		if err != nil {
			return err
		}
		b.Write(j)
	}
	return nil
}
