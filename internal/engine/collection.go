package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/storage"
)

// WriteError reports one failed write in a batch.
type WriteError struct {
	Index   int
	Code    int
	Message string
}

// InsertResult is returned by insert operations.
type InsertResult struct {
	IDs []any
	N   int
}

// UpdateResult is returned by update operations.
type UpdateResult struct {
	MatchedCount  int64
	ModifiedCount int64
	UpsertedID    any
}

// DeleteResult is returned by delete operations.
type DeleteResult struct {
	DeletedCount int64
}

// FindOptions controls a find.
type FindOptions struct {
	Filter     bson.Doc
	Projection bson.Doc
	Sort       bson.Doc
	Skip       int64
	Limit      int64
	Explain    bool
}

// FindResult carries documents plus execution statistics.
type FindResult struct {
	Docs    []bson.Doc
	Explain *ExplainResult
}

// FindAndModifyOptions controls findAndModify.
type FindAndModifyOptions struct {
	Filter     bson.Doc
	Sort       bson.Doc
	Update     bson.Doc
	Projection bson.Doc
	Remove     bool
	ReturnNew  bool
	Upsert     bool
}

// FindAndModifyResult is the result of findAndModify.
type FindAndModifyResult struct {
	Value           bson.Doc
	UpsertedID      any
	UpdatedExisting bool
}

// Collection is a single namespace.
type Collection struct {
	db   *Database
	name string
	dir  string

	snapPath string
	walPath  string

	mu      sync.RWMutex
	docs    map[string]*bson.Doc
	order   []string
	indexes map[string]*Index
	wal     *storage.WAL

	lastLSN       uint64
	opsSinceCheck int64
	closed        bool
	checkpointErr error

	checkpointBytes int64
	checkpointOps   int64
}

// Name returns the collection name.
func (c *Collection) Name() string { return c.name }

// Namespace returns db.collection.
func (c *Collection) Namespace() string { return c.db.name + "." + c.name }

func openCollection(db *Database, name string) (*Collection, error) {
	if err := ValidateCollectionName(name); err != nil {
		return nil, err
	}
	dir := filepath.Join(db.dir, name)
	c := &Collection{
		db:              db,
		name:            name,
		dir:             dir,
		snapPath:        filepath.Join(dir, "data.snap"),
		walPath:         filepath.Join(dir, "data.wal"),
		docs:            map[string]*bson.Doc{},
		indexes:         map[string]*Index{},
		checkpointBytes: db.engine.opts.CheckpointBytes,
		checkpointOps:   db.engine.opts.CheckpointOps,
	}
	if c.checkpointBytes <= 0 {
		c.checkpointBytes = 32 << 20
	}
	if c.checkpointOps <= 0 {
		c.checkpointOps = 20000
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	snap, err := storage.ReadSnapshot(c.snapPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("collection %s: load snapshot: %w", c.Namespace(), err)
	}
	if snap != nil {
		c.lastLSN = snap.LSN
		for _, d := range snap.Docs {
			if err := c.applyDoc(d); err != nil {
				return nil, fmt.Errorf("collection %s: snapshot doc: %w", c.Namespace(), err)
			}
		}
		for _, sd := range snap.Indexes {
			spec, err := IndexSpecFromDoc(sd)
			if err != nil {
				return nil, fmt.Errorf("collection %s: snapshot index: %w", c.Namespace(), err)
			}
			if err := c.addIndexLocked(spec); err != nil {
				return nil, fmt.Errorf("collection %s: rebuild index %s: %w", c.Namespace(), spec.Name, err)
			}
		}
	}
	wal, err := storage.OpenWAL(c.walPath, db.engine.opts.Sync, db.engine.opts.SyncInterval)
	if err != nil {
		return nil, err
	}
	recs, err := wal.Replay()
	if err != nil {
		wal.Close()
		return nil, err
	}
	for _, rec := range recs {
		if rec.LSN <= c.lastLSN {
			continue
		}
		if err := c.applyRecord(rec.Payload); err != nil {
			wal.Close()
			return nil, fmt.Errorf("collection %s: replay lsn %d: %w", c.Namespace(), rec.LSN, err)
		}
		c.lastLSN = rec.LSN
	}
	c.wal = wal
	if _, ok := c.indexes["_id_"]; !ok {
		if err := c.addIndexLocked(IndexSpec{Name: "_id_", Keys: bson.D(bson.F("_id", int32(1))), Unique: true}); err != nil {
			wal.Close()
			return nil, err
		}
	}
	if wal.Size() > c.checkpointBytes {
		if err := c.checkpointLocked(); err != nil {
			wal.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *Collection) applyRecord(payload []byte) error {
	d, err := bson.Decode(payload)
	if err != nil {
		return err
	}
	opv, _ := d.Get("op")
	op, _ := opv.(string)
	switch op {
	case "i", "u":
		dv, ok := d.Get("doc")
		if !ok {
			return fmt.Errorf("record %q missing doc", op)
		}
		doc, ok := dv.(bson.Doc)
		if !ok {
			return fmt.Errorf("record %q doc is not a document", op)
		}
		return c.applyDoc(doc)
	case "d":
		id, ok := d.Get("id")
		if !ok {
			return fmt.Errorf("delete record missing id")
		}
		c.deleteKeyLocked(bson.KeyString(id))
		return nil
	case "ci":
		iv, ok := d.Get("index")
		if !ok {
			return fmt.Errorf("createIndex record missing index")
		}
		sd, ok := iv.(bson.Doc)
		if !ok {
			return fmt.Errorf("createIndex record index is not a document")
		}
		spec, err := IndexSpecFromDoc(sd)
		if err != nil {
			return err
		}
		return c.addIndexLocked(spec)
	case "di":
		nv, _ := d.Get("name")
		name, _ := nv.(string)
		delete(c.indexes, name)
		return nil
	default:
		return fmt.Errorf("unknown wal op %q", op)
	}
}

func (c *Collection) applyDoc(doc bson.Doc) error {
	v, ok := doc.Get("_id")
	if !ok {
		return fmt.Errorf("document has no _id")
	}
	key := bson.KeyString(v)
	if old, exists := c.docs[key]; exists {
		for _, ix := range c.indexes {
			ix.remove(*old, key)
		}
	} else {
		c.order = append(c.order, key)
	}
	stored := doc.Copy()
	c.docs[key] = &stored
	for _, ix := range c.indexes {
		ix.insert(stored, key)
	}
	return nil
}

func (c *Collection) deleteKeyLocked(key string) {
	doc, ok := c.docs[key]
	if !ok {
		return
	}
	for _, ix := range c.indexes {
		ix.remove(*doc, key)
	}
	delete(c.docs, key)
}

func (c *Collection) addIndexLocked(spec IndexSpec) error {
	if _, exists := c.indexes[spec.Name]; exists {
		return nil
	}
	ix, err := newIndex(spec)
	if err != nil {
		return err
	}
	for _, key := range c.order {
		if d, ok := c.docs[key]; ok {
			if spec.Unique && ix.Conflicts(*d, key) {
				return Errf(CodeDuplicateKey, "duplicate key for unique index %s on %s", spec.Name, c.Namespace())
			}
			ix.insert(*d, key)
		}
	}
	c.indexes[spec.Name] = ix
	return nil
}

func (c *Collection) encodeRecord(op string, fields ...bson.Field) ([]byte, error) {
	d := bson.D(bson.F("op", op))
	d = append(d, fields...)
	return bson.Encode(d)
}

func (c *Collection) hasIDLocked(idKey string) bool {
	_, ok := c.docs[idKey]
	return ok
}

// prepareDocLocked validates and copies a document for insertion.
func (c *Collection) prepareDocLocked(doc bson.Doc) (bson.Doc, string, error) {
	out := doc.Copy()
	id, has := out.Get("_id")
	if !has {
		id = bson.NewObjectID()
		out = bson.D(out...)
		out = append(bson.Doc{bson.F("_id", id)}, out...)
	}
	if _, isArr := id.(bson.Array); isArr {
		return nil, "", Errf(CodeBadValue, "_id cannot be an array")
	}
	if _, isRe := id.(bson.Regex); isRe {
		return nil, "", Errf(CodeBadValue, "_id cannot be a regular expression")
	}
	key := bson.KeyString(id)
	if c.hasIDLocked(key) {
		return nil, "", Errf(CodeDuplicateKey, "E11000 duplicate key error collection: %s index: _id_ dup key: { _id: %s }", c.Namespace(), boundValue(id))
	}
	for _, ix := range c.indexes {
		if ix.Spec.Unique && ix.Conflicts(out, key) {
			return nil, "", duplicateIndexError(c, ix, out)
		}
	}
	if _, err := bson.Encode(out); err != nil {
		return nil, "", Errf(CodeBadValue, "document cannot be encoded: %v", err)
	}
	return out, key, nil
}

func duplicateIndexError(c *Collection, ix *Index, doc bson.Doc) error {
	key, _ := ix.Extract(doc)
	parts := make([]string, 0, len(key))
	for i, k := range key {
		parts = append(parts, fmt.Sprintf("%s: %s", ix.Spec.Keys[i].Key, boundValue(k)))
	}
	return Errf(CodeDuplicateKey, "E11000 duplicate key error collection: %s index: %s dup key: { %s }", c.Namespace(), ix.Spec.Name, strings.Join(parts, ", "))
}

// errorKey builds a unique map key for an index key.
func indexKeyString(key []any) string {
	var b strings.Builder
	for _, v := range key {
		s := bson.KeyString(v)
		fmt.Fprintf(&b, "%d:%s", len(s), s)
	}
	return b.String()
}

// InsertMany inserts documents. With ordered=true it stops at the first error.
// The returned WriteError slice is empty on total success.
func (c *Collection) InsertMany(docs []bson.Doc, ordered bool) (InsertResult, []WriteError) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.insertManyLocked(docs, ordered)
}

func (c *Collection) insertManyLocked(docs []bson.Doc, ordered bool) (InsertResult, []WriteError) {
	var res InsertResult
	if c.closed {
		return res, []WriteError{{Code: CodeOperationFailed, Message: "collection is closed"}}
	}
	if len(docs) == 0 {
		return res, nil
	}
	type pending struct {
		doc bson.Doc
		key string
	}
	var batch []pending
	seenIDs := map[string]bool{}
	seenIdx := map[string]map[string]bool{}
	var werrs []WriteError
	for i, raw := range docs {
		doc, key, err := c.prepareDocLocked(raw)
		if err == nil && seenIDs[key] {
			err = Errf(CodeDuplicateKey, "E11000 duplicate key error collection: %s index: _id_ dup key", c.Namespace())
		}
		if err == nil {
			for _, ix := range c.indexes {
				if !ix.Spec.Unique {
					continue
				}
				k, ok := ix.Extract(doc)
				if !ok {
					continue
				}
				ks := indexKeyString(k)
				m := seenIdx[ix.Spec.Name]
				if m == nil {
					m = map[string]bool{}
					seenIdx[ix.Spec.Name] = m
				}
				if m[ks] {
					err = duplicateIndexError(c, ix, doc)
					break
				}
				m[ks] = true
			}
		}
		if err != nil {
			e := AsError(err)
			werrs = append(werrs, WriteError{Index: i, Code: e.Code, Message: e.Message})
			if ordered {
				break
			}
			continue
		}
		seenIDs[key] = true
		batch = append(batch, pending{doc: doc, key: key})
	}
	if len(batch) == 0 {
		return res, werrs
	}
	payloads := make([][]byte, len(batch))
	for i, p := range batch {
		b, err := c.encodeRecord("i", bson.F("id", p.doc.MustGet("_id")), bson.F("doc", p.doc))
		if err != nil {
			return res, append(werrs, WriteError{Index: i, Code: CodeInternal, Message: err.Error()})
		}
		payloads[i] = b
	}
	if _, err := c.wal.AppendBatch(payloads); err != nil {
		return res, append(werrs, WriteError{Index: 0, Code: CodeInternal, Message: "wal append: " + err.Error()})
	}
	for _, p := range batch {
		if err := c.applyDoc(p.doc); err != nil {
			return res, append(werrs, WriteError{Index: 0, Code: CodeInternal, Message: err.Error()})
		}
		res.IDs = append(res.IDs, p.doc.MustGet("_id"))
		res.N++
	}
	c.opsSinceCheck++
	c.maybeCheckpointLocked()
	return res, werrs
}

// InsertOne inserts a single document and returns its _id.
func (c *Collection) InsertOne(doc bson.Doc) (any, error) {
	res, werrs := c.InsertMany([]bson.Doc{doc}, true)
	if len(werrs) > 0 {
		return nil, Errf(werrs[0].Code, "%s", werrs[0].Message)
	}
	if len(res.IDs) == 0 {
		return nil, Errf(CodeInternal, "insert did not return an id")
	}
	return res.IDs[0], nil
}

// Update modifies documents.
func (c *Collection) Update(filter, update bson.Doc, multi, upsert bool) (UpdateResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.updateLocked(filter, update, multi, upsert)
}

func (c *Collection) updateLocked(filter, update bson.Doc, multi, upsert bool) (UpdateResult, error) {
	var res UpdateResult
	if c.closed {
		return res, Errf(CodeOperationFailed, "collection is closed")
	}
	if filter == nil {
		filter = bson.New()
	}
	if len(update) == 0 {
		return res, Errf(CodeFailedToParse, "update document cannot be empty")
	}
	p, _ := c.choosePlan(filter, nil)
	ids, _ := p.scan(c)
	type change struct {
		key string
		old bson.Doc
		new bson.Doc
	}
	var changes []change
	for _, key := range ids {
		dp, ok := c.docs[key]
		if !ok {
			continue
		}
		match, err := Matches(filter, *dp)
		if err != nil {
			return res, err
		}
		if !match {
			continue
		}
		if !multi && res.MatchedCount > 0 {
			break
		}
		res.MatchedCount++
		nd, err := ApplyUpdate(*dp, update)
		if err != nil {
			return res, err
		}
		idv, _ := nd.Get("_id")
		if !bson.Equal(idv, dp.MustGet("_id")) {
			return res, Errf(CodeImmutableField, "update would change _id")
		}
		for _, ix := range c.indexes {
			if ix.Spec.Unique && ix.Conflicts(nd, key) {
				return res, duplicateIndexError(c, ix, nd)
			}
		}
		if bson.Compare(nd, *dp) != 0 {
			res.ModifiedCount++
			changes = append(changes, change{key: key, old: *dp, new: nd})
		}
		if !multi {
			break
		}
	}
	if res.MatchedCount == 0 && upsert {
		base, err := BuildUpsertDocument(filter, update)
		if err != nil {
			return res, err
		}
		doc, _, err := c.prepareDocLocked(base)
		if err != nil {
			return res, err
		}
		payload, err := c.encodeRecord("i", bson.F("id", doc.MustGet("_id")), bson.F("doc", doc))
		if err != nil {
			return res, err
		}
		if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
			return res, Errf(CodeInternal, "wal append: %v", err)
		}
		if err := c.applyDoc(doc); err != nil {
			return res, err
		}
		res.UpsertedID = doc.MustGet("_id")
		c.opsSinceCheck++
		c.maybeCheckpointLocked()
		return res, nil
	}
	if len(changes) == 0 {
		return res, nil
	}
	payloads := make([][]byte, len(changes))
	for i, ch := range changes {
		b, err := c.encodeRecord("u", bson.F("id", ch.new.MustGet("_id")), bson.F("doc", ch.new))
		if err != nil {
			return res, err
		}
		payloads[i] = b
	}
	if _, err := c.wal.AppendBatch(payloads); err != nil {
		return res, Errf(CodeInternal, "wal append: %v", err)
	}
	for _, ch := range changes {
		if err := c.applyDoc(ch.new); err != nil {
			return res, err
		}
	}
	c.opsSinceCheck += int64(len(changes))
	c.maybeCheckpointLocked()
	return res, nil
}

// UpdateOne updates one document. Pass true to upsert.
func (c *Collection) UpdateOne(filter, update bson.Doc, upsert ...bool) (UpdateResult, error) {
	up := len(upsert) > 0 && upsert[0]
	return c.Update(filter, update, false, up)
}

// UpdateMany updates every matching document. Pass true to upsert.
func (c *Collection) UpdateMany(filter, update bson.Doc, upsert ...bool) (UpdateResult, error) {
	up := len(upsert) > 0 && upsert[0]
	return c.Update(filter, update, true, up)
}

// Delete removes documents. With multi=false it removes at most one.
func (c *Collection) Delete(filter bson.Doc, multi bool) (DeleteResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var res DeleteResult
	if c.closed {
		return res, Errf(CodeOperationFailed, "collection is closed")
	}
	if filter == nil {
		filter = bson.New()
	}
	p, _ := c.choosePlan(filter, nil)
	ids, _ := p.scan(c)
	var keys []string
	for _, key := range ids {
		dp, ok := c.docs[key]
		if !ok {
			continue
		}
		match, err := Matches(filter, *dp)
		if err != nil {
			return res, err
		}
		if match {
			keys = append(keys, key)
			if !multi {
				break
			}
		}
	}
	if len(keys) == 0 {
		return res, nil
	}
	payloads := make([][]byte, len(keys))
	for i, key := range keys {
		id := c.docs[key].MustGet("_id")
		b, err := c.encodeRecord("d", bson.F("id", id))
		if err != nil {
			return res, err
		}
		payloads[i] = b
	}
	if _, err := c.wal.AppendBatch(payloads); err != nil {
		return res, Errf(CodeInternal, "wal append: %v", err)
	}
	for _, key := range keys {
		c.deleteKeyLocked(key)
	}
	res.DeletedCount = int64(len(keys))
	c.opsSinceCheck += int64(len(keys))
	c.maybeCheckpointLocked()
	return res, nil
}

// DeleteOne removes at most one document.
func (c *Collection) DeleteOne(filter bson.Doc) (DeleteResult, error) {
	return c.Delete(filter, false)
}

// DeleteMany removes all matching documents.
func (c *Collection) DeleteMany(filter bson.Doc) (DeleteResult, error) {
	return c.Delete(filter, true)
}

type sortKey struct {
	field string
	dir   int
}

func parseSortSpec(spec bson.Doc) ([]sortKey, error) {
	keys := make([]sortKey, len(spec))
	for i, f := range spec {
		d, ok := intValue(f.Value)
		if !ok || (d != 1 && d != -1) {
			return nil, Errf(CodeBadValue, "sort direction for %q must be 1 or -1", f.Key)
		}
		keys[i] = sortKey{field: f.Key, dir: int(d)}
	}
	return keys, nil
}

func compareSort(keys []sortKey, a, b bson.Doc) int {
	for _, k := range keys {
		vi, _ := bson.Lookup(a, k.field)
		vj, _ := bson.Lookup(b, k.field)
		c := bson.Compare(vi, vj)
		if c != 0 {
			if k.dir == 1 {
				return c
			}
			return -c
		}
	}
	return 0
}

func sortDocs(docs []*bson.Doc, spec bson.Doc) error {
	if len(spec) == 0 {
		return nil
	}
	keys, err := parseSortSpec(spec)
	if err != nil {
		return err
	}
	sort.SliceStable(docs, func(i, j int) bool {
		return compareSort(keys, *docs[i], *docs[j]) < 0
	})
	return nil
}

func sortDocSlice(docs []bson.Doc, spec bson.Doc) error {
	if len(spec) == 0 {
		return nil
	}
	keys, err := parseSortSpec(spec)
	if err != nil {
		return err
	}
	sort.SliceStable(docs, func(i, j int) bool {
		return compareSort(keys, docs[i], docs[j]) < 0
	})
	return nil
}

// Find executes a query and returns matching documents.
func (c *Collection) Find(opts FindOptions) (*FindResult, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.findLocked(opts)
}

func (c *Collection) findLocked(opts FindOptions) (*FindResult, error) {
	if c.closed {
		return nil, Errf(CodeOperationFailed, "collection is closed")
	}
	start := time.Now()
	filter := opts.Filter
	if filter == nil {
		filter = bson.New()
	}
	p, rejected := c.choosePlan(filter, opts.Sort)
	var matched []*bson.Doc
	keysExamined := 0
	docsExamined := 0

	// If the index supplies the requested order and a limit is set, stop the
	// scan as soon as enough documents matched instead of materialising the
	// whole range.
	earlyLimit := p.index != nil && p.sortCover && len(opts.Sort) > 0 &&
		opts.Limit > 0 && p.index.Dirs[0] == 1
	if earlyLimit {
		need := opts.Skip + opts.Limit
		var matchErr error
		p.index.Scan(p.hasLo, p.lo, p.loInc, p.hasHi, p.hi, p.hiInc, p.prefix, func(id string) bool {
			keysExamined++
			dp, ok := c.docs[id]
			if !ok {
				return true
			}
			docsExamined++
			m, err := Matches(filter, *dp)
			if err != nil {
				matchErr = err
				return false
			}
			if m {
				matched = append(matched, dp)
				if int64(len(matched)) >= need {
					return false
				}
			}
			return true
		})
		if matchErr != nil {
			return nil, matchErr
		}
	} else {
		ids, keys := p.scan(c)
		keysExamined = keys
		docsExamined = len(ids)
		matched = make([]*bson.Doc, 0, len(ids))
		for _, key := range ids {
			dp, ok := c.docs[key]
			if !ok {
				continue
			}
			ok, err := Matches(filter, *dp)
			if err != nil {
				return nil, err
			}
			if ok {
				matched = append(matched, dp)
			}
		}
	}
	if len(opts.Sort) > 0 && !earlyLimit {
		if p.sortCover {
			if p.index != nil && p.index.Dirs[0] == -1 && len(matched) > 1 {
				for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
					matched[i], matched[j] = matched[j], matched[i]
				}
			}
		} else if err := sortDocs(matched, opts.Sort); err != nil {
			return nil, err
		}
	}
	if opts.Skip > 0 {
		if int(opts.Skip) >= len(matched) {
			matched = nil
		} else {
			matched = matched[opts.Skip:]
		}
	}
	if opts.Limit > 0 && int64(len(matched)) > opts.Limit {
		matched = matched[:opts.Limit]
	}
	out := make([]bson.Doc, 0, len(matched))
	for _, dp := range matched {
		d, err := Project(*dp, opts.Projection)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	stats := QueryStats{
		KeysExamined:  keysExamined,
		DocsExamined:  docsExamined,
		NReturned:     len(out),
		ExecutionTime: time.Since(start),
		Plan:          p,
		Rejected:      rejected,
	}
	res := &FindResult{Docs: out}
	if opts.Explain {
		res.Explain = &ExplainResult{
			Namespace: c.Namespace(),
			Winning:   p.winningDoc(opts.Sort),
			Rejected:  rejected,
			Stats:     stats,
			IndexUsed: indexName(p),
		}
	}
	return res, nil
}

func indexName(p *queryPlan) string {
	if p.index == nil {
		return ""
	}
	return p.index.Spec.Name
}

// Explain returns an explain document for a query.
func (c *Collection) Explain(filter, sortSpec bson.Doc) (*ExplainResult, error) {
	res, err := c.Find(FindOptions{Filter: filter, Sort: sortSpec, Explain: true})
	if err != nil {
		return nil, err
	}
	return res.Explain, nil
}

// Count returns the number of documents matching filter.
func (c *Collection) Count(filter bson.Doc, skip, limit int64) (int64, error) {
	res, err := c.Find(FindOptions{Filter: filter, Skip: skip, Limit: limit})
	if err != nil {
		return 0, err
	}
	return int64(len(res.Docs)), nil
}

// Distinct returns unique values of key among matching documents.
func (c *Collection) Distinct(key string, filter bson.Doc) ([]any, error) {
	res, err := c.Find(FindOptions{Filter: filter})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []any{}
	for _, d := range res.Docs {
		for _, v := range bson.LookupAll(d, key) {
			k := bson.KeyString(v)
			if !seen[k] {
				seen[k] = true
				out = append(out, v)
			}
		}
	}
	bson.SortValues(out)
	return out, nil
}

// FindAndModify atomically updates or deletes one document and returns it.
func (c *Collection) FindAndModify(opts FindAndModifyOptions) (*FindAndModifyResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res := &FindAndModifyResult{}
	if c.closed {
		return nil, Errf(CodeOperationFailed, "collection is closed")
	}
	filter := opts.Filter
	if filter == nil {
		filter = bson.New()
	}
	p, _ := c.choosePlan(filter, opts.Sort)
	ids, _ := p.scan(c)
	var matched []*bson.Doc
	for _, key := range ids {
		dp, ok := c.docs[key]
		if !ok {
			continue
		}
		ok, err := Matches(filter, *dp)
		if err != nil {
			return nil, err
		}
		if ok {
			matched = append(matched, dp)
		}
	}
	if err := sortDocs(matched, opts.Sort); err != nil {
		return nil, err
	}
	if len(matched) == 0 {
		if !opts.Upsert {
			return res, nil
		}
		if opts.Remove {
			return res, Errf(CodeFailedToParse, "cannot upsert with remove")
		}
		base, err := BuildUpsertDocument(filter, opts.Update)
		if err != nil {
			return nil, err
		}
		doc, _, err := c.prepareDocLocked(base)
		if err != nil {
			return nil, err
		}
		payload, err := c.encodeRecord("i", bson.F("id", doc.MustGet("_id")), bson.F("doc", doc))
		if err != nil {
			return nil, err
		}
		if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
			return nil, Errf(CodeInternal, "wal append: %v", err)
		}
		if err := c.applyDoc(doc); err != nil {
			return nil, err
		}
		res.UpsertedID = doc.MustGet("_id")
		c.opsSinceCheck++
		c.maybeCheckpointLocked()
		if opts.ReturnNew {
			v, err := Project(doc, opts.Projection)
			if err != nil {
				return nil, err
			}
			res.Value = v
		}
		return res, nil
	}
	target := *matched[0]
	key := bson.KeyString(target.MustGet("_id"))
	if opts.Remove {
		payload, err := c.encodeRecord("d", bson.F("id", target.MustGet("_id")))
		if err != nil {
			return nil, err
		}
		if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
			return nil, Errf(CodeInternal, "wal append: %v", err)
		}
		c.deleteKeyLocked(key)
		c.opsSinceCheck++
		c.maybeCheckpointLocked()
		v, err := Project(target, opts.Projection)
		if err != nil {
			return nil, err
		}
		res.Value = v
		res.UpdatedExisting = true
		return res, nil
	}
	if len(opts.Update) == 0 {
		return nil, Errf(CodeFailedToParse, "findAndModify requires an update or remove")
	}
	newDoc, err := ApplyUpdate(target, opts.Update)
	if err != nil {
		return nil, err
	}
	for _, ix := range c.indexes {
		if ix.Spec.Unique && ix.Conflicts(newDoc, key) {
			return nil, duplicateIndexError(c, ix, newDoc)
		}
	}
	payload, err := c.encodeRecord("u", bson.F("id", newDoc.MustGet("_id")), bson.F("doc", newDoc))
	if err != nil {
		return nil, err
	}
	if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
		return nil, Errf(CodeInternal, "wal append: %v", err)
	}
	if err := c.applyDoc(newDoc); err != nil {
		return nil, err
	}
	c.opsSinceCheck++
	c.maybeCheckpointLocked()
	res.UpdatedExisting = true
	pick := target
	if opts.ReturnNew {
		pick = newDoc
	}
	v, err := Project(pick, opts.Projection)
	if err != nil {
		return nil, err
	}
	res.Value = v
	return res, nil
}

// CreateIndex creates an index and returns its name.
func (c *Collection) CreateIndex(spec IndexSpec) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "", Errf(CodeOperationFailed, "collection is closed")
	}
	if len(spec.Keys) == 0 {
		return "", Errf(CodeBadValue, "index keys cannot be empty")
	}
	if spec.Name == "" {
		spec.Name = DefaultIndexName(spec.Keys)
	}
	if strings.ContainsAny(spec.Name, " /\x00") {
		return "", Errf(CodeBadValue, "invalid index name %q", spec.Name)
	}
	if existing, ok := c.indexes[spec.Name]; ok {
		if bson.Compare(existing.Spec.Keys, spec.Keys) == 0 && existing.Spec.Unique == spec.Unique && existing.Spec.Sparse == spec.Sparse {
			return spec.Name, nil
		}
		return "", Errf(CodeIndexOptionsConflict, "index %s already exists with different options", spec.Name)
	}
	for _, existing := range c.indexes {
		if bson.Compare(existing.Spec.Keys, spec.Keys) == 0 {
			return "", Errf(CodeIndexKeySpecsConflict, "index with keys %s already exists with name %s", spec.Keys.String(), existing.Spec.Name)
		}
	}
	for _, f := range spec.Keys {
		d, ok := intValue(f.Value)
		if !ok || (d != 1 && d != -1) {
			return "", Errf(CodeBadValue, "index direction for %q must be 1 or -1", f.Key)
		}
	}
	ix, err := newIndex(spec)
	if err != nil {
		return "", err
	}
	for _, key := range c.order {
		d, ok := c.docs[key]
		if !ok {
			continue
		}
		if spec.Unique && ix.Conflicts(*d, key) {
			return "", Errf(CodeDuplicateKey, "cannot create unique index %s: duplicate key exists", spec.Name)
		}
		ix.insert(*d, key)
	}
	payload, err := c.encodeRecord("ci", bson.F("index", spec.SpecDoc()))
	if err != nil {
		return "", err
	}
	if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
		return "", Errf(CodeInternal, "wal append: %v", err)
	}
	c.indexes[spec.Name] = ix
	c.opsSinceCheck++
	c.maybeCheckpointLocked()
	return spec.Name, nil
}

// DropIndex removes a non-_id index.
func (c *Collection) DropIndex(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Errf(CodeOperationFailed, "collection is closed")
	}
	if name == "_id_" {
		return Errf(CodeBadValue, "cannot drop the _id index")
	}
	if _, ok := c.indexes[name]; !ok {
		return Errf(CodeIndexNotFound, "index not found with name [%s]", name)
	}
	payload, err := c.encodeRecord("di", bson.F("name", name))
	if err != nil {
		return err
	}
	if _, err := c.wal.AppendBatch([][]byte{payload}); err != nil {
		return Errf(CodeInternal, "wal append: %v", err)
	}
	delete(c.indexes, name)
	c.opsSinceCheck++
	c.maybeCheckpointLocked()
	return nil
}

// ListIndexes returns index definitions, _id first.
func (c *Collection) ListIndexes() []IndexInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]IndexInfo, 0, len(c.indexes))
	for _, ix := range c.indexes {
		out = append(out, IndexInfo{Spec: ix.Spec, Entries: ix.count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Spec.Name == "_id_" {
			return true
		}
		if out[j].Spec.Name == "_id_" {
			return false
		}
		return out[i].Spec.Name < out[j].Spec.Name
	})
	return out
}

// Stats returns document and index counts.
func (c *Collection) Stats() (docs int, indexes int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.docs), len(c.indexes)
}

// Checkpoint writes a snapshot and truncates the WAL.
func (c *Collection) Checkpoint() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkpointLocked()
}

func (c *Collection) maybeCheckpointLocked() {
	if c.wal == nil {
		return
	}
	if c.wal.Size() < c.checkpointBytes && c.opsSinceCheck < c.checkpointOps {
		return
	}
	if err := c.checkpointLocked(); err != nil {
		c.checkpointErr = err
	}
}

func (c *Collection) checkpointLocked() error {
	if c.wal == nil {
		return nil
	}
	docs := make([]bson.Doc, 0, len(c.docs))
	for _, key := range c.order {
		if d, ok := c.docs[key]; ok {
			docs = append(docs, *d)
		}
	}
	specs := make([]bson.Doc, 0, len(c.indexes))
	for _, ix := range c.indexes {
		specs = append(specs, ix.Spec.SpecDoc())
	}
	snap := storage.Snapshot{LSN: c.wal.LastLSN(), Docs: docs, Indexes: specs}
	if err := storage.WriteSnapshot(c.snapPath, snap); err != nil {
		return err
	}
	if err := c.wal.Reset(); err != nil {
		return err
	}
	c.opsSinceCheck = 0
	c.checkpointErr = nil
	return nil
}

// CheckpointError reports the last automatic checkpoint failure, if any.
func (c *Collection) CheckpointError() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.checkpointErr
}

func (c *Collection) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	var err error
	if c.wal != nil {
		if cerr := c.checkpointLocked(); cerr != nil {
			err = cerr
		}
		if cerr := c.wal.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	c.closed = true
	return err
}
