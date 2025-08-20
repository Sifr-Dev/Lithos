package engine

import (
	"strings"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

// Project applies a find() projection. Inclusion and exclusion cannot be
// mixed, except for _id in an inclusion projection.
func Project(doc bson.Doc, spec bson.Doc) (bson.Doc, error) {
	if len(spec) == 0 {
		return doc, nil
	}
	include := 0
	exclude := 0
	idExcluded := false
	for _, f := range spec {
		inc, ok := projectionFlag(f.Value)
		if !ok {
			return nil, Errf(CodeBadValue, "projection value for %q must be 1 or 0", f.Key)
		}
		if !inc && f.Key == "_id" {
			idExcluded = true
			continue
		}
		if inc {
			include++
		} else {
			exclude++
		}
	}
	if include > 0 && exclude > 0 {
		return nil, Errf(CodeProjectionMixed, "cannot mix inclusion and exclusion in projection")
	}
	if include == 0 {
		out := doc.Copy()
		for _, f := range spec {
			inc, _ := projectionFlag(f.Value)
			if !inc {
				out, _ = bson.DeletePath(out, f.Key)
			}
		}
		return out, nil
	}
	out := bson.New()
	if !idExcluded {
		if id, ok := doc.Get("_id"); ok {
			out = out.Set("_id", id)
		}
	}
	for _, f := range spec {
		inc, _ := projectionFlag(f.Value)
		if !inc || f.Key == "_id" {
			continue
		}
		if v, ok := bson.Lookup(doc, f.Key); ok {
			out = bson.SetPath(out, f.Key, bson.CopyValue(v))
		}
	}
	return out, nil
}

func projectionFlag(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case int32:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case int64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	case int:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
	}
	return false, false
}

// projectStage implements the aggregation $project stage, including computed
// fields ("$path" and literals).
func projectStage(doc bson.Doc, spec bson.Doc) (bson.Doc, error) {
	computed := false
	for _, f := range spec {
		if _, ok := projectionFlag(f.Value); !ok {
			computed = true
			break
		}
	}
	if !computed {
		return Project(doc, spec)
	}
	out := bson.New()
	idIncluded := true
	if v, ok := spec.Get("_id"); ok {
		if inc, isFlag := projectionFlag(v); isFlag && !inc {
			idIncluded = false
		}
	}
	if idIncluded {
		if id, ok := doc.Get("_id"); ok {
			out = out.Set("_id", id)
		}
	}
	for _, f := range spec {
		if f.Key == "_id" {
			continue
		}
		var v any
		if s, ok := f.Value.(string); ok && strings.HasPrefix(s, "$") && s != "$$ROOT" {
			val, found := bson.Lookup(doc, strings.TrimPrefix(s, "$"))
			if !found {
				continue
			}
			v = bson.CopyValue(val)
		} else if _, ok := projectionFlag(f.Value); ok {
			val, found := bson.Lookup(doc, f.Key)
			if !found {
				continue
			}
			v = bson.CopyValue(val)
		} else {
			v = bson.CopyValue(f.Value)
		}
		out = bson.SetPath(out, f.Key, v)
	}
	return out, nil
}
