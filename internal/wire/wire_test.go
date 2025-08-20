package wire_test

import (
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Sifr-Dev/Lithos/client"
	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/engine"
	"github.com/Sifr-Dev/Lithos/internal/storage"
	"github.com/Sifr-Dev/Lithos/internal/wire"
)

func startServer(t testing.TB) (*wire.Server, string, *engine.Engine) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	e, err := engine.Open(engine.Options{Dir: dir, Sync: storage.SyncAlways, CheckpointOps: 1000000})
	if err != nil {
		t.Fatal(err)
	}
	s := wire.NewServer(e, t.Logf)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if err := s.Serve(ln); err != nil {
			t.Logf("serve: %v", err)
		}
	}()
	t.Cleanup(func() {
		s.Close()
		e.Close()
	})
	return s, ln.Addr().String(), e
}

func dial(t *testing.T, addr string) *client.Client {
	t.Helper()
	cl, err := client.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl
}

func TestHelloPingAndBuildInfo(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	hello, err := cl.RunCommand("admin", bson.D(bson.F("hello", int32(1))))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := hello.Get("isWritablePrimary"); v != true {
		t.Fatalf("hello: %s", hello.String())
	}
	if v, _ := hello.Get("maxWireVersion"); !bson.Equal(v, int32(13)) {
		t.Fatalf("maxWireVersion: %v", v)
	}
	if err := cl.Ping("admin"); err != nil {
		t.Fatal(err)
	}
	bi, err := cl.RunCommand("admin", bson.D(bson.F("buildInfo", int32(1))))
	if err != nil || !bi.Has("version") {
		t.Fatalf("buildInfo: %v %v", bi, err)
	}
}

func TestCRUDOverWire(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	id, err := cl.InsertOne("app", "users", bson.D(bson.F("name", "ada"), bson.F("age", int32(36))))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := id.(bson.ObjectID); !ok {
		t.Fatalf("generated id type: %T", id)
	}
	if _, err := cl.InsertMany("app", "users", []bson.Doc{
		bson.D(bson.F("_id", int32(2)), bson.F("name", "grace"), bson.F("age", int32(45))),
		bson.D(bson.F("_id", int32(3)), bson.F("name", "linus"), bson.F("age", int32(28))),
	}); err != nil {
		t.Fatal(err)
	}
	docs, err := cl.Find("app", "users", client.FindOptions{Filter: bson.D(bson.F("age", bson.D(bson.F("$gte", int32(30))))), Sort: bson.D(bson.F("age", int32(1)))})
	if err != nil || len(docs) != 2 {
		t.Fatalf("find: %d %v", len(docs), err)
	}
	if docs[0].MustGet("name") != "ada" || docs[1].MustGet("name") != "grace" {
		t.Fatalf("find order: %v", docs)
	}
	one, err := cl.FindOne("app", "users", bson.D(bson.F("name", "grace")))
	if err != nil || one == nil || !bson.Equal(one.MustGet("_id"), int32(2)) {
		t.Fatalf("findOne: %v %v", one, err)
	}
	ur, err := cl.UpdateOne("app", "users", bson.D(bson.F("_id", int32(2))), bson.D(bson.F("$inc", bson.D(bson.F("age", int32(1))))))
	if err != nil || ur.Matched != 1 || ur.Modified != 1 {
		t.Fatalf("update: %+v %v", ur, err)
	}
	ur, err = cl.Upsert("app", "users", bson.D(bson.F("name", "margaret")), bson.D(bson.F("$set", bson.D(bson.F("age", int32(60))))))
	if err != nil || ur.Upserted == nil {
		t.Fatalf("upsert: %+v %v", ur, err)
	}
	n, err := cl.Count("app", "users", bson.D())
	if err != nil || n != 4 {
		t.Fatalf("count: %d %v", n, err)
	}
	vals, err := cl.Distinct("app", "users", "name", bson.D())
	if err != nil || len(vals) != 4 {
		t.Fatalf("distinct: %v %v", vals, err)
	}
	fm, err := cl.FindAndModify("app", "users", client.FindAndModifyOptions{
		Filter: bson.D(bson.F("name", "linus")),
		Update: bson.D(bson.F("$set", bson.D(bson.F("active", true)))),
	})
	if err != nil || fm.Value == nil || fm.Value.Has("active") {
		t.Fatalf("findAndModify pre-image: %+v %v", fm, err)
	}
	del, err := cl.DeleteMany("app", "users", bson.D(bson.F("age", bson.D(bson.F("$lt", int32(30))))))
	if err != nil || del != 1 {
		t.Fatalf("delete: %d %v", del, err)
	}
	if n, _ := cl.Count("app", "users", bson.D()); n != 3 {
		t.Fatalf("count after delete: %d", n)
	}
}

func TestCursorBatchingAndKill(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	docs := make([]bson.Doc, 25)
	for i := 0; i < 25; i++ {
		docs[i] = bson.D(bson.F("_id", int32(i)), bson.F("n", int32(i)))
	}
	if _, err := cl.InsertMany("cur", "docs", docs); err != nil {
		t.Fatal(err)
	}
	reply, err := cl.RunCommand("cur", bson.D(
		bson.F("find", "docs"),
		bson.F("batchSize", int32(10)),
		bson.F("sort", bson.D(bson.F("_id", int32(1)))),
	))
	if err != nil {
		t.Fatal(err)
	}
	cur := mustDoc(t, reply, "cursor")
	first := mustArray(t, cur, "firstBatch")
	if len(first) != 10 {
		t.Fatalf("first batch: %d", len(first))
	}
	id := mustInt(t, cur, "id")
	if id == 0 {
		t.Fatal("expected a live cursor")
	}
	reply, err = cl.RunCommand("cur", bson.D(bson.F("getMore", id), bson.F("collection", "docs"), bson.F("batchSize", int32(10))))
	if err != nil {
		t.Fatal(err)
	}
	cur = mustDoc(t, reply, "cursor")
	if got := len(mustArray(t, cur, "nextBatch")); got != 10 {
		t.Fatalf("second batch: %d", got)
	}
	if mustInt(t, cur, "id") != id {
		t.Fatal("cursor id changed")
	}
	reply, err = cl.RunCommand("cur", bson.D(bson.F("getMore", id), bson.F("collection", "docs"), bson.F("batchSize", int32(10))))
	if err != nil {
		t.Fatal(err)
	}
	cur = mustDoc(t, reply, "cursor")
	if got := len(mustArray(t, cur, "nextBatch")); got != 5 {
		t.Fatalf("final batch: %d", got)
	}
	if mustInt(t, cur, "id") != 0 {
		t.Fatal("cursor not closed after exhaustion")
	}

	// Kill an open cursor, then getMore must fail with code 43.
	reply, err = cl.RunCommand("cur", bson.D(bson.F("find", "docs"), bson.F("batchSize", int32(5))))
	if err != nil {
		t.Fatal(err)
	}
	id = mustInt(t, mustDoc(t, reply, "cursor"), "id")
	if id == 0 {
		t.Fatal("no cursor to kill")
	}
	reply, err = cl.RunCommand("cur", bson.D(bson.F("killCursors", "docs"), bson.F("cursors", bson.Array{id})))
	if err != nil {
		t.Fatal(err)
	}
	if killed := mustArray(t, reply, "cursorsKilled"); len(killed) != 1 {
		t.Fatalf("killed: %v", killed)
	}
	_, err = cl.RunCommand("cur", bson.D(bson.F("getMore", id), bson.F("collection", "docs")))
	if ce, ok := err.(*client.CommandError); !ok || ce.Code != 43 {
		t.Fatalf("getMore after kill: %v", err)
	}
}

func TestIndexesAndExplainOverWire(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	if _, err := cl.InsertMany("idx", "people", []bson.Doc{
		bson.D(bson.F("_id", int32(1)), bson.F("age", int32(20)), bson.F("email", "a@x")),
		bson.D(bson.F("_id", int32(2)), bson.F("age", int32(30)), bson.F("email", "b@x")),
	}); err != nil {
		t.Fatal(err)
	}
	if err := cl.CreateIndex("idx", "people", "age_1", bson.D(bson.F("age", int32(1))), false, false); err != nil {
		t.Fatal(err)
	}
	if err := cl.CreateIndex("idx", "people", "email_1", bson.D(bson.F("email", int32(1))), true, false); err != nil {
		t.Fatal(err)
	}
	idx, err := cl.ListIndexes("idx", "people")
	if err != nil || len(idx) != 3 {
		t.Fatalf("listIndexes: %d %v", len(idx), err)
	}
	reply, err := cl.RunCommand("idx", bson.D(
		bson.F("explain", bson.D(
			bson.F("find", "people"),
			bson.F("filter", bson.D(bson.F("age", int32(30)))),
		)),
	))
	if err != nil {
		t.Fatal(err)
	}
	qp := mustDoc(t, reply, "queryPlanner")
	wp := mustDoc(t, qp, "winningPlan")
	if wp.MustGet("stage") != "IXSCAN" || wp.MustGet("indexName") != "age_1" {
		t.Fatalf("explain plan: %s", wp.String())
	}
	stats := mustDoc(t, reply, "executionStats")
	if mustInt(t, stats, "keysExamined") != 1 {
		t.Fatalf("explain stats: %s", stats.String())
	}

	// Duplicate key surfaces as a write error.
	_, err = cl.InsertOne("idx", "people", bson.D(bson.F("_id", int32(3)), bson.F("email", "a@x")))
	if ce, ok := err.(*client.CommandError); !ok || ce.Code != 11000 {
		t.Fatalf("duplicate key error: %v", err)
	}
}

func TestAggregationOverWire(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	if _, err := cl.InsertMany("agg", "sales", []bson.Doc{
		bson.D(bson.F("_id", int32(1)), bson.F("region", "eu"), bson.F("amount", int32(10))),
		bson.D(bson.F("_id", int32(2)), bson.F("region", "us"), bson.F("amount", int32(20))),
		bson.D(bson.F("_id", int32(3)), bson.F("region", "eu"), bson.F("amount", int32(5))),
	}); err != nil {
		t.Fatal(err)
	}
	docs, err := cl.Aggregate("agg", "sales", []bson.Doc{
		bson.D(bson.F("$group", bson.D(
			bson.F("_id", "$region"),
			bson.F("total", bson.D(bson.F("$sum", "$amount"))),
			bson.F("n", bson.D(bson.F("$count", int32(1)))),
		))),
		bson.D(bson.F("$sort", bson.D(bson.F("_id", int32(1))))),
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].MustGet("_id") != "eu" || !bson.Equal(docs[0].MustGet("total"), int64(15)) {
		t.Fatalf("aggregation: %v", docs)
	}
	if !bson.Equal(docs[1].MustGet("n"), int64(1)) {
		t.Fatalf("aggregation count: %v", docs[1])
	}
}

func TestWireErrorCodes(t *testing.T) {
	_, addr, _ := startServer(t)
	cl := dial(t, addr)
	_, err := cl.RunCommand("app", bson.D(bson.F("nonsense", int32(1))))
	if ce, ok := err.(*client.CommandError); !ok || ce.Code != 59 {
		t.Fatalf("unknown command: %v", err)
	}
	if _, err := cl.InsertOne("app", "users", bson.D(bson.F("name", "x"))); err != nil {
		t.Fatal(err)
	}
	_, err = cl.Find("app", "users", client.FindOptions{Filter: bson.D(bson.F("name", bson.D(bson.F("$regex", "["))))})
	if ce, ok := err.(*client.CommandError); !ok || ce.Code != 2 {
		t.Fatalf("bad regex: %v", err)
	}
	if err := cl.DropCollection("app", "missing"); err == nil {
		t.Fatal("expected namespace not found")
	} else if ce, ok := err.(*client.CommandError); !ok || ce.Code != 26 {
		t.Fatalf("drop missing: %v", err)
	}
	if _, err := cl.ListIndexes("app", "missing"); err == nil {
		t.Fatal("expected namespace not found for listIndexes")
	}

	// Mixed projection.
	_, err = cl.RunCommand("app", bson.D(
		bson.F("find", "users"),
		bson.F("projection", bson.D(bson.F("a", int32(1)), bson.F("b", int32(0)))),
	))
	if ce, ok := err.(*client.CommandError); !ok || ce.Code != 31254 {
		t.Fatalf("mixed projection: %v", err)
	}
}

// TestRawDocumentSequence builds an OP_MSG by hand with a kind-1 document
// sequence, which exercises framing independently of the Go client.
func TestRawDocumentSequence(t *testing.T) {
	_, addr, _ := startServer(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	body, _ := bson.Encode(bson.D(bson.F("insert", "raw"), bson.F("$db", "rawdb")))
	doc, _ := bson.Encode(bson.D(bson.F("_id", int32(1)), bson.F("v", "a")))
	seqBody := make([]byte, 0, 64)
	seqBody = append(seqBody, []byte("documents")...)
	seqBody = append(seqBody, 0)
	seqBody = append(seqBody, doc...)
	seqSize := uint32(4 + len(seqBody))
	msg := make([]byte, 0, 16+4+1+len(body)+1+int(seqSize))
	hdr := make([]byte, 16)
	msg = append(msg, hdr...) // placeholder
	flags := make([]byte, 4)
	binary.LittleEndian.PutUint32(flags, 0)
	msg = append(msg, flags...)
	msg = append(msg, 0) // kind 0
	msg = append(msg, body...)
	msg = append(msg, 1) // kind 1
	var sz [4]byte
	binary.LittleEndian.PutUint32(sz[:], seqSize)
	msg = append(msg, sz[:]...)
	msg = append(msg, seqBody...)
	binary.LittleEndian.PutUint32(msg[0:4], uint32(len(msg)))
	binary.LittleEndian.PutUint32(msg[4:8], 7) // requestID
	binary.LittleEndian.PutUint32(msg[8:12], 0)
	binary.LittleEndian.PutUint32(msg[12:16], wire.OpMsg)
	if _, err := conn.Write(msg); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reply, err := wire.ReadMessage(conn)
	if err != nil {
		t.Fatal(err)
	}
	if reply.ResponseTo != 7 {
		t.Fatalf("responseTo = %d want 7", reply.ResponseTo)
	}
	if n := mustInt(t, reply.Body, "n"); n != 1 {
		t.Fatalf("raw insert n=%d body=%s", n, reply.Body.String())
	}
	// Verify through the typed client that the document landed.
	cl := dial(t, addr)
	one, err := cl.FindOne("rawdb", "raw", bson.D(bson.F("_id", int32(1))))
	if err != nil || one == nil || one.MustGet("v") != "a" {
		t.Fatalf("raw insert not visible: %v %v", one, err)
	}
}

func TestConcurrentClients(t *testing.T) {
	_, addr, _ := startServer(t)
	const clients = 6
	var wg sync.WaitGroup
	errCh := make(chan error, clients)
	for c := 0; c < clients; c++ {
		c := c
		wg.Add(1)
		go func() {
			defer wg.Done()
			cl, err := client.Dial(addr)
			if err != nil {
				errCh <- err
				return
			}
			defer cl.Close()
			for i := 0; i < 50; i++ {
				if _, err := cl.InsertOne("conc", "docs", bson.D(bson.F("c", int32(c)), bson.F("i", int32(i)))); err != nil {
					errCh <- err
					return
				}
				if _, err := cl.Count("conc", "docs", bson.D()); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	cl := dial(t, addr)
	n, err := cl.Count("conc", "docs", bson.D())
	if err != nil || n != clients*50 {
		t.Fatalf("concurrent insert count: %d %v", n, err)
	}
}

func mustDoc(t *testing.T, d bson.Doc, key string) bson.Doc {
	t.Helper()
	v, ok := d.Get(key)
	if !ok {
		t.Fatalf("missing %q in %s", key, d.String())
	}
	v2, ok := v.(bson.Doc)
	if !ok {
		t.Fatalf("%q is not a document: %T", key, v)
	}
	return v2
}

func mustArray(t *testing.T, d bson.Doc, key string) bson.Array {
	t.Helper()
	v, ok := d.Get(key)
	if !ok {
		t.Fatalf("missing %q in %s", key, d.String())
	}
	a, ok := v.(bson.Array)
	if !ok {
		t.Fatalf("%q is not an array: %T", key, v)
	}
	return a
}

func mustInt(t *testing.T, d bson.Doc, key string) int64 {
	t.Helper()
	v, ok := d.Get(key)
	if !ok {
		t.Fatalf("missing %q in %s", key, d.String())
	}
	switch x := v.(type) {
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	}
	t.Fatalf("%q is not numeric: %T", key, v)
	return 0
}

var _ = fmt.Sprintf
