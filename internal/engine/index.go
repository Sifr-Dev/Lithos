package engine

import (
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

// IndexSpec is a persisted index definition.
type IndexSpec struct {
	Name   string
	Keys   bson.Doc
	Unique bool
	Sparse bool
}

// IndexInfo describes an index and its live entry count.
type IndexInfo struct {
	Spec    IndexSpec
	Entries int
}

// Index is an ordered in-memory index. Definitions are persisted in snapshots
// and the WAL; entries are rebuilt from documents on open.
type Index struct {
	Spec  IndexSpec
	Dirs  []int
	tree  treap
	count int
}

func newIndex(spec IndexSpec) (*Index, error) {
	if len(spec.Keys) == 0 {
		return nil, Errf(CodeBadValue, "index keys cannot be empty")
	}
	dirs := make([]int, len(spec.Keys))
	for i, f := range spec.Keys {
		d, ok := intValue(f.Value)
		if !ok || (d != 1 && d != -1) {
			return nil, Errf(CodeBadValue, "index direction for %q must be 1 or -1", f.Key)
		}
		dirs[i] = int(d)
	}
	if spec.Name == "" {
		spec.Name = DefaultIndexName(spec.Keys)
	}
	return &Index{Spec: spec, Dirs: dirs}, nil
}

// DefaultIndexName builds a MongoDB-style index name.
func DefaultIndexName(keys bson.Doc) string {
	parts := make([]string, len(keys))
	for i, f := range keys {
		parts[i] = fmt.Sprintf("%s_%d", f.Key, intValueOr(f.Value, 1))
	}
	return strings.Join(parts, "_")
}

func intValueOr(v any, def int64) int64 {
	if i, ok := intValue(v); ok {
		return i
	}
	return def
}

func intValue(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case bson.Int32:
		return int64(x), true
	case bson.Int64:
		return int64(x), true
	case float64:
		if x == float64(int64(x)) {
			return int64(x), true
		}
	}
	return 0, false
}

// Extract returns the index key for doc. ok is false when a sparse index must
// skip the document. Missing fields index as null in non-sparse indexes.
func (ix *Index) Extract(doc bson.Doc) ([]any, bool) {
	key := make([]any, len(ix.Spec.Keys))
	for i, f := range ix.Spec.Keys {
		v, ok := bson.Lookup(doc, f.Key)
		if !ok {
			if ix.Spec.Sparse {
				return nil, false
			}
			v = nil
		}
		key[i] = v
	}
	return key, true
}

func (ix *Index) insert(doc bson.Doc, idKey string) {
	key, ok := ix.Extract(doc)
	if !ok {
		return
	}
	if ix.tree.insert(key, idKey) {
		ix.count++
	}
}

func (ix *Index) remove(doc bson.Doc, idKey string) {
	key, ok := ix.Extract(doc)
	if !ok {
		return
	}
	if ix.tree.remove(key, idKey) {
		ix.count--
	}
}

// Conflicts reports whether another document already holds this index key.
func (ix *Index) Conflicts(doc bson.Doc, selfID string) bool {
	if !ix.Spec.Unique {
		return false
	}
	key, ok := ix.Extract(doc)
	if !ok {
		return false
	}
	found := false
	ix.tree.scan(true, key, true, true, key, true, key, func(_ []any, id string) bool {
		if id != selfID {
			found = true
			return false
		}
		return true
	})
	return found
}

// CountPrefix counts entries whose key starts with prefix, capped at limit.
// The upper bound prefix+MaxKey keeps the tree walk logarithmic instead of
// walking every key greater than the prefix.
func (ix *Index) CountPrefix(prefix []any, limit int) int {
	n := 0
	hi := append(append([]any{}, prefix...), bson.MaxKey{})
	ix.tree.scan(true, prefix, true, true, hi, true, prefix, func(_ []any, _ string) bool {
		n++
		return n < limit
	})
	return n
}

func (ix *Index) Scan(hasLo bool, lo []any, loInc bool, hasHi bool, hi []any, hiInc bool, prefix []any, fn func(id string) bool) {
	ix.tree.scan(hasLo, lo, loInc, hasHi, hi, hiInc, prefix, func(_ []any, id string) bool {
		return fn(id)
	})
}

// -- ordered treap ---------------------------------------------------------

type idxNode struct {
	key         []any
	id          string
	prio        uint64
	left, right *idxNode
}

type treap struct {
	root *idxNode
	n    int
}

func compareKeys(a, b []any) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := bson.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmpLen(len(a), len(b))
}

func cmpLen(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareEntry(ak []any, aid string, bk []any, bid string) int {
	if c := compareKeys(ak, bk); c != 0 {
		return c
	}
	return strings.Compare(aid, bid)
}

func entryPriority(key []any, id string) uint64 {
	h := fnv.New64a()
	for _, v := range key {
		h.Write([]byte(bson.KeyString(v)))
		h.Write([]byte{0xff})
	}
	h.Write([]byte(id))
	return h.Sum64()
}

// insert returns true when a new entry was added.
func (t *treap) insert(key []any, id string) bool {
	if t.find(key, id) {
		return false
	}
	node := &idxNode{key: key, id: id, prio: entryPriority(key, id)}
	t.root = t.insertNode(t.root, node)
	t.n++
	return true
}

func (t *treap) insertNode(n, x *idxNode) *idxNode {
	if n == nil {
		return x
	}
	if compareEntry(x.key, x.id, n.key, n.id) < 0 {
		n.left = t.insertNode(n.left, x)
		if n.left.prio > n.prio {
			n = rotateRight(n)
		}
	} else {
		n.right = t.insertNode(n.right, x)
		if n.right.prio > n.prio {
			n = rotateLeft(n)
		}
	}
	return n
}

func rotateRight(n *idxNode) *idxNode {
	l := n.left
	n.left = l.right
	l.right = n
	return l
}

func rotateLeft(n *idxNode) *idxNode {
	r := n.right
	n.right = r.left
	r.left = n
	return r
}

func (t *treap) find(key []any, id string) bool {
	n := t.root
	for n != nil {
		c := compareEntry(key, id, n.key, n.id)
		if c == 0 {
			return true
		}
		if c < 0 {
			n = n.left
		} else {
			n = n.right
		}
	}
	return false
}

// remove returns true when an entry was removed.
func (t *treap) remove(key []any, id string) bool {
	if !t.find(key, id) {
		return false
	}
	t.root = t.removeNode(t.root, key, id)
	t.n--
	return true
}

func (t *treap) removeNode(n *idxNode, key []any, id string) *idxNode {
	if n == nil {
		return nil
	}
	c := compareEntry(key, id, n.key, n.id)
	switch {
	case c < 0:
		n.left = t.removeNode(n.left, key, id)
	case c > 0:
		n.right = t.removeNode(n.right, key, id)
	default:
		return mergeNodes(n.left, n.right)
	}
	return n
}

func mergeNodes(a, b *idxNode) *idxNode {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if a.prio > b.prio {
		a.right = mergeNodes(a.right, b)
		return a
	}
	b.left = mergeNodes(a, b.left)
	return b
}

// scan visits entries in key order. Bounds are optional; prefix restricts the
// first len(prefix) key components. Returning false from fn stops the scan.
func (t *treap) scan(hasLo bool, lo []any, loInc bool, hasHi bool, hi []any, hiInc bool, prefix []any, fn func(key []any, id string) bool) {
	if t.root == nil {
		return
	}
	t.scanNode(t.root, hasLo, lo, loInc, hasHi, hi, hiInc, prefix, fn)
}

func (t *treap) scanNode(n *idxNode, hasLo bool, lo []any, loInc bool, hasHi bool, hi []any, hiInc bool, prefix []any, fn func(key []any, id string) bool) bool {
	if n == nil {
		return true
	}
	leftMaybe := true
	if hasLo {
		if compareKeys(n.key, lo) < 0 {
			leftMaybe = false
		}
	}
	if leftMaybe {
		if !t.scanNode(n.left, hasLo, lo, loInc, hasHi, hi, hiInc, prefix, fn) {
			return false
		}
	}
	in := true
	if hasLo {
		c := compareKeys(n.key, lo)
		if c < 0 || (c == 0 && !loInc) {
			in = false
		}
	}
	if in && hasHi {
		c := compareKeys(n.key, hi)
		if c > 0 || (c == 0 && !hiInc) {
			in = false
		}
	}
	if in && len(prefix) > 0 {
		if len(n.key) < len(prefix) || compareKeys(n.key[:len(prefix)], prefix) != 0 {
			in = false
		}
	}
	if in {
		if !fn(n.key, n.id) {
			return false
		}
	}
	rightMaybe := true
	if hasHi {
		if compareKeys(n.key, hi) > 0 {
			rightMaybe = false
		}
	}
	if rightMaybe {
		return t.scanNode(n.right, hasLo, lo, loInc, hasHi, hi, hiInc, prefix, fn)
	}
	return true
}

// -- persistence -----------------------------------------------------------

// SpecDoc encodes an index definition for the snapshot/WAL.
func (s IndexSpec) SpecDoc() bson.Doc {
	return bson.D(bson.F("name", s.Name), bson.F("key", s.Keys.Copy()), bson.F("unique", s.Unique), bson.F("sparse", s.Sparse))
}

// IndexSpecFromDoc decodes an index definition.
func IndexSpecFromDoc(d bson.Doc) (IndexSpec, error) {
	var s IndexSpec
	v, ok := d.Get("name")
	if !ok {
		return s, Errf(CodeBadValue, "index definition missing name")
	}
	s.Name, _ = v.(string)
	kv, ok := d.Get("key")
	if !ok {
		return s, Errf(CodeBadValue, "index definition missing key")
	}
	keys, ok := kv.(bson.Doc)
	if !ok || len(keys) == 0 {
		return s, Errf(CodeBadValue, "index definition key must be a non-empty document")
	}
	s.Keys = keys
	if u, ok := d.Get("unique"); ok {
		s.Unique, _ = u.(bool)
	}
	if sp, ok := d.Get("sparse"); ok {
		s.Sparse, _ = sp.(bool)
	}
	return s, nil
}
