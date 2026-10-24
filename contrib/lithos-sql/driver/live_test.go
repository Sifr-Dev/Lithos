package driver

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Sifr-Dev/lithos-sql/bson"
)

// numericEqual compares a server-returned number with an expected value. The
// server may answer with int32, int64 or float64 for the same logical number,
// so the test compares values rather than Go types.
func numericEqual(v any, want float64) bool {
	f, ok := toFloat(v)
	return ok && f == want
}

// startServer launches a real lithosd on a free port. The test is skipped when
// LITHOSD_BIN is not set, so the unit tests stay runnable without the server.
func startServer(t *testing.T) (addr string, stop func()) {
	t.Helper()
	bin := os.Getenv("LITHOSD_BIN")
	if bin == "" {
		t.Skip("LITHOSD_BIN is not set, skipping the live server test")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	dir := t.TempDir()
	cmd := exec.Command(bin, "-dir", filepath.Join(dir, "data"), "-addr", fmt.Sprintf("127.0.0.1:%d", port), "-sync", "never")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lithosd: %v", err)
	}
	addr = fmt.Sprintf("127.0.0.1:%d", port)

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := Dial(addr)
		if err == nil {
			err = c.Ping("test")
			c.Close()
			if err == nil {
				return addr, func() {
					_ = cmd.Process.Kill()
					_, _ = cmd.Process.Wait()
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	t.Fatalf("lithosd did not become ready on %s", addr)
	return "", nil
}

func TestLiveInsertFindCountDelete(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := Dial(addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	docs := []bson.Doc{
		bson.D(bson.F("name", "a"), bson.F("score", int32(10))),
		bson.D(bson.F("name", "b"), bson.F("score", int32(20))),
		bson.D(bson.F("name", "c"), bson.F("score", int32(30))),
	}
	n, err := c.Insert("test", "people", docs)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if n != 3 {
		t.Errorf("inserted %d, want 3", n)
	}

	got, err := c.Find("test", "people", FindOptions{Sort: bson.D(bson.F("score", int32(1)))})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("found %d documents, want 3", len(got))
	}
	if v, _ := got[0].Get("name"); v != "a" {
		t.Errorf("first name = %v, want a", v)
	}

	filtered, err := c.Find("test", "people", FindOptions{
		Filter: bson.D(bson.F("score", bson.D(bson.F("$gte", int32(20))))),
		Sort:   bson.D(bson.F("score", int32(-1))),
	})
	if err != nil {
		t.Fatalf("find with filter: %v", err)
	}
	if len(filtered) != 2 {
		t.Errorf("filtered count = %d, want 2", len(filtered))
	}
	if v, _ := filtered[0].Get("name"); v != "c" {
		t.Errorf("first filtered name = %v, want c", v)
	}

	count, err := c.Count("test", "people", nil)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}

	removed, err := c.Delete("test", "people", []DeleteStatement{{Filter: bson.D(bson.F("name", "b")), Limit: 1}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if removed != 1 {
		t.Errorf("removed %d, want 1", removed)
	}
	after, err := c.Count("test", "people", nil)
	if err != nil {
		t.Fatalf("count after delete: %v", err)
	}
	if after != 2 {
		t.Errorf("count after delete = %d, want 2", after)
	}
}

func TestLiveUpdate(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := Dial(addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	if _, err := c.Insert("test", "items", []bson.Doc{
		bson.D(bson.F("name", "x"), bson.F("qty", int32(1))),
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	matched, err := c.Update("test", "items", []UpdateStatement{{
		Filter: bson.D(bson.F("name", "x")),
		Update: bson.D(bson.F("$set", bson.D(bson.F("qty", int32(7))))),
		Multi:  true,
	}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if matched != 1 {
		t.Errorf("matched %d, want 1", matched)
	}
	docs, err := c.Find("test", "items", FindOptions{Filter: bson.D(bson.F("name", "x"))})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(docs) != 1 {
		t.Fatalf("found %d, want 1", len(docs))
	}
	if v, _ := docs[0].Get("qty"); !numericEqual(v, 7) {
		t.Errorf("qty = %v (%T), want 7", v, v)
	}
}

func TestLiveCursorDraining(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := Dial(addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	docs := make([]bson.Doc, 250)
	for i := range docs {
		docs[i] = bson.D(bson.F("i", int32(i)))
	}
	if _, err := c.Insert("test", "many", docs); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := c.Find("test", "many", FindOptions{BatchSize: 50})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(got) != 250 {
		t.Errorf("found %d documents, want 250 after draining the cursor", len(got))
	}
}

func TestLiveIndexAndAggregate(t *testing.T) {
	addr, stop := startServer(t)
	defer stop()

	c, err := Dial(addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()

	if _, err := c.Insert("test", "sales", []bson.Doc{
		bson.D(bson.F("region", "north"), bson.F("amount", int32(10))),
		bson.D(bson.F("region", "north"), bson.F("amount", int32(20))),
		bson.D(bson.F("region", "south"), bson.F("amount", int32(5))),
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := c.CreateIndex("test", "sales", "region_1", bson.D(bson.F("region", int32(1))), false, false); err != nil {
		t.Fatalf("create index: %v", err)
	}
	rows, err := c.Aggregate("test", "sales", bson.Array{
		bson.D(bson.F("$group", bson.D(
			bson.F("_id", "$region"),
			bson.F("total", bson.D(bson.F("$sum", "$amount"))),
		))),
		bson.D(bson.F("$sort", bson.D(bson.F("_id", int32(1))))),
	})
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("groups = %d, want 2", len(rows))
	}
	if v, _ := rows[0].Get("total"); !numericEqual(v, 30) {
		t.Errorf("north total = %v (%T), want 30", v, v)
	}
}
