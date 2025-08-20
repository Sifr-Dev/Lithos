package engine

import (
	"strings"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

// Aggregate runs an aggregation pipeline. A leading $match is pushed into the
// query planner, so it can use indexes.
func (c *Collection) Aggregate(pipeline []bson.Doc) ([]bson.Doc, error) {
	if len(pipeline) == 0 {
		res, err := c.Find(FindOptions{})
		if err != nil {
			return nil, err
		}
		return res.Docs, nil
	}
	rest := pipeline
	var docs []bson.Doc
	if len(pipeline[0]) == 1 {
		if mv, ok := pipeline[0].Get("$match"); ok {
			filter, ok := mv.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "$match needs a document")
			}
			res, err := c.Find(FindOptions{Filter: filter})
			if err != nil {
				return nil, err
			}
			docs = res.Docs
			rest = pipeline[1:]
		}
	}
	if docs == nil {
		res, err := c.Find(FindOptions{})
		if err != nil {
			return nil, err
		}
		docs = res.Docs
	}
	return RunPipeline(docs, rest)
}

// RunPipeline executes aggregation stages over an in-memory document stream.
func RunPipeline(docs []bson.Doc, pipeline []bson.Doc) ([]bson.Doc, error) {
	var err error
	for _, stage := range pipeline {
		if len(stage) != 1 {
			return nil, Errf(CodeFailedToParse, "each pipeline stage must contain exactly one field")
		}
		name := stage[0].Key
		arg := stage[0].Value
		switch name {
		case "$match":
			cond, ok := arg.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "$match needs a document")
			}
			out := make([]bson.Doc, 0, len(docs))
			for _, d := range docs {
				m, err := Matches(cond, d)
				if err != nil {
					return nil, err
				}
				if m {
					out = append(out, d)
				}
			}
			docs = out
		case "$project":
			spec, ok := arg.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "$project needs a document")
			}
			out := make([]bson.Doc, 0, len(docs))
			for _, d := range docs {
				p, err := projectStage(d, spec)
				if err != nil {
					return nil, err
				}
				out = append(out, p)
			}
			docs = out
		case "$addFields", "$set":
			spec, ok := arg.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "%s needs a document", name)
			}
			out := make([]bson.Doc, 0, len(docs))
			for _, d := range docs {
				nd := d.Copy()
				for _, f := range spec {
					v, err := evalExpr(f.Value, d)
					if err != nil {
						return nil, err
					}
					nd = bson.SetPath(nd, f.Key, v)
				}
				out = append(out, nd)
			}
			docs = out
		case "$sort":
			spec, ok := arg.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "$sort needs a document")
			}
			if err := sortDocSlice(docs, spec); err != nil {
				return nil, err
			}
		case "$skip":
			n, ok := intValue(arg)
			if !ok || n < 0 {
				return nil, Errf(CodeBadValue, "$skip needs a non-negative integer")
			}
			if int(n) >= len(docs) {
				docs = nil
			} else {
				docs = docs[n:]
			}
		case "$limit":
			n, ok := intValue(arg)
			if !ok || n < 0 {
				return nil, Errf(CodeBadValue, "$limit needs a non-negative integer")
			}
			if int64(len(docs)) > n {
				docs = docs[:n]
			}
		case "$count":
			field, ok := arg.(string)
			if !ok || field == "" || strings.HasPrefix(field, "$") {
				return nil, Errf(CodeBadValue, "$count needs a field name")
			}
			if len(docs) == 0 {
				docs = nil
			} else {
				docs = []bson.Doc{bson.D(bson.F(field, int64(len(docs))))}
			}
		case "$unwind":
			docs, err = unwind(docs, arg)
			if err != nil {
				return nil, err
			}
		case "$group":
			spec, ok := arg.(bson.Doc)
			if !ok {
				return nil, Errf(CodeBadValue, "$group needs a document")
			}
			docs, err = group(docs, spec)
			if err != nil {
				return nil, err
			}
		default:
			return nil, Errf(CodeBadValue, "unsupported aggregation stage: %s", name)
		}
	}
	return docs, nil
}

func unwind(docs []bson.Doc, arg any) ([]bson.Doc, error) {
	path := ""
	preserve := false
	indexField := ""
	switch x := arg.(type) {
	case string:
		path = x
	case bson.Doc:
		pv, ok := x.Get("path")
		if !ok {
			return nil, Errf(CodeBadValue, "$unwind needs a path")
		}
		path, ok = pv.(string)
		if !ok {
			return nil, Errf(CodeBadValue, "$unwind path must be a string")
		}
		if p, ok := x.Get("preserveNullAndEmptyArrays"); ok {
			preserve, _ = p.(bool)
		}
		if iv, ok := x.Get("includeArrayIndex"); ok {
			indexField, _ = iv.(string)
		}
	default:
		return nil, Errf(CodeBadValue, "$unwind needs a string or document")
	}
	if !strings.HasPrefix(path, "$") {
		return nil, Errf(CodeBadValue, "$unwind path must start with '$'")
	}
	path = strings.TrimPrefix(path, "$")
	out := make([]bson.Doc, 0, len(docs))
	for _, d := range docs {
		raw, exists := bson.Lookup(d, path)
		arr, isArr := raw.(bson.Array)
		if isArr {
			if len(arr) == 0 && preserve {
				out = append(out, d)
				continue
			}
			for i, elem := range arr {
				nd := d.Copy()
				nd = bson.SetPath(nd, path, bson.CopyValue(elem))
				if indexField != "" {
					nd = bson.SetPath(nd, indexField, int64(i))
				}
				out = append(out, nd)
			}
			continue
		}
		if !exists || raw == nil {
			if preserve {
				out = append(out, d)
			}
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

type accState struct {
	field   string
	op      string
	expr    any
	sum     float64
	isum    int64
	intMode bool
	count   int64
	val     any
	has     bool
}

func newAcc(field string, spec any) (*accState, error) {
	d, ok := spec.(bson.Doc)
	if !ok || len(d) != 1 {
		return nil, Errf(CodeBadValue, "accumulator %q must be a single-operator document", field)
	}
	op := d[0].Key
	switch op {
	case "$sum", "$avg", "$min", "$max", "$count", "$first", "$last", "$push", "$addToSet":
	default:
		return nil, Errf(CodeBadValue, "unsupported accumulator %s", op)
	}
	a := &accState{field: field, op: op, expr: d[0].Value, intMode: true}
	if op == "$push" || op == "$addToSet" {
		a.val = bson.Array{}
	}
	return a, nil
}

func (a *accState) add(doc bson.Doc) error {
	if a.op == "$count" {
		a.count++
		return nil
	}
	v, err := evalExpr(a.expr, doc)
	if err != nil {
		return err
	}
	switch a.op {
	case "$sum":
		if isNumeric(v) {
			if i, ok := isInteger(v); ok && a.intMode {
				a.isum += i
			} else {
				if a.intMode {
					f, _ := bson.Number(int64(a.isum))
					a.sum = f
					a.intMode = false
				}
				f, _ := bson.Number(v)
				a.sum += f
			}
		}
	case "$avg":
		if f, ok := bson.Number(v); ok {
			a.sum += f
			a.count++
		}
	case "$min":
		if !a.has || bson.Compare(v, a.val) < 0 {
			a.val = bson.CopyValue(v)
			a.has = true
		}
	case "$max":
		if !a.has || bson.Compare(v, a.val) > 0 {
			a.val = bson.CopyValue(v)
			a.has = true
		}
	case "$first":
		if !a.has {
			a.val = bson.CopyValue(v)
			a.has = true
		}
	case "$last":
		a.val = bson.CopyValue(v)
		a.has = true
	case "$push":
		a.val = append(a.val.(bson.Array), bson.CopyValue(v))
	case "$addToSet":
		arr := a.val.(bson.Array)
		for _, e := range arr {
			if bson.Compare(e, v) == 0 {
				return nil
			}
		}
		a.val = append(arr, bson.CopyValue(v))
	}
	return nil
}

func (a *accState) result() any {
	switch a.op {
	case "$sum":
		if a.intMode {
			return a.isum
		}
		return a.sum
	case "$avg":
		if a.count == 0 {
			return nil
		}
		return a.sum / float64(a.count)
	case "$min", "$max", "$first", "$last":
		if !a.has {
			return nil
		}
		return a.val
	case "$count":
		return a.count
	case "$push", "$addToSet":
		return a.val
	}
	return nil
}

func group(docs []bson.Doc, spec bson.Doc) ([]bson.Doc, error) {
	idExpr, hasID := spec.Get("_id")
	if !hasID {
		return nil, Errf(CodeBadValue, "$group requires an _id expression")
	}
	type groupState struct {
		id   any
		accs []*accState
	}
	var order []string
	groups := map[string]*groupState{}
	for _, d := range docs {
		id, err := evalExpr(idExpr, d)
		if err != nil {
			return nil, err
		}
		key := bson.KeyString(id)
		g := groups[key]
		if g == nil {
			g = &groupState{id: bson.CopyValue(id)}
			for _, f := range spec {
				if f.Key == "_id" {
					continue
				}
				a, err := newAcc(f.Key, f.Value)
				if err != nil {
					return nil, err
				}
				g.accs = append(g.accs, a)
			}
			groups[key] = g
			order = append(order, key)
		}
		for _, a := range g.accs {
			if err := a.add(d); err != nil {
				return nil, err
			}
		}
	}
	out := make([]bson.Doc, 0, len(order))
	for _, key := range order {
		g := groups[key]
		od := bson.D(bson.F("_id", g.id))
		for _, a := range g.accs {
			od = od.Set(a.field, a.result())
		}
		out = append(out, od)
	}
	return out, nil
}

// evalExpr evaluates the small aggregation expression language: field paths
// ("$a.b"), $literal, documents and arrays of expressions.
func evalExpr(v any, doc bson.Doc) (any, error) {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "$") {
			if x == "$$ROOT" {
				return doc.Copy(), nil
			}
			val, ok := bson.Lookup(doc, strings.TrimPrefix(x, "$"))
			if !ok {
				return nil, nil
			}
			return bson.CopyValue(val), nil
		}
		return x, nil
	case bson.Doc:
		if len(x) == 1 && x[0].Key == "$literal" {
			return bson.CopyValue(x[0].Value), nil
		}
		if bson.IsOperatorDoc(x) {
			return evalOp(x, doc)
		}
		out := bson.New()
		for _, f := range x {
			val, err := evalExpr(f.Value, doc)
			if err != nil {
				return nil, err
			}
			out = out.Set(f.Key, val)
		}
		return out, nil
	case bson.Array:
		out := make(bson.Array, len(x))
		for i := range x {
			val, err := evalExpr(x[i], doc)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	default:
		return bson.CopyValue(v), nil
	}
}

func evalOp(ops bson.Doc, doc bson.Doc) (any, error) {
	if len(ops) != 1 {
		return nil, Errf(CodeBadValue, "expression must contain exactly one operator")
	}
	op := ops[0]
	switch op.Key {
	case "$add", "$subtract", "$multiply", "$divide", "$mod":
		args, ok := op.Value.(bson.Array)
		if !ok || len(args) < 2 {
			return nil, Errf(CodeBadValue, "%s needs at least two arguments", op.Key)
		}
		vals := make([]any, len(args))
		for i := range args {
			v, err := evalExpr(args[i], doc)
			if err != nil {
				return nil, err
			}
			if !isNumeric(v) {
				return nil, Errf(CodeBadValue, "%s argument is not numeric", op.Key)
			}
			vals[i] = v
		}
		acc := vals[0]
		for _, v := range vals[1:] {
			var err error
			switch op.Key {
			case "$add":
				acc, err = addNumeric(acc, v)
			case "$subtract":
				nv, e := negate(v)
				if e != nil {
					return nil, e
				}
				acc, err = addNumeric(acc, nv)
			case "$multiply":
				f1, _ := bson.Number(acc)
				f2, _ := bson.Number(v)
				acc = f1 * f2
			case "$divide":
				f2, _ := bson.Number(v)
				if f2 == 0 {
					return nil, Errf(CodeBadValue, "division by zero")
				}
				f1, _ := bson.Number(acc)
				acc = f1 / f2
			case "$mod":
				i1, ok1 := isInteger(acc)
				i2, ok2 := isInteger(v)
				if !ok1 || !ok2 || i2 == 0 {
					return nil, Errf(CodeBadValue, "$mod needs non-zero integers")
				}
				acc = i1 % i2
			}
			if err != nil {
				return nil, err
			}
		}
		return acc, nil
	case "$cond":
		args, ok := op.Value.(bson.Array)
		if !ok || len(args) != 3 {
			return nil, Errf(CodeBadValue, "$cond needs [if, then, else]")
		}
		m, err := evalCond(args[0], doc)
		if err != nil {
			return nil, err
		}
		if m {
			return evalExpr(args[1], doc)
		}
		return evalExpr(args[2], doc)
	}
	return nil, Errf(CodeBadValue, "unsupported expression operator: %s", op.Key)
}

func negate(v any) (any, error) {
	if i, ok := isInteger(v); ok {
		return -i, nil
	}
	f, _ := bson.Number(v)
	return -f, nil
}

func evalCond(v any, doc bson.Doc) (bool, error) {
	d, ok := v.(bson.Doc)
	if !ok || len(d) != 1 {
		val, err := evalExpr(v, doc)
		if err != nil {
			return false, err
		}
		b, _ := val.(bool)
		return b, nil
	}
	switch d[0].Key {
	case "$eq":
		args, ok := d[0].Value.(bson.Array)
		if !ok || len(args) != 2 {
			return false, Errf(CodeBadValue, "$eq needs two arguments")
		}
		a, err := evalExpr(args[0], doc)
		if err != nil {
			return false, err
		}
		b, err := evalExpr(args[1], doc)
		if err != nil {
			return false, err
		}
		return bson.Compare(a, b) == 0, nil
	case "$gt", "$gte", "$lt", "$lte":
		args, ok := d[0].Value.(bson.Array)
		if !ok || len(args) != 2 {
			return false, Errf(CodeBadValue, "%s needs two arguments", d[0].Key)
		}
		a, err := evalExpr(args[0], doc)
		if err != nil {
			return false, err
		}
		b, err := evalExpr(args[1], doc)
		if err != nil {
			return false, err
		}
		c := bson.Compare(a, b)
		switch d[0].Key {
		case "$gt":
			return c > 0, nil
		case "$gte":
			return c >= 0, nil
		case "$lt":
			return c < 0, nil
		case "$lte":
			return c <= 0, nil
		}
	}
	return false, Errf(CodeBadValue, "unsupported condition: %s", d[0].Key)
}
