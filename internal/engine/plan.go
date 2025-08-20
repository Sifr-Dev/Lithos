package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

type fieldConstraint struct {
	hasEq              bool
	eq                 any
	hasLower, hasUpper bool
	lower, upper       any
	lowerInc, upperInc bool
}

func extractConstraints(filter bson.Doc) map[string]*fieldConstraint {
	out := map[string]*fieldConstraint{}
	collectConstraints(filter, out, 0)
	return out
}

func collectConstraints(filter bson.Doc, out map[string]*fieldConstraint, depth int) {
	if depth > 8 {
		return
	}
	for _, f := range filter {
		if f.Key == "$and" {
			if subs, ok := f.Value.(bson.Array); ok {
				for _, s := range subs {
					if sd, ok := s.(bson.Doc); ok {
						collectConstraints(sd, out, depth+1)
					}
				}
			}
			continue
		}
		if strings.HasPrefix(f.Key, "$") {
			continue
		}
		c := out[f.Key]
		if c == nil {
			c = &fieldConstraint{}
			out[f.Key] = c
		}
		if ops, ok := f.Value.(bson.Doc); ok && bson.IsOperatorDoc(ops) {
			for _, op := range ops {
				switch op.Key {
				case "$eq":
					c.hasEq, c.eq = true, op.Value
				case "$in":
					if arr, ok := op.Value.(bson.Array); ok && len(arr) == 1 {
						c.hasEq, c.eq = true, arr[0]
					}
				case "$gt":
					c.hasLower, c.lower, c.lowerInc = true, op.Value, false
				case "$gte":
					c.hasLower, c.lower, c.lowerInc = true, op.Value, true
				case "$lt":
					c.hasUpper, c.upper, c.upperInc = true, op.Value, false
				case "$lte":
					c.hasUpper, c.upper, c.upperInc = true, op.Value, true
				}
			}
		} else {
			c.hasEq, c.eq = true, f.Value
		}
	}
}

type queryPlan struct {
	index     *Index
	prefix    []any
	prefixLen int
	hasLo     bool
	lo        []any
	loInc     bool
	hasHi     bool
	hi        []any
	hiInc     bool
	estimate  int
	direction int
	sortCover bool
}

func (p *queryPlan) sortCovered(sortSpec bson.Doc) bool {
	if len(sortSpec) == 0 {
		return true
	}
	if p.index == nil {
		return false
	}
	fields := p.index.Spec.Keys
	if p.prefixLen+len(sortSpec) > len(fields) {
		return false
	}
	for _, d := range p.index.Dirs {
		if d != p.index.Dirs[0] {
			return false
		}
	}
	want := p.index.Dirs[0]
	for i, s := range sortSpec {
		if fields[p.prefixLen+i].Key != s.Key {
			return false
		}
		d, ok := intValue(s.Value)
		if !ok || int(d) != want {
			return false
		}
	}
	return true
}

func (c *Collection) buildPlan(ix *Index, filter bson.Doc) *queryPlan {
	cons := extractConstraints(filter)
	p := &queryPlan{index: ix, direction: 1}
	prefix := []any{}
	var rangeC *fieldConstraint
	rangeIdx := -1
	for i, f := range ix.Spec.Keys {
		cc := cons[f.Key]
		if cc == nil {
			break
		}
		if cc.hasEq {
			prefix = append(prefix, cc.eq)
			continue
		}
		if cc.hasLower || cc.hasUpper {
			rangeC = cc
			rangeIdx = i
		}
		break
	}
	p.prefix = prefix
	p.prefixLen = len(prefix)
	if rangeC == nil && len(prefix) == 0 {
		return nil
	}
	if rangeC != nil {
		if rangeC.hasLower {
			p.hasLo = true
			p.lo = append(append([]any{}, prefix...), rangeC.lower)
			p.loInc = rangeC.lowerInc
		} else if len(prefix) > 0 {
			p.hasLo = true
			p.lo = append([]any{}, prefix...)
			p.loInc = true
		}
		if rangeC.hasUpper {
			p.hasHi = true
			p.hi = append(append([]any{}, prefix...), rangeC.upper)
			p.hiInc = rangeC.upperInc
		}
		_ = rangeIdx
	} else {
		p.hasLo = true
		p.lo = append([]any{}, prefix...)
		p.loInc = true
		// Bound a pure prefix scan from above so the tree walk prunes. A key
		// sharing the prefix is lexicographically below prefix+MaxKey; a key
		// with a greater leading value is above it.
		p.hasHi = true
		p.hi = append(append([]any{}, prefix...), bson.MaxKey{})
		p.hiInc = true
	}
	if p.prefixLen > 0 {
		n := c.indexCountPrefix(ix, prefix)
		p.estimate = n
	} else {
		p.estimate = len(c.docs) / 4
		if p.estimate < 1 {
			p.estimate = 1
		}
	}
	return p
}

// indexCountPrefix counts up to len(docs)+1 entries with the prefix.
func (c *Collection) indexCountPrefix(ix *Index, prefix []any) int {
	return ix.CountPrefix(prefix, len(c.docs)+1)
}

// choosePlan picks the lowest-estimate usable index plan, or collscan.
func (c *Collection) choosePlan(filter, sortSpec bson.Doc) (*queryPlan, []bson.Doc) {
	names := make([]string, 0, len(c.indexes))
	for n := range c.indexes {
		names = append(names, n)
	}
	sort.Strings(names)
	var best *queryPlan
	rejected := []bson.Doc{}
	for _, name := range names {
		ix := c.indexes[name]
		p := c.buildPlan(ix, filter)
		if p == nil {
			rejected = append(rejected, bson.D(
				bson.F("stage", "IXSCAN"),
				bson.F("indexName", name),
				bson.F("reason", "no usable equality or range constraint on the leading field"),
			))
			continue
		}
		p.sortCover = p.sortCovered(sortSpec)
		if best == nil || p.estimate < best.estimate ||
			(p.estimate == best.estimate && p.prefixLen > best.prefixLen) {
			if best != nil && best.index != nil {
				rejected = append(rejected, bson.D(
					bson.F("stage", "IXSCAN"),
					bson.F("indexName", best.index.Spec.Name),
					bson.F("reason", fmt.Sprintf("higher estimated key count (%d vs %d)", best.estimate, p.estimate)),
				))
			}
			best = p
		} else {
			rejected = append(rejected, bson.D(
				bson.F("stage", "IXSCAN"),
				bson.F("indexName", name),
				bson.F("reason", fmt.Sprintf("higher estimated key count (%d vs %d)", p.estimate, best.estimate)),
			))
		}
	}
	if best == nil || (best.prefixLen == 0 && best.estimate >= len(c.docs)) {
		if best != nil {
			rejected = append(rejected, bson.D(
				bson.F("stage", "IXSCAN"),
				bson.F("indexName", best.index.Spec.Name),
				bson.F("reason", "index scan not more selective than collection scan"),
			))
		}
		rejected = append(rejected, bson.D(
			bson.F("stage", "COLLSCAN"),
			bson.F("reason", "full collection scan"),
		))
		return &queryPlan{estimate: len(c.docs), direction: 1}, rejected
	}
	if best.index != nil {
		rejected = append(rejected, bson.D(
			bson.F("stage", "COLLSCAN"),
			bson.F("reason", fmt.Sprintf("index %s estimates %d examined keys vs %d documents", best.index.Spec.Name, best.estimate, len(c.docs))),
		))
	}
	return best, rejected
}

func (p *queryPlan) scan(c *Collection) (ids []string, keysExamined int) {
	if p.index == nil {
		ids = make([]string, 0, len(c.docs))
		for _, id := range c.order {
			if _, ok := c.docs[id]; ok {
				ids = append(ids, id)
			}
		}
		return ids, 0
	}
	ids = make([]string, 0, p.estimate+1)
	p.index.Scan(p.hasLo, p.lo, p.loInc, p.hasHi, p.hi, p.hiInc, p.prefix, func(id string) bool {
		keysExamined++
		ids = append(ids, id)
		return true
	})
	return ids, keysExamined
}

// QueryStats records work performed by a query.
type QueryStats struct {
	KeysExamined  int
	DocsExamined  int
	NReturned     int
	ExecutionTime time.Duration
	Plan          *queryPlan
	Rejected      []bson.Doc
}

// ExplainResult is the model behind the explain document.
type ExplainResult struct {
	Namespace string
	Winning   bson.Doc
	Rejected  []bson.Doc
	Stats     QueryStats
	IndexUsed string
}

// ToDoc renders the MongoDB-style explain document.
func rejectedArray(docs []bson.Doc) bson.Array {
	out := make(bson.Array, len(docs))
	for i := range docs {
		out[i] = docs[i]
	}
	return out
}

func (e *ExplainResult) ToDoc() bson.Doc {
	winning := e.Winning
	stats := bson.D(
		bson.F("nReturned", e.Stats.NReturned),
		bson.F("keysExamined", e.Stats.KeysExamined),
		bson.F("docsExamined", e.Stats.DocsExamined),
		bson.F("executionTimeMillis", float64(e.Stats.ExecutionTime.Microseconds())/1000.0),
	)
	return bson.D(
		bson.F("explainVersion", "lithos-1"),
		bson.F("namespace", e.Namespace),
		bson.F("queryPlanner", bson.D(
			bson.F("winningPlan", winning),
			bson.F("rejectedPlans", rejectedArray(e.Rejected)),
		)),
		bson.F("executionStats", stats),
	)
}

func boundValue(v any) string {
	switch x := v.(type) {
	case nil, bson.Null:
		return "null"
	case string:
		return fmt.Sprintf("%q", x)
	case bson.ObjectID:
		return "ObjectId(" + x.Hex() + ")"
	case bson.MinKey:
		return "MinKey"
	case bson.MaxKey:
		return "MaxKey"
	}
	return fmt.Sprint(v)
}

func (p *queryPlan) boundsDoc() bson.Doc {
	if p.index == nil {
		return nil
	}
	out := bson.New()
	fields := p.index.Spec.Keys
	for i, f := range fields {
		loS, hiS := "MinKey", "MaxKey"
		loInc, hiInc := true, true
		if i < p.prefixLen {
			loS = boundValue(p.prefix[i])
			hiS = loS
		} else {
			if p.hasLo && i < len(p.lo) {
				loS = boundValue(p.lo[i])
				loInc = p.loInc
			}
			if p.hasHi && i < len(p.hi) {
				hiS = boundValue(p.hi[i])
				hiInc = p.hiInc
			}
		}
		lb, rb := "[", "]"
		if !loInc {
			lb = "("
		}
		if !hiInc {
			rb = ")"
		}
		out = out.Set(f.Key, bson.Array{lb + loS + ", " + hiS + rb})
	}
	return out
}

func (p *queryPlan) winningDoc(sortSpec bson.Doc) bson.Doc {
	var inner bson.Doc
	if p.index == nil {
		inner = bson.D(bson.F("stage", "COLLSCAN"), bson.F("direction", "forward"))
	} else {
		dir := "forward"
		if p.sortCover && len(sortSpec) > 0 && p.index.Dirs[0] == -1 {
			dir = "backward"
		}
		inner = bson.D(
			bson.F("stage", "IXSCAN"),
			bson.F("indexName", p.index.Spec.Name),
			bson.F("keyPattern", p.index.Spec.Keys.Copy()),
			bson.F("direction", dir),
			bson.F("indexBounds", p.boundsDoc()),
		)
	}
	if len(sortSpec) > 0 && !p.sortCover {
		return bson.D(
			bson.F("stage", "SORT"),
			bson.F("sortPattern", sortSpec.Copy()),
			bson.F("memLimit", int64(1)<<30),
			bson.F("inputStage", inner),
		)
	}
	return inner
}
