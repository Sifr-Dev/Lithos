package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/storage"
)

// TestCrashHelper is executed in a child process by the crash tests. It exits
// with os.Exit(0) on purpose: no deferred Close, no checkpoints unless asked.
func TestCrashHelper(t *testing.T) {
	dir := os.Getenv("LITHOS_CRASH_DIR")
	if dir == "" {
		t.Skip("crash helper")
	}
	mode := os.Getenv("LITHOS_CRASH_MODE")
	e, err := Open(Options{Dir: dir, Sync: storage.SyncAlways, CheckpointOps: 1000000, CheckpointBytes: 1 << 30})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	db, err := e.GetOrCreateDatabase("crash")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	c, err := db.GetOrCreateCollection("docs")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if mode == "wal" {
		docs := make([]bson.Doc, 200)
		for i := 0; i < 200; i++ {
			docs[i] = bson.D(bson.F("_id", int32(i)), bson.F("n", int32(i)))
		}
		if _, werrs := c.InsertMany(docs, true); len(werrs) > 0 {
			fmt.Fprintln(os.Stderr, werrs)
			os.Exit(2)
		}
		os.Exit(0)
	}
	docs := make([]bson.Doc, 100)
	for i := 0; i < 100; i++ {
		docs[i] = bson.D(bson.F("_id", int32(i+1)), bson.F("value", int32(i+1)))
	}
	if _, werrs := c.InsertMany(docs, true); len(werrs) > 0 {
		fmt.Fprintln(os.Stderr, werrs)
		os.Exit(2)
	}
	if _, err := c.CreateIndex(IndexSpec{Name: "value_1", Keys: bson.D(bson.F("value", int32(1)))}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for i := 1; i <= 20; i++ {
		if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(i))), bson.D(bson.F("$inc", bson.D(bson.F("value", int32(1000)))))); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if _, err := c.DeleteMany(bson.D(bson.F("_id", bson.D(bson.F("$gte", int32(90)))))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	// Checkpoint, then write more WAL records after it.
	if err := c.Checkpoint(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	docs = make([]bson.Doc, 50)
	for i := 0; i < 50; i++ {
		docs[i] = bson.D(bson.F("_id", int32(101+i)), bson.F("value", int32(101+i)))
	}
	if _, werrs := c.InsertMany(docs, true); len(werrs) > 0 {
		fmt.Fprintln(os.Stderr, werrs)
		os.Exit(2)
	}
	for i := 21; i <= 30; i++ {
		if _, err := c.UpdateOne(bson.D(bson.F("_id", int32(i))), bson.D(bson.F("$set", bson.D(bson.F("tag", "post"))))); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if _, err := c.DeleteMany(bson.D(bson.F("_id", bson.D(bson.F("$gte", int32(40)), bson.F("$lte", int32(45)))))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func runCrashHelper(t *testing.T, dir, mode string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestCrashHelper")
	cmd.Env = append(os.Environ(), "LITHOS_CRASH_DIR="+dir, "LITHOS_CRASH_MODE="+mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("crash helper failed: %v\n%s", err, out)
	}
}

func TestCrashRecoveryAfterCheckpoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	runCrashHelper(t, dir, "checkpoint")

	e, err := Open(Options{Dir: dir, Sync: storage.SyncAlways})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	db, ok := e.GetDatabase("crash")
	if !ok {
		t.Fatal("database missing after recovery")
	}
	c, ok := db.GetCollection("docs")
	if !ok {
		t.Fatal("collection missing after recovery")
	}
	n, err := c.Count(bson.D(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 133 {
		t.Fatalf("document count after recovery = %d, want 133", n)
	}
	res, err := c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(5)))})
	if err != nil || len(res.Docs) != 1 {
		t.Fatalf("id 5: %v %v", res, err)
	}
	if v, _ := res.Docs[0].Get("value"); !bson.Equal(v, int32(1005)) {
		t.Fatalf("pre-checkpoint update lost: %v", v)
	}
	res, _ = c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(25)))})
	if len(res.Docs) != 1 || res.Docs[0].MustGet("tag") != "post" {
		t.Fatalf("post-checkpoint update lost: %s", res.Docs[0].String())
	}
	for _, id := range []int32{42, 95} {
		r, _ := c.Find(FindOptions{Filter: bson.D(bson.F("_id", id))})
		if len(r.Docs) != 0 {
			t.Fatalf("deleted id %d resurrected", id)
		}
	}
	res, _ = c.Find(FindOptions{Filter: bson.D(bson.F("_id", int32(149)))})
	if len(res.Docs) != 1 {
		t.Fatal("post-checkpoint insert lost")
	}

	// The recovered index must exist and be usable.
	exp, err := c.Explain(bson.D(bson.F("value", int32(103))), nil)
	if err != nil {
		t.Fatal(err)
	}
	if exp.IndexUsed != "value_1" {
		t.Fatalf("recovered index not used: %s", exp.ToDoc().String())
	}
	// Writes must continue after recovery.
	if _, err := c.InsertOne(bson.D(bson.F("_id", int32(900)), bson.F("value", int32(900)))); err != nil {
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
	db2, _ := e2.GetDatabase("crash")
	c2, _ := db2.GetCollection("docs")
	if got, _ := c2.Count(bson.D(), 0, 0); got != 134 {
		t.Fatalf("count after second reopen = %d", got)
	}
}

func TestCrashRecoveryWALOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	runCrashHelper(t, dir, "wal")

	// Simulate a torn tail after the crash.
	walPath := filepath.Join(dir, "crash", "docs", "data.wal")
	st, err := os.Stat(walPath)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(walPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte{200, 0, 0, 0, 9, 9, 9, 9, 1, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3})
	f.Close()

	e, err := Open(Options{Dir: dir, Sync: storage.SyncAlways})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	db, _ := e.GetDatabase("crash")
	c, _ := db.GetCollection("docs")
	if c == nil {
		t.Fatal("collection missing")
	}
	n, _ := c.Count(bson.D(), 0, 0)
	if n != 200 {
		t.Fatalf("count after torn-tail recovery = %d, want 200", n)
	}
	st2, err := os.Stat(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if st2.Size() != st.Size() {
		t.Fatalf("torn tail was not truncated: size %d, was %d", st2.Size(), st.Size())
	}
}

func TestConcurrentReadersWriters(t *testing.T) {
	e := openTestEngine(t, storage.SyncAlways)
	c := testColl(t, e)
	const writers = 8
	const perWriter = 100
	var wg sync.WaitGroup
	errCh := make(chan error, writers*3)
	for w := 0; w < writers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			docs := make([]bson.Doc, perWriter)
			for i := 0; i < perWriter; i++ {
				docs[i] = bson.D(
					bson.F("_id", int32(w*perWriter+i)),
					bson.F("writer", int32(w)),
					bson.F("n", int32(i)),
				)
			}
			if _, werrs := c.InsertMany(docs, true); len(werrs) > 0 {
				errCh <- fmt.Errorf("insert: %+v", werrs)
			}
		}()
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if _, err := c.Find(FindOptions{Filter: bson.D(bson.F("n", bson.D(bson.F("$gte", int32(i%50)))))}); err != nil {
					errCh <- err
					return
				}
				if _, err := c.Count(bson.D(), 0, 0); err != nil {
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
	n, _ := c.Count(bson.D(), 0, 0)
	if n != writers*perWriter {
		t.Fatalf("count after concurrent inserts = %d", n)
	}

	// Concurrent disjoint updates and deletes.
	errCh = make(chan error, writers)
	for w := 0; w < writers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				id := int32(w*perWriter + i)
				if _, err := c.UpdateOne(bson.D(bson.F("_id", id)), bson.D(bson.F("$inc", bson.D(bson.F("n", int32(1)))))); err != nil {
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
	res, err := c.Find(FindOptions{Filter: bson.D(bson.F("writer", int32(0)), bson.F("n", int32(1)))})
	if err != nil || len(res.Docs) != 1 {
		t.Fatalf("concurrent update check: %d %v", len(res.Docs), err)
	}
}
