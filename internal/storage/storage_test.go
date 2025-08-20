package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

func TestWALAppendReplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.wal")
	w, err := OpenWAL(path, SyncAlways, 0)
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{[]byte("one"), []byte("two"), []byte("three")}
	for _, p := range payloads {
		if _, err := w.Append(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	recs, err := ReadWAL(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(payloads) {
		t.Fatalf("got %d records", len(recs))
	}
	for i, r := range recs {
		if string(r.Payload) != string(payloads[i]) {
			t.Fatalf("record %d: %q", i, r.Payload)
		}
		if r.LSN != uint64(i+1) {
			t.Fatalf("record %d: lsn %d", i, r.LSN)
		}
	}
}

func TestWALReplayTruncatesTornTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.wal")
	w, _ := OpenWAL(path, SyncAlways, 0)
	w.Append([]byte("keep-1"))
	w.Append([]byte("keep-2"))
	w.Close()

	st, _ := os.Stat(path)
	good := st.Size()
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	// Simulate a torn final record: header claiming 100 bytes, no payload.
	f.Write([]byte{100, 0, 0, 0, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3})
	f.Close()

	w2, err := OpenWAL(path, SyncAlways, 0)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := w2.Replay()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("expected 2 intact records, got %d", len(recs))
	}
	if w2.Size() != good {
		t.Fatalf("torn tail not truncated: size %d want %d", w2.Size(), good)
	}
	// The WAL must be appendable after truncation and the LSN must continue.
	lsn, err := w2.Append([]byte("after"))
	if err != nil {
		t.Fatal(err)
	}
	if lsn != 3 {
		t.Fatalf("lsn after recovery = %d, want 3", lsn)
	}
	w2.Close()
}

func TestWALDetectsCorruptCRCTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.wal")
	w, _ := OpenWAL(path, SyncAlways, 0)
	w.Append([]byte("good"))
	w.Append([]byte("corrupt-me"))
	w.Close()

	data, _ := os.ReadFile(path)
	data[len(data)-1] ^= 0xff
	os.WriteFile(path, data, 0o644)

	recs, err := ReadWAL(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("expected only the intact record, got %d", len(recs))
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.snap")
	docs := []bson.Doc{
		bson.D(bson.F("_id", bson.NewObjectID()), bson.F("n", 1)),
		bson.D(bson.F("_id", bson.NewObjectID()), bson.F("n", 2)),
		bson.D(bson.F("_id", bson.NewObjectID()), bson.F("nested", bson.D(bson.F("x", "y")))),
	}
	idx := []bson.Doc{bson.D(bson.F("name", "_id_"), bson.F("key", bson.D(bson.F("_id", 1))), bson.F("unique", true))}
	if err := WriteSnapshot(path, Snapshot{LSN: 42, Docs: docs, Indexes: idx}); err != nil {
		t.Fatal(err)
	}
	snap, err := ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LSN != 42 || len(snap.Docs) != 3 || len(snap.Indexes) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if c := bson.Compare(snap.Docs[2], docs[2]); c != 0 {
		t.Fatal("nested doc changed in snapshot")
	}

	// Corruption must be detected.
	data, _ := os.ReadFile(path)
	data[20] ^= 0xff
	os.WriteFile(path, data, 0o644)
	if _, err := ReadSnapshot(path); err == nil {
		t.Fatal("expected checksum error")
	}
}

func TestSnapshotOverwriteLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.snap")
	s1 := Snapshot{LSN: 1, Docs: []bson.Doc{bson.D(bson.F("_id", 1))}}
	s2 := Snapshot{LSN: 2, Docs: []bson.Doc{bson.D(bson.F("_id", 2))}}
	if err := WriteSnapshot(path, s1); err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(path, s2); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temp snapshot file left behind")
	}
	snap, err := ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LSN != 2 {
		t.Fatalf("snapshot not replaced: lsn %d", snap.LSN)
	}
}

func TestWALIntervalSync(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.wal")
	w, err := OpenWAL(path, SyncInterval, 10*1e6) // 10ms
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Append([]byte("x")); err != nil {
		t.Fatal(err)
	}
	// Close must flush; ReadWAL verifies the record is readable.
	w.Close()
	recs, err := ReadWAL(path)
	if err != nil || len(recs) != 1 {
		t.Fatalf("interval wal: %v %d", err, len(recs))
	}
	if err := w.Close(); err != nil {
		t.Fatalf("double close: %v", err)
	}
}
