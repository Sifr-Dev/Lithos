package wire_test

import (
	"testing"

	"github.com/Sifr-Dev/Lithos/client"
	"github.com/Sifr-Dev/Lithos/internal/bson"
)

func BenchmarkPing(b *testing.B) {
	_, addr, _ := startServer(b)
	cl, err := client.Dial(addr)
	if err != nil {
		b.Fatal(err)
	}
	defer cl.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := cl.Ping("admin"); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkFindEquality(b *testing.B) {
	_, addr, _ := startServer(b)
	cl, _ := client.Dial(addr)
	defer cl.Close()
	docs := make([]bson.Doc, 1000)
	for i := range docs {
		docs[i] = bson.D(bson.F("_id", int32(i)), bson.F("k", int32(i)))
	}
	if _, err := cl.InsertMany("b", "c", docs); err != nil {
		b.Fatal(err)
	}
	if err := cl.CreateIndex("b", "c", "k_1", bson.D(bson.F("k", int32(1))), false, false); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := cl.Find("b", "c", client.FindOptions{Filter: bson.D(bson.F("k", int32(i%1000)))}); err != nil {
			b.Fatal(err)
		}
	}
}
