package engine

import (
	"fmt"
	"testing"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/storage"
)

func benchColl(b *testing.B, n int) *Collection {
	b.Helper()
	e, err := Open(Options{Dir: b.TempDir(), Sync: storage.SyncNever, CheckpointOps: 1 << 30, CheckpointBytes: 1 << 30})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { e.Close() })
	db, _ := e.GetOrCreateDatabase("bench")
	c, _ := db.GetOrCreateCollection("docs")
	payload := "lithos-payload-"
	docs := make([]bson.Doc, 0, 1000)
	for i := 0; i < n; i++ {
		docs = append(docs, bson.D(
			bson.F("_id", int32(i)),
			bson.F("k", int32(i)),
			bson.F("bucket", int32(i%100)),
			bson.F("payload", payload),
		))
		if len(docs) == 1000 || i == n-1 {
			if _, werrs := c.InsertMany(docs, true); len(werrs) > 0 {
				b.Fatal(werrs)
			}
			docs = docs[:0]
		}
	}
	if _, err := c.CreateIndex(IndexSpec{Name: "k_1", Keys: bson.D(bson.F("k", int32(1)))}); err != nil {
		b.Fatal(err)
	}
	return c
}

func BenchmarkInsertOne(b *testing.B) {
	e, err := Open(Options{Dir: b.TempDir(), Sync: storage.SyncNever, CheckpointOps: 1 << 30, CheckpointBytes: 1 << 30})
	if err != nil {
		b.Fatal(err)
	}
	defer e.Close()
	db, _ := e.GetOrCreateDatabase("bench")
	c, _ := db.GetOrCreateCollection("docs")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.InsertOne(bson.D(bson.F("_id", int32(i)), bson.F("v", i))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFindIndexedEquality(b *testing.B) {
	c := benchColl(b, 20000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Find(FindOptions{Filter: bson.D(bson.F("k", int32(i%20000)))}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFindCollectionScan(b *testing.B) {
	c := benchColl(b, 20000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Find(FindOptions{Filter: bson.D(bson.F("payload", fmt.Sprintf("missing-%d", i)))}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUpdateOne(b *testing.B) {
	c := benchColl(b, 20000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(i%20000))), bson.D(bson.F("$inc", bson.D(bson.F("bucket", int32(1)))))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAggregate(b *testing.B) {
	c := benchColl(b, 20000)
	pipeline := []bson.Doc{
		bson.D(bson.F("$match", bson.D(bson.F("bucket", bson.D(bson.F("$lt", int32(20))))))),
		bson.D(bson.F("$group", bson.D(bson.F("_id", "$bucket"), bson.F("n", bson.D(bson.F("$sum", int32(1))))))),
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Aggregate(pipeline); err != nil {
			b.Fatal(err)
		}
	}
}
