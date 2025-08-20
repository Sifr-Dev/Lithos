package engine

import (
	"strings"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

// ApplyUpdate computes the updated document. The input document is not
// modified. Both operator updates ($set, $unset, $inc, $push, $pull) and
// replacement documents are supported.
func ApplyUpdate(doc bson.Doc, update bson.Doc) (bson.Doc, error) {
	if len(update) == 0 {
		return nil, Errf(CodeFailedToParse, "update document cannot be empty")
	}
	if bson.IsOperatorDoc(update) {
		return applyOperators(doc, update)
	}
	for _, f := range update {
		if strings.HasPrefix(f.Key, "$") {
			return nil, Errf(CodeFailedToParse, "update document cannot mix operators and fields")
		}
	}
	out := update.Copy()
	oldID, hasOld := doc.Get("_id")
	newID, hasNew := out.Get("_id")
	if hasOld {
		if hasNew {
			if !bson.Equal(oldID, newID) {
				return nil, Errf(CodeImmutableField, "replacement document must not change _id")
			}
		} else {
			out = out.Set("_id", oldID)
		}
	}
	return out, nil
}

func applyOperators(doc bson.Doc, update bson.Doc) (bson.Doc, error) {
	out := doc.Copy()
	for _, f := range update {
		switch f.Key {
		case "$set":
			args, ok := f.Value.(bson.Doc)
			if !ok {
				return nil, Errf(CodeFailedToParse, "$set expects a document")
			}
			for _, a := range args {
				if err := checkMutablePath(a.Key); err != nil {
					return nil, err
				}
				out = bson.SetPath(out, a.Key, bson.CopyValue(a.Value))
			}
		case "$unset":
			args, ok := f.Value.(bson.Doc)
			if !ok {
				return nil, Errf(CodeFailedToParse, "$unset expects a document")
			}
			for _, a := range args {
				if err := checkMutablePath(a.Key); err != nil {
					return nil, err
				}
				out, _ = bson.DeletePath(out, a.Key)
			}
		case "$inc":
			args, ok := f.Value.(bson.Doc)
			if !ok {
				return nil, Errf(CodeFailedToParse, "$inc expects a document")
			}
			for _, a := range args {
				if err := checkMutablePath(a.Key); err != nil {
					return nil, err
				}
				cur, exists := bson.Lookup(out, a.Key)
				if !exists {
					cur = int32(0)
				}
				sum, err := addNumeric(cur, a.Value)
				if err != nil {
					return nil, Errf(CodeBadValue, "cannot apply $inc to %q: %v", a.Key, err)
				}
				out = bson.SetPath(out, a.Key, sum)
			}
		case "$push":
			args, ok := f.Value.(bson.Doc)
			if !ok {
				return nil, Errf(CodeFailedToParse, "$push expects a document")
			}
			for _, a := range args {
				if err := checkMutablePath(a.Key); err != nil {
					return nil, err
				}
				cur, exists := bson.Lookup(out, a.Key)
				var arr bson.Array
				if exists {
					var isArr bool
					arr, isArr = cur.(bson.Array)
					if !isArr {
						return nil, Errf(CodeBadValue, "field %q is not an array", a.Key)
					}
				}
				if spec, isDoc := a.Value.(bson.Doc); isDoc {
					if each, hasEach := spec.Get("$each"); hasEach {
						items, ok := each.(bson.Array)
						if !ok {
							return nil, Errf(CodeBadValue, "$each needs an array")
						}
						for _, it := range items {
							arr = append(arr, bson.CopyValue(it))
						}
						out = bson.SetPath(out, a.Key, arr)
						continue
					}
				}
				arr = append(arr, bson.CopyValue(a.Value))
				out = bson.SetPath(out, a.Key, arr)
			}
		case "$pull":
			args, ok := f.Value.(bson.Doc)
			if !ok {
				return nil, Errf(CodeFailedToParse, "$pull expects a document")
			}
			for _, a := range args {
				if err := checkMutablePath(a.Key); err != nil {
					return nil, err
				}
				cur, exists := bson.Lookup(out, a.Key)
				if !exists {
					continue
				}
				arr, isArr := cur.(bson.Array)
				if !isArr {
					return nil, Errf(CodeBadValue, "cannot $pull from non-array field %q", a.Key)
				}
				kept := make(bson.Array, 0, len(arr))
				for _, elem := range arr {
					m, err := MatchElement(a.Value, elem)
					if err != nil {
						return nil, err
					}
					if !m {
						kept = append(kept, elem)
					}
				}
				out = bson.SetPath(out, a.Key, kept)
			}
		default:
			return nil, Errf(CodeFailedToParse, "unknown update operator: %s", f.Key)
		}
	}
	return out, nil
}

func checkMutablePath(path string) error {
	if path == "_id" || strings.HasPrefix(path, "_id.") {
		return Errf(CodeImmutableField, "performing an update on the path %q would modify the immutable field _id", path)
	}
	return nil
}

func isInteger(v any) (int64, bool) {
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
	case bson.Int32:
		return int64(x), true
	case bson.Int64:
		return int64(x), true
	}
	return 0, false
}

func addNumeric(a, b any) (any, error) {
	if !isNumeric(a) || !isNumeric(b) {
		return nil, Errf(CodeBadValue, "operand is not numeric")
	}
	ai, aInt := isInteger(a)
	bi, bInt := isInteger(b)
	if aInt && bInt {
		return ai + bi, nil
	}
	af, _ := bson.Number(a)
	bf, _ := bson.Number(b)
	return af + bf, nil
}

func isNumeric(v any) bool {
	_, ok := bson.Number(v)
	return ok
}

// BuildUpsertDocument derives the base document for an upsert from equality
// conditions in the filter, then applies the update.
func BuildUpsertDocument(filter bson.Doc, update bson.Doc) (bson.Doc, error) {
	base := collectEquality(filter)
	if bson.IsOperatorDoc(update) {
		return ApplyUpdate(base, update)
	}
	out := update.Copy()
	// Replacement upserts keep equality fields that are not present, except
	// operators cannot appear in a replacement.
	for _, f := range base {
		if !out.Has(f.Key) && f.Key != "_id" {
			out = out.Set(f.Key, f.Value)
		}
	}
	if id, ok := base.Get("_id"); ok && !out.Has("_id") {
		out = out.Set("_id", id)
	}
	return out, nil
}

func collectEquality(filter bson.Doc) bson.Doc {
	out := bson.New()
	for _, f := range filter {
		switch f.Key {
		case "$and":
			if subs, ok := f.Value.(bson.Array); ok {
				for _, s := range subs {
					if sd, ok := s.(bson.Doc); ok {
						for _, bf := range collectEquality(sd) {
							out = out.Set(bf.Key, bf.Value)
						}
					}
				}
			}
		case "$or", "$nor", "$comment", "$expr":
			continue
		default:
			if strings.HasPrefix(f.Key, "$") {
				continue
			}
			if ops, ok := f.Value.(bson.Doc); ok && bson.IsOperatorDoc(ops) {
				if eq, ok := ops.Get("$eq"); ok {
					out = bson.SetPath(out, f.Key, bson.CopyValue(eq))
				}
				continue
			}
			out = bson.SetPath(out, f.Key, bson.CopyValue(f.Value))
		}
	}
	return out
}
