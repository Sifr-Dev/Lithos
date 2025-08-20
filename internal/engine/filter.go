package engine

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

// Matches evaluates a query filter against a document.
func Matches(filter bson.Doc, doc bson.Doc) (bool, error) {
	for _, f := range filter {
		switch f.Key {
		case "$and":
			subs, ok := f.Value.(bson.Array)
			if !ok {
				return false, Errf(CodeBadValue, "$and expects an array")
			}
			for _, s := range subs {
				sd, ok := s.(bson.Doc)
				if !ok {
					return false, Errf(CodeBadValue, "$and elements must be documents")
				}
				ok, err := Matches(sd, doc)
				if err != nil {
					return false, err
				}
				if !ok {
					return false, nil
				}
			}
		case "$or":
			subs, ok := f.Value.(bson.Array)
			if !ok {
				return false, Errf(CodeBadValue, "$or expects an array")
			}
			any := false
			for _, s := range subs {
				sd, ok := s.(bson.Doc)
				if !ok {
					return false, Errf(CodeBadValue, "$or elements must be documents")
				}
				ok, err := Matches(sd, doc)
				if err != nil {
					return false, err
				}
				if ok {
					any = true
					break
				}
			}
			if !any {
				return false, nil
			}
		case "$nor":
			subs, ok := f.Value.(bson.Array)
			if !ok {
				return false, Errf(CodeBadValue, "$nor expects an array")
			}
			for _, s := range subs {
				sd, ok := s.(bson.Doc)
				if !ok {
					return false, Errf(CodeBadValue, "$nor elements must be documents")
				}
				ok, err := Matches(sd, doc)
				if err != nil {
					return false, err
				}
				if ok {
					return false, nil
				}
			}
		case "$comment":
			// accepted and ignored
		case "$expr", "$where", "$text", "$jsonSchema":
			return false, Errf(CodeBadValue, "operator %s is not supported by Lithos", f.Key)
		default:
			if strings.HasPrefix(f.Key, "$") {
				return false, Errf(CodeBadValue, "unknown top level operator: %s", f.Key)
			}
			ok, err := matchField(doc, f.Key, f.Value)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
	}
	return true, nil
}

func matchField(doc bson.Doc, path string, cond any) (bool, error) {
	raw, exists := bson.Lookup(doc, path)
	vals := expandArray(raw)
	if ops, isOp := cond.(bson.Doc); isOp && bson.IsOperatorDoc(ops) {
		return matchOperators(ops, raw, vals, exists)
	}
	if re, isRe := cond.(bson.Regex); isRe {
		return matchRegex(re.Pattern, re.Options, vals)
	}
	// Implicit equality. Arrays must match exactly; scalars also match array
	// elements (MongoDB array-element equality).
	if qa, isArr := cond.(bson.Array); isArr {
		if !exists {
			return false, nil
		}
		if ra, isRawArr := raw.(bson.Array); isRawArr {
			return bson.Compare(ra, qa) == 0, nil
		}
		return false, nil
	}
	return eqMatch(raw, vals, exists, cond), nil
}

func expandArray(v any) []any {
	if a, ok := v.(bson.Array); ok {
		return []any(a)
	}
	return []any{v}
}

func eqMatch(raw any, vals []any, exists bool, q any) bool {
	if q == nil {
		return !exists
	}
	if _, isNull := q.(bson.Null); isNull {
		return !exists
	}
	if !exists {
		return false
	}
	// Exact array match.
	if qa, ok := q.(bson.Array); ok {
		if ra, ok := raw.(bson.Array); ok {
			return bson.Compare(ra, qa) == 0
		}
	}
	for _, v := range vals {
		if bson.Compare(v, q) == 0 {
			return true
		}
	}
	return false
}

func matchOperators(ops bson.Doc, raw any, vals []any, exists bool) (bool, error) {
	for _, op := range ops {
		ok, err := matchOneOperator(op.Key, op.Value, ops, raw, vals, exists)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func matchOneOperator(op string, arg any, all bson.Doc, raw any, vals []any, exists bool) (bool, error) {
	switch op {
	case "$eq":
		if re, ok := arg.(bson.Regex); ok {
			return matchRegex(re.Pattern, re.Options, vals)
		}
		return eqMatch(raw, vals, exists, arg), nil
	case "$ne":
		if re, ok := arg.(bson.Regex); ok {
			m, err := matchRegex(re.Pattern, re.Options, vals)
			return !m, err
		}
		return !eqMatch(raw, vals, exists, arg), nil
	case "$gt", "$gte", "$lt", "$lte":
		if !exists {
			return false, nil
		}
		for _, v := range vals {
			if !sameQueryType(v, arg) {
				continue
			}
			c := bson.Compare(v, arg)
			switch op {
			case "$gt":
				if c > 0 {
					return true, nil
				}
			case "$gte":
				if c >= 0 {
					return true, nil
				}
			case "$lt":
				if c < 0 {
					return true, nil
				}
			case "$lte":
				if c <= 0 {
					return true, nil
				}
			}
		}
		return false, nil
	case "$in":
		arr, ok := arg.(bson.Array)
		if !ok {
			return false, Errf(CodeBadValue, "$in needs an array")
		}
		for _, q := range arr {
			if re, ok := q.(bson.Regex); ok {
				m, err := matchRegex(re.Pattern, re.Options, vals)
				if err != nil {
					return false, err
				}
				if m {
					return true, nil
				}
				continue
			}
			if eqMatch(raw, vals, exists, q) {
				return true, nil
			}
		}
		return false, nil
	case "$nin":
		arr, ok := arg.(bson.Array)
		if !ok {
			return false, Errf(CodeBadValue, "$nin needs an array")
		}
		for _, q := range arr {
			if eqMatch(raw, vals, exists, q) {
				return false, nil
			}
		}
		return true, nil
	case "$exists":
		b, ok := arg.(bool)
		if !ok {
			if n, isNum := bson.Number(arg); isNum {
				b = n != 0
				ok = true
			}
		}
		if !ok {
			return false, Errf(CodeBadValue, "$exists needs a boolean")
		}
		return b == exists, nil
	case "$regex":
		pat, ok := arg.(string)
		if !ok {
			return false, Errf(CodeBadValue, "$regex needs a string")
		}
		opts := ""
		if ov, ok := all.Get("$options"); ok {
			opts, _ = ov.(string)
		}
		return matchRegex(pat, opts, vals)
	case "$options":
		if _, ok := all.Get("$regex"); !ok {
			return false, Errf(CodeBadValue, "$options requires $regex")
		}
		return true, nil
	case "$not":
		sub, ok := arg.(bson.Doc)
		if !ok {
			if re, isRe := arg.(bson.Regex); isRe {
				m, err := matchRegex(re.Pattern, re.Options, vals)
				return !m, err
			}
			return false, Errf(CodeBadValue, "$not needs a document or regex")
		}
		return matchOperators(sub, raw, vals, exists)
	case "$size":
		n, ok := intValue(arg)
		if !ok || n < 0 {
			return false, Errf(CodeBadValue, "$size needs a non-negative integer")
		}
		a, ok := raw.(bson.Array)
		return ok && int64(len(a)) == n, nil
	case "$all":
		arr, ok := arg.(bson.Array)
		if !ok {
			return false, Errf(CodeBadValue, "$all needs an array")
		}
		ra, isArr := raw.(bson.Array)
		if !isArr {
			if len(arr) == 1 {
				return eqMatch(raw, vals, exists, arr[0]), nil
			}
			return false, nil
		}
		for _, q := range arr {
			found := false
			for _, v := range ra {
				if bson.Compare(v, q) == 0 {
					found = true
					break
				}
			}
			if !found {
				return false, nil
			}
		}
		return true, nil
	case "$elemMatch":
		sub, ok := arg.(bson.Doc)
		if !ok {
			return false, Errf(CodeBadValue, "$elemMatch needs a document")
		}
		ra, isArr := raw.(bson.Array)
		if !isArr {
			return false, nil
		}
		for _, elem := range ra {
			var m bool
			var err error
			if bson.IsOperatorDoc(sub) {
				m, err = matchOperators(sub, elem, expandArray(elem), true)
			} else if ed, isDoc := elem.(bson.Doc); isDoc {
				m, err = Matches(sub, ed)
			}
			if err != nil {
				return false, err
			}
			if m {
				return true, nil
			}
		}
		return false, nil
	case "$type":
		return matchType(arg, raw, vals, exists)
	}
	return false, Errf(CodeBadValue, "unknown operator: %s", op)
}

func sameQueryType(a, b any) bool {
	ra, rb := bson.TypeRank(a), bson.TypeRank(b)
	return ra == rb
}

var regexCache sync.Map

func compileRegex(pat, opts string) (*regexp.Regexp, error) {
	key := opts + "\x00" + pat
	if v, ok := regexCache.Load(key); ok {
		return v.(*regexp.Regexp), nil
	}
	prefix := ""
	for _, c := range opts {
		switch c {
		case 'i', 'm', 's':
			prefix += string(c)
		case 'x':
			// Go has no extended mode; ignore.
		default:
			return nil, Errf(CodeBadValue, "unsupported regex option %q", string(c))
		}
	}
	expr := pat
	if prefix != "" {
		expr = "(?" + prefix + ")" + pat
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, Errf(CodeBadValue, "invalid regex: %v", err)
	}
	regexCache.Store(key, re)
	return re, nil
}

func matchRegex(pat, opts string, vals []any) (bool, error) {
	re, err := compileRegex(pat, opts)
	if err != nil {
		return false, err
	}
	for _, v := range vals {
		if s, ok := v.(string); ok && re.MatchString(s) {
			return true, nil
		}
	}
	return false, nil
}

func matchType(arg any, raw any, vals []any, exists bool) (bool, error) {
	names := []string{}
	switch x := arg.(type) {
	case string:
		names = []string{x}
	case bson.Array:
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return false, Errf(CodeBadValue, "$type array elements must be strings")
			}
			names = append(names, s)
		}
	default:
		if n, ok := intValue(arg); ok {
			return typeCodeMatch(int(n), raw), nil
		}
		return false, Errf(CodeBadValue, "$type needs a string or number")
	}
	if !exists {
		return false, nil
	}
	for _, name := range names {
		if typeNameMatch(name, raw) {
			return true, nil
		}
	}
	return false, nil
}

func typeNameMatch(name string, v any) bool {
	switch name {
	case "double":
		_, ok := v.(float64)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "object":
		_, ok := v.(bson.Doc)
		return ok
	case "array":
		_, ok := v.(bson.Array)
		return ok
	case "binData":
		_, ok := v.(bson.Binary)
		return ok
	case "objectId":
		_, ok := v.(bson.ObjectID)
		return ok
	case "bool":
		_, ok := v.(bool)
		return ok
	case "date":
		_, ok := v.(bson.DateTime)
		return ok
	case "null":
		_, ok := v.(bson.Null)
		return ok || v == nil
	case "regex":
		_, ok := v.(bson.Regex)
		return ok
	case "int":
		_, ok := v.(int32)
		return ok
	case "long":
		_, ok := v.(int64)
		return ok
	case "timestamp":
		_, ok := v.(bson.Timestamp)
		return ok
	case "number":
		_, ok := bson.Number(v)
		return ok
	}
	return false
}

func typeCodeMatch(code int, v any) bool {
	switch code {
	case 1:
		_, ok := v.(float64)
		return ok
	case 2:
		_, ok := v.(string)
		return ok
	case 3:
		_, ok := v.(bson.Doc)
		return ok
	case 4:
		_, ok := v.(bson.Array)
		return ok
	case 5:
		_, ok := v.(bson.Binary)
		return ok
	case 7:
		_, ok := v.(bson.ObjectID)
		return ok
	case 8:
		_, ok := v.(bool)
		return ok
	case 9:
		_, ok := v.(bson.DateTime)
		return ok
	case 10:
		_, ok := v.(bson.Null)
		return ok || v == nil
	case 11:
		_, ok := v.(bson.Regex)
		return ok
	case 16:
		_, ok := v.(int32)
		return ok
	case 18:
		_, ok := v.(int64)
		return ok
	case 19:
		_, ok := v.(bson.Timestamp)
		return ok
	}
	return false
}

// MatchElement evaluates an update/$pull condition against a single value.
func MatchElement(cond, elem any) (bool, error) {
	if ops, ok := cond.(bson.Doc); ok && bson.IsOperatorDoc(ops) {
		return matchOperators(ops, elem, expandArray(elem), true)
	}
	if cd, ok := cond.(bson.Doc); ok {
		if ed, ok := elem.(bson.Doc); ok {
			return Matches(cd, ed)
		}
		return false, nil
	}
	if re, ok := cond.(bson.Regex); ok {
		return matchRegex(re.Pattern, re.Options, []any{elem})
	}
	return bson.Compare(elem, cond) == 0, nil
}

func describeCond(v any) string {
	if d, ok := v.(bson.Doc); ok {
		return d.String()
	}
	return fmt.Sprint(v)
}
