package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/storage"
)

func openTestEngine(t *testing.T, sync storage.SyncMode) *Engine {
	t.Helper()
	e, err := Open(Options{Dir: t.TempDir(), Sync: sync, SyncInterval: 5e6, CheckpointOps: 1000000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func testColl(t *testing.T, e *Engine) *Collection {
	t.Helper()
	db, err := e.GetOrCreateDatabase("test")
	if err != nil {
		t.Fatal(err)
	}
	c, err := db.GetOrCreateCollection("docs")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustInsert(t *testing.T, c *Collection, docs ...bson.Doc) {
	t.Helper()
	res, werrs := c.InsertMany(docs, true)
	if len(werrs) > 0 {
		t.Fatalf("insert: %+v", werrs)
	}
	if res.N != len(docs) {
		t.Fatalf("inserted %d of %d", res.N, len(docs))
	}
}

func findIDs(t *testing.T, c *Collection, filter bson.Doc) []any {
	t.Helper()
	res, err := c.Find(FindOptions{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]any, len(res.Docs))
	for i, d := range res.Docs {
		ids[i] = d.MustGet("_id")
	}
	return ids
}

func sameIDSet(got []any, want ...any) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range got {
		seen[bson.KeyString(v)] = true
	}
	for _, v := range want {
		if !seen[bson.KeyString(v)] {
			return false
		}
	}
	return true
}

func sameIDs(got []any, want ...any) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !bson.Equal(got[i], want[i]) {
			return false
		}
	}
	return true
}

func seedDocs(t *testing.T, c *Collection) {
	mustInsert(t, c,
		bson.D(bson.F("_id", int32(1)), bson.F("name", "alice"), bson.F("age", int32(30)), bson.F("tags", bson.Array{"x", "y"}), bson.F("nested", bson.D(bson.F("v", int32(5)))), bson.F("score", 1.5)),
		bson.D(bson.F("_id", int32(2)), bson.F("name", "bob"), bson.F("age", int32(40)), bson.F("tags", bson.Array{"y"}), bson.F("nested", bson.D(bson.F("v", int32(10)))), bson.F("score", 2.5)),
		bson.D(bson.F("_id", int32(3)), bson.F("name", "carol"), bson.F("age", int32(20)), bson.F("tags", bson.Array{}), bson.F("nested", bson.D(bson.F("v", int32(5))))),
	)
}

func TestCRUDBasics(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	seedDocs(t, c)

	if n := len(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$gt", int32(25))))))); n != 2 {
		t.Fatalf("$gt: got %d", n)
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$in", bson.Array{int32(20), int32(40)}))))), int32(2), int32(3)) {
		t.Fatal("$in mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$nin", bson.Array{int32(20)}))))), int32(1), int32(2)) {
		t.Fatal("$nin mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("name", bson.Regex{Pattern: "^A", Options: "i"}))), int32(1)) {
		t.Fatal("regex mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("name", bson.D(bson.F("$regex", "^a"), bson.F("$options", "i"))))), int32(1)) {
		t.Fatal("$regex mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("tags", "y"))), int32(1), int32(2)) {
		t.Fatal("array element equality mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("nested.v", bson.D(bson.F("$gte", int32(5)), bson.F("$lt", int32(10)))))), int32(1), int32(3)) {
		t.Fatal("dotted range mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("score", bson.D(bson.F("$exists", false))))), int32(3)) {
		t.Fatal("$exists mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("$or", bson.Array{bson.D(bson.F("age", int32(20))), bson.D(bson.F("name", "bob"))}))), int32(2), int32(3)) {
		t.Fatal("$or mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("$and", bson.Array{bson.D(bson.F("age", bson.D(bson.F("$gte", int32(20))))), bson.D(bson.F("age", bson.D(bson.F("$lte", int32(30)))))}))), int32(1), int32(3)) {
		t.Fatal("$and mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$ne", int32(30)))))), int32(2), int32(3)) {
		t.Fatal("$ne mismatch")
	}
	if !sameIDs(findIDs(t, c, bson.D()), int32(1), int32(2), int32(3)) {
		t.Fatal("empty filter must match all")
	}

	// Projection, sort, skip, limit.
	res, err := c.Find(FindOptions{
		Projection: bson.D(bson.F("name", int32(1)), bson.F("_id", int32(0))),
		Sort:       bson.D(bson.F("age", int32(-1))),
		Skip:       1,
		Limit:      1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Docs) != 1 {
		t.Fatalf("expected 1 doc, got %d", len(res.Docs))
	}
	if res.Docs[0].String() != `{"name":"alice"}` {
		t.Fatalf("projection/sort/skip/limit: %s", res.Docs[0].String())
	}

	// Exclusion projection.
	res, err = c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(1))), Projection: bson.D(bson.F("tags", int32(0)), bson.F("nested", int32(0)))})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Docs[0].Get("tags"); ok {
		t.Fatal("excluded field present")
	}
	if _, ok := res.Docs[0].Get("nested"); ok {
		t.Fatal("excluded nested field present")
	}

	// Count and distinct.
	n, err := c.Count(bson.D(bson.F("age", bson.D(bson.F("$gte", int32(20))))), 0, 0)
	if err != nil || n != 3 {
		t.Fatalf("count: %d %v", n, err)
	}
	vals, err := c.Distinct("tags", bson.D())
	if err != nil || len(vals) != 2 {
		t.Fatalf("distinct: %v %v", vals, err)
	}
}

func TestInsertGeneratedIDAndDuplicates(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	id, err := c.InsertOne(bson.D(bson.F("x", int32(1))))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := id.(bson.ObjectID); !ok {
		t.Fatalf("expected ObjectID, got %T", id)
	}
	if _, err := c.InsertOne(bson.D(bson.F("_id", id), bson.F("x", int32(2)))); err == nil {
		t.Fatal("expected duplicate _id error")
	} else if AsError(err).Code != CodeDuplicateKey {
		t.Fatalf("wrong code: %v", err)
	}
	// ordered=false should insert the valid docs and report the failures.
	res, werrs := c.InsertMany([]bson.Doc{
		bson.D(bson.F("_id", int32(10))),
		bson.D(bson.F("_id", int32(10))),
		bson.D(bson.F("_id", int32(11))),
	}, false)
	if res.N != 2 || len(werrs) != 1 || werrs[0].Index != 1 || werrs[0].Code != CodeDuplicateKey {
		t.Fatalf("unordered insert result: %+v %+v", res, werrs)
	}
}

func TestUpdateOperators(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	seedDocs(t, c)

	r, err := c.UpdateOne(bson.D(bson.F("_id", int32(1))), bson.D(
		bson.F("$set", bson.D(bson.F("nested.v", int32(50)), bson.F("status", "active"))),
		bson.F("$inc", bson.D(bson.F("age", int32(2)))),
		bson.F("$push", bson.D(bson.F("tags", "z"))),
	))
	if err != nil {
		t.Fatal(err)
	}
	if r.MatchedCount != 1 || r.ModifiedCount != 1 {
		t.Fatalf("update result: %+v", r)
	}
	res, _ := c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(1)))})
	d := res.Docs[0]
	if v, _ := bson.Lookup(d, "nested.v"); !bson.Equal(v, int32(50)) {
		t.Fatalf("$set nested: %v", v)
	}
	if v, _ := d.Get("age"); !bson.Equal(v, int32(32)) {
		t.Fatalf("$inc: %v", v)
	}
	tags, _ := d.Get("tags")
	if len(tags.(bson.Array)) != 3 {
		t.Fatalf("$push: %v", tags)
	}

	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(1))), bson.D(bson.F("$pull", bson.D(bson.F("tags", "x"))))); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(1))), bson.D(bson.F("$unset", bson.D(bson.F("status", ""))))); err != nil {
		t.Fatal(err)
	}
	res, _ = c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(1)))})
	d = res.Docs[0]
	if _, ok := d.Get("status"); ok {
		t.Fatal("$unset failed")
	}
	tags, _ = d.Get("tags")
	if len(tags.(bson.Array)) != 2 || !bson.Equal(tags.(bson.Array)[0], "y") {
		t.Fatalf("$pull failed: %v", tags)
	}

	// Immutable _id.
	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(1))), bson.D(bson.F("$set", bson.D(bson.F("_id", int32(9)))))); err == nil {
		t.Fatal("expected immutable _id error")
	}

	// Multi update touches every match.
	r, err = c.UpdateMany(bson.D(bson.F("age", bson.D(bson.F("$gte", int32(20))))), bson.D(bson.F("$inc", bson.D(bson.F("age", int32(1))))))
	if err != nil {
		t.Fatal(err)
	}
	if r.MatchedCount != 3 || r.ModifiedCount != 3 {
		t.Fatalf("multi update: %+v", r)
	}
}

func TestUpsertAndFindAndModify(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	r, err := c.UpdateOne(bson.D(bson.F("email", "a@x")), bson.D(bson.F("$set", bson.D(bson.F("name", "A")))), true)
	if err != nil {
		t.Fatal(err)
	}
	if r.UpsertedID == nil || r.MatchedCount != 0 {
		t.Fatalf("upsert result: %+v", r)
	}
	res, _ := c.Find(FindOptions{Filter: bson.D(bson.F("email", "a@x")), Projection: bson.D(bson.F("name", int32(1)), bson.F("email", int32(1)))})
	if len(res.Docs) != 1 {
		t.Fatalf("upsert doc missing: %v", res.Docs)
	}
	ud := res.Docs[0]
	for _, f := range []bson.Field{bson.F("_id", r.UpsertedID), bson.F("email", "a@x"), bson.F("name", "A")} {
		if v, ok := ud.Get(f.Key); !ok || !bson.Equal(v, f.Value) {
			t.Fatalf("upsert doc field %s: %v (%s)", f.Key, v, ud.String())
		}
	}

	// Upsert again matches, no new doc.
	r2, err := c.UpdateOne(bson.D(bson.F("email", "a@x")), bson.D(bson.F("$set", bson.D(bson.F("name", "B")))), true)
	if err != nil || r2.MatchedCount != 1 || r2.UpsertedID != nil {
		t.Fatalf("second upsert: %+v %v", r2, err)
	}

	fm, err := c.FindAndModify(FindAndModifyOptions{
		Filter: bson.D(bson.F("email", "a@x")),
		Update: bson.D(bson.F("$inc", bson.D(bson.F("n", int32(1))))),
	})
	if err != nil {
		t.Fatal(err)
	}
	if fm.Value == nil {
		t.Fatal("findAndModify returned nil")
	}
	if _, ok := fm.Value.Get("n"); ok {
		t.Fatalf("findAndModify should return the pre-image without n: %s", fm.Value.String())
	}
	fm, err = c.FindAndModify(FindAndModifyOptions{
		Filter:    bson.D(bson.F("email", "a@x")),
		Update:    bson.D(bson.F("$set", bson.D(bson.F("n", int32(5))))),
		ReturnNew: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := fm.Value.Get("n"); !bson.Equal(v, int32(5)) {
		t.Fatalf("findAndModify new: %v", v)
	}
	fm, err = c.FindAndModify(FindAndModifyOptions{Filter: bson.D(bson.F("email", "a@x")), Remove: true})
	if err != nil || fm.Value == nil {
		t.Fatalf("findAndModify remove: %+v %v", fm, err)
	}
	if n, _ := c.Count(bson.D(), 0, 0); n != 0 {
		t.Fatalf("document not removed, count=%d", n)
	}
	fm, err = c.FindAndModify(FindAndModifyOptions{Filter: bson.D(bson.F("email", "z@x")), Update: bson.D(bson.F("$set", bson.D(bson.F("v", int32(1))))), Upsert: true, ReturnNew: true})
	if err != nil || fm.UpsertedID == nil || fm.Value == nil {
		t.Fatalf("findAndModify upsert: %+v %v", fm, err)
	}
}

func TestIndexesAndExplain(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	seedDocs(t, c)
	if _, err := c.CreateIndex(IndexSpec{Name: "age_1", Keys: bson.D(bson.F("age", int32(1)))}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateIndex(IndexSpec{Name: "age_name", Keys: bson.D(bson.F("age", int32(1)), bson.F("name", int32(1)))}); err != nil {
		t.Fatal(err)
	}

	exp, err := c.Explain(bson.D(bson.F("age", int32(30))), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exp.IndexUsed != "age_1" {
		t.Fatalf("expected age_1, got %q: %s", exp.IndexUsed, exp.ToDoc().String())
	}
	if exp.Stats.KeysExamined == 0 || exp.Stats.DocsExamined != 1 || exp.Stats.NReturned != 1 {
		t.Fatalf("explain stats: %+v", exp.Stats)
	}
	doc := exp.ToDoc()
	qp, _ := doc.Get("queryPlanner")
	win, _ := qp.(bson.Doc).Get("winningPlan")
	stage, _ := win.(bson.Doc).Get("stage")
	if stage != "IXSCAN" {
		t.Fatalf("winning stage: %v", stage)
	}
	if res, err := c.Find(FindOptions{Filter: bson.D(bson.F("age", int32(30))), Explain: true}); err != nil || res.Explain == nil {
		t.Fatalf("find explain: %v", err)
	}

	// Range plan with a bound.
	exp, err = c.Explain(bson.D(bson.F("age", bson.D(bson.F("$gte", int32(25))))), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exp.IndexUsed == "" {
		t.Fatalf("range query should use an index: %s", exp.ToDoc().String())
	}
	if !sameIDs(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$gte", int32(25)))))), int32(1), int32(2)) {
		t.Fatal("indexed range mismatch")
	}

	// Compound index bounds on both fields.
	exp, err = c.Explain(bson.D(bson.F("age", int32(30)), bson.F("name", "alice")), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exp.IndexUsed != "age_name" {
		t.Fatalf("expected compound index, got %q", exp.IndexUsed)
	}
	if exp.Stats.KeysExamined != 1 {
		t.Fatalf("compound keys examined: %d", exp.Stats.KeysExamined)
	}

	// Sort covered by the index should not add a SORT stage.
	exp, err = c.Explain(bson.D(bson.F("age", bson.D(bson.F("$gte", int32(20))))), bson.D(bson.F("age", int32(1))))
	if err != nil {
		t.Fatal(err)
	}
	win, _ = exp.ToDoc().Get("queryPlanner")
	wp, _ := win.(bson.Doc).Get("winningPlan")
	if stage, _ := wp.(bson.Doc).Get("stage"); stage == "SORT" {
		t.Fatalf("index should cover sort: %s", exp.ToDoc().String())
	}

	// Index is maintained on writes.
	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(3))), bson.D(bson.F("$set", bson.D(bson.F("age", int32(35)))))); err != nil {
		t.Fatal(err)
	}
	if !sameIDSet(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$gte", int32(34)))))), int32(2), int32(3)) {
		t.Fatal("index not maintained on update")
	}
	if _, err := c.DeleteOne(bson.D(bson.F("_id", int32(2)))); err != nil {
		t.Fatal(err)
	}
	if n := len(findIDs(t, c, bson.D(bson.F("age", bson.D(bson.F("$gte", int32(34))))))); n != 1 {
		t.Fatalf("index not maintained on delete: %d", n)
	}

	idxs := c.ListIndexes()
	if len(idxs) != 3 || idxs[0].Spec.Name != "_id_" {
		t.Fatalf("list indexes: %+v", idxs)
	}
}

func TestUniqueAndSparseIndexes(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	mustInsert(t, c,
		bson.D(bson.F("_id", int32(1)), bson.F("email", "a@x")),
		bson.D(bson.F("_id", int32(2)), bson.F("email", "b@x")),
		bson.D(bson.F("_id", int32(3))),
	)
	if _, err := c.CreateIndex(IndexSpec{Name: "email_1", Keys: bson.D(bson.F("email", int32(1))), Unique: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.InsertOne(bson.D(bson.F("_id", int32(4)), bson.F("email", "a@x"))); err == nil || AsError(err).Code != CodeDuplicateKey {
		t.Fatalf("expected duplicate key, got %v", err)
	}
	// Missing email conflicts with the null entry in a non-sparse unique index.
	if _, err := c.InsertOne(bson.D(bson.F("_id", int32(5)))); err == nil || AsError(err).Code != CodeDuplicateKey {
		t.Fatalf("expected null duplicate key, got %v", err)
	}
	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(2))), bson.D(bson.F("$set", bson.D(bson.F("email", "a@x"))))); err == nil || AsError(err).Code != CodeDuplicateKey {
		t.Fatalf("expected update duplicate key, got %v", err)
	}

	// Sparse unique index allows many documents without the field.
	c2, _ := e.GetOrCreateDatabase("test")
	s, _ := c2.GetOrCreateCollection("sparse")
	mustInsert(t, s,
		bson.D(bson.F("_id", int32(1)), bson.F("u", "a")),
		bson.D(bson.F("_id", int32(2))),
		bson.D(bson.F("_id", int32(3))),
	)
	if _, err := s.CreateIndex(IndexSpec{Name: "u_1", Keys: bson.D(bson.F("u", int32(1))), Unique: true, Sparse: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertOne(bson.D(bson.F("_id", int32(4)), bson.F("u", "a"))); err == nil {
		t.Fatal("expected sparse unique conflict")
	}
	if _, err := s.InsertOne(bson.D(bson.F("_id", int32(5)))); err != nil {
		t.Fatalf("sparse index should skip missing field: %v", err)
	}
	// Compound unique index: whole-key uniqueness.
	c3, _ := e.GetOrCreateDatabase("test")
	comp, _ := c3.GetOrCreateCollection("compound")
	mustInsert(t, comp,
		bson.D(bson.F("_id", int32(1)), bson.F("a", int32(1)), bson.F("b", int32(1))),
		bson.D(bson.F("_id", int32(2)), bson.F("a", int32(1)), bson.F("b", int32(2))),
	)
	if _, err := comp.CreateIndex(IndexSpec{Name: "a_1_b_1", Keys: bson.D(bson.F("a", int32(1)), bson.F("b", int32(1))), Unique: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := comp.InsertOne(bson.D(bson.F("_id", int32(3)), bson.F("a", int32(1)), bson.F("b", int32(1)))); err == nil || AsError(err).Code != CodeDuplicateKey {
		t.Fatalf("expected compound duplicate key, got %v", err)
	}
	if _, err := comp.InsertOne(bson.D(bson.F("_id", int32(4)), bson.F("a", int32(1)), bson.F("b", int32(3)))); err != nil {
		t.Fatalf("compound unique rejected a distinct key: %v", err)
	}

	infos := s.ListIndexes()
	var entries int
	for _, i := range infos {
		if i.Spec.Name == "u_1" {
			entries = i.Entries
		}
	}
	if entries != 1 {
		t.Fatalf("sparse index entries = %d, want 1", entries)
	}
}

func TestAggregation(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	mustInsert(t, c,
		bson.D(bson.F("_id", int32(1)), bson.F("cust", "a"), bson.F("amount", int32(10)), bson.F("items", bson.Array{"x", "y"})),
		bson.D(bson.F("_id", int32(2)), bson.F("cust", "b"), bson.F("amount", int32(20)), bson.F("items", bson.Array{"y"})),
		bson.D(bson.F("_id", int32(3)), bson.F("cust", "a"), bson.F("amount", int32(5)), bson.F("items", bson.Array{})),
	)
	if _, err := c.CreateIndex(IndexSpec{Name: "cust_1", Keys: bson.D(bson.F("cust", int32(1)))}); err != nil {
		t.Fatal(err)
	}
	docs, err := c.Aggregate([]bson.Doc{
		bson.D(bson.F("$match", bson.D(bson.F("amount", bson.D(bson.F("$gt", int32(0))))))),
		bson.D(bson.F("$group", bson.D(
			bson.F("_id", "$cust"),
			bson.F("total", bson.D(bson.F("$sum", "$amount"))),
			bson.F("avg", bson.D(bson.F("$avg", "$amount"))),
			bson.F("min", bson.D(bson.F("$min", "$amount"))),
			bson.F("max", bson.D(bson.F("$max", "$amount"))),
			bson.F("n", bson.D(bson.F("$count", int32(1)))),
		))),
		bson.D(bson.F("$sort", bson.D(bson.F("total", int32(-1))))),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 {
		t.Fatalf("groups: %d", len(docs))
	}
	if !bson.Equal(docs[0].MustGet("_id"), "b") || !bson.Equal(docs[0].MustGet("total"), int64(20)) {
		t.Fatalf("group 0: %s", docs[0].String())
	}
	if !bson.Equal(docs[1].MustGet("total"), int64(15)) || !bson.Equal(docs[1].MustGet("min"), int32(5)) || !bson.Equal(docs[1].MustGet("max"), int32(10)) || !bson.Equal(docs[1].MustGet("n"), int64(2)) {
		t.Fatalf("group 1: %s", docs[1].String())
	}

	// $unwind + $group + $project + $count + $skip/$limit.
	docs, err = c.Aggregate([]bson.Doc{
		bson.D(bson.F("$unwind", "$items")),
		bson.D(bson.F("$group", bson.D(bson.F("_id", "$items"), bson.F("n", bson.D(bson.F("$sum", int32(1))))))),
		bson.D(bson.F("$project", bson.D(bson.F("_id", int32(0)), bson.F("tag", "$_id"), bson.F("n", int32(1))))),
		bson.D(bson.F("$sort", bson.D(bson.F("tag", int32(1))))),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].String() != `{"tag":"x","n":1}` || docs[1].String() != `{"tag":"y","n":2}` {
		t.Fatalf("unwind pipeline: %v", docs)
	}
	docs, err = c.Aggregate([]bson.Doc{bson.D(bson.F("$count", "n"))})
	if err != nil || len(docs) != 1 || !bson.Equal(docs[0].MustGet("n"), int64(3)) {
		t.Fatalf("$count: %v %v", docs, err)
	}
	docs, err = c.Aggregate([]bson.Doc{bson.D(bson.F("$skip", int32(1))), bson.D(bson.F("$limit", int32(1)))})
	if err != nil || len(docs) != 1 || !bson.Equal(docs[0].MustGet("_id"), int32(2)) {
		t.Fatalf("skip/limit: %v %v", docs, err)
	}
	if _, err := c.Aggregate([]bson.Doc{bson.D(bson.F("$bogus", int32(1)))}); err == nil {
		t.Fatal("expected unsupported stage error")
	}

	// The leading $match must use an index.
	exp, err := c.Explain(bson.D(bson.F("cust", "b")), nil)
	if err != nil || exp.IndexUsed != "cust_1" {
		t.Fatalf("aggregation pushdown index: %+v %v", exp, err)
	}
}

func TestPersistenceReopen(t *testing.T) {
	dir := t.TempDir()
	e, err := Open(Options{Dir: dir, Sync: storage.SyncAlways, CheckpointOps: 1000000})
	if err != nil {
		t.Fatal(err)
	}
	db, _ := e.GetOrCreateDatabase("app")
	c, _ := db.GetOrCreateCollection("users")
	mustInsert(t, c,
		bson.D(bson.F("_id", int32(1)), bson.F("name", "one"), bson.F("score", int32(10))),
		bson.D(bson.F("_id", int32(2)), bson.F("name", "two"), bson.F("score", int32(20))),
	)
	if _, err := c.CreateIndex(IndexSpec{Name: "score_1", Keys: bson.D(bson.F("score", int32(1)))}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(1))), bson.D(bson.F("$set", bson.D(bson.F("name", "one-updated"))))); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DeleteOne(bson.D(bson.F("_id", int32(2)))); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	e2, err := Open(Options{Dir: dir, Sync: storage.SyncAlways})
	if err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	db2, ok := e2.GetDatabase("app")
	if !ok {
		t.Fatal("database lost")
	}
	c2, ok := db2.GetCollection("users")
	if !ok {
		t.Fatal("collection lost")
	}
	res, err := c2.Find(FindOptions{Filter: bson.D()})
	if err != nil || len(res.Docs) != 1 {
		t.Fatalf("docs after reopen: %d %v", len(res.Docs), err)
	}
	if res.Docs[0].MustGet("name") != "one-updated" {
		t.Fatalf("update lost: %s", res.Docs[0].String())
	}
	idx := c2.ListIndexes()
	if len(idx) != 2 {
		t.Fatalf("indexes after reopen: %+v", idx)
	}
	exp, err := c2.Explain(bson.D(bson.F("score", int32(10))), nil)
	if err != nil || exp.IndexUsed != "score_1" {
		t.Fatalf("recovered index not used: %+v %v", exp, err)
	}
}

func TestDropCollectionAndDatabase(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	db, _ := e.GetOrCreateDatabase("dropme")
	c, _ := db.GetOrCreateCollection("c")
	mustInsert(t, c, bson.D(bson.F("_id", int32(1))))
	if err := db.DropCollection("c"); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.GetCollection("c"); ok {
		t.Fatal("collection still present")
	}
	c2, _ := db.GetOrCreateCollection("c2")
	mustInsert(t, c2, bson.D(bson.F("_id", int32(1))))
	if _, err := e.DropDatabase("dropme"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.GetDatabase("dropme"); ok {
		t.Fatal("database still present")
	}
	if _, err := os.Stat(filepath.Join(e.Dir(), "dropme")); !os.IsNotExist(err) {
		t.Fatal("database directory not removed")
	}
}
