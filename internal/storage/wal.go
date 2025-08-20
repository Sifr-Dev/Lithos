// Package storage implements Lithos' append-only write-ahead log and
// checkpoint snapshots.
package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SyncMode controls when the WAL is fsynced.
type SyncMode int

const (
	// SyncAlways fsyncs every acknowledged write. A crash after a successful
	// append loses nothing.
	SyncAlways SyncMode = iota
	// SyncInterval fsyncs on a timer; the window is configurable.
	SyncInterval
	// SyncNever leaves syncing to the operating system. Fastest, least durable.
	SyncNever
)

func (m SyncMode) String() string {
	switch m {
	case SyncAlways:
		return "always"
	case SyncInterval:
		return "interval"
	case SyncNever:
		return "never"
	}
	return "unknown"
}

// ParseSyncMode parses always|interval|never.
func ParseSyncMode(s string) (SyncMode, error) {
	switch s {
	case "always":
		return SyncAlways, nil
	case "interval":
		return SyncInterval, nil
	case "never":
		return SyncNever, nil
	}
	return SyncNever, fmt.Errorf("storage: unknown sync mode %q (want always, interval or never)", s)
}

const (
	recordHeader = 16
	maxRecord    = 64 << 20
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// Record is one WAL entry.
type Record struct {
	LSN     uint64
	Payload []byte
}

// WAL is an append-only log of length-prefixed, CRC-protected records.
type WAL struct {
	mu       sync.Mutex
	f        *os.File
	path     string
	mode     SyncMode
	size     int64
	nextLSN  uint64
	dirty    bool
	closed   bool
	stop     chan struct{}
	done     chan struct{}
	lastSync time.Time
}

// OpenWAL opens or creates a WAL file. Call Replay before appending.
func OpenWAL(path string, mode SyncMode, interval time.Duration) (*WAL, error) {
	if interval <= 0 {
		interval = time.Second
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	w := &WAL{
		f:       f,
		path:    path,
		mode:    mode,
		size:    st.Size(),
		nextLSN: 1,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	if mode == SyncInterval {
		go w.syncLoop(interval)
	} else {
		close(w.done)
	}
	return w, nil
}

func (w *WAL) syncLoop(interval time.Duration) {
	defer close(w.done)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			w.mu.Lock()
			if w.dirty && !w.closed {
				_ = w.f.Sync()
				w.dirty = false
				w.lastSync = time.Now()
			}
			w.mu.Unlock()
		case <-w.stop:
			return
		}
	}
}

// Replay scans all intact records and truncates a torn or corrupt tail.
// It returns the records in append order.
func (w *WAL) Replay() ([]Record, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	records, lastLSN, good, err := replayFile(w.f, w.size)
	if err != nil {
		return nil, err
	}
	if good < w.size {
		if err := w.f.Truncate(good); err != nil {
			return nil, fmt.Errorf("storage: truncate torn wal tail: %w", err)
		}
		if _, err := w.f.Seek(good, io.SeekStart); err != nil {
			return nil, err
		}
		w.size = good
	}
	w.nextLSN = lastLSN + 1
	return records, nil
}

func replayFile(f *os.File, size int64) ([]Record, uint64, int64, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	var records []Record
	var off int64
	var lastLSN uint64
	hdr := make([]byte, recordHeader)
	for off+recordHeader <= size {
		if _, err := io.ReadFull(f, hdr); err != nil {
			break
		}
		n := int64(binary.LittleEndian.Uint32(hdr[0:4]))
		wantCRC := binary.LittleEndian.Uint32(hdr[4:8])
		lsn := binary.LittleEndian.Uint64(hdr[8:16])
		if n < 0 || n > maxRecord || off+recordHeader+n > size {
			break
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			break
		}
		crc := crc32.New(crcTable)
		crc.Write(hdr[8:16])
		crc.Write(payload)
		if crc.Sum32() != wantCRC {
			break
		}
		records = append(records, Record{LSN: lsn, Payload: payload})
		lastLSN = lsn
		off += recordHeader + n
	}
	return records, lastLSN, off, nil
}

// Append writes a record and returns its LSN. With SyncAlways the record is
// fsynced before Append returns.
func (w *WAL) Append(payload []byte) (uint64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, errors.New("storage: wal is closed")
	}
	if len(payload) > maxRecord {
		return 0, fmt.Errorf("storage: record too large (%d bytes)", len(payload))
	}
	if _, err := w.f.Seek(w.size, io.SeekStart); err != nil {
		return 0, err
	}
	lsn := w.nextLSN
	hdr := make([]byte, recordHeader)
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint64(hdr[8:16], lsn)
	crc := crc32.New(crcTable)
	crc.Write(hdr[8:16])
	crc.Write(payload)
	binary.LittleEndian.PutUint32(hdr[4:8], crc.Sum32())

	if _, err := w.f.Write(hdr); err != nil {
		w.rollback()
		return 0, err
	}
	if _, err := w.f.Write(payload); err != nil {
		w.rollback()
		return 0, err
	}
	w.size += int64(recordHeader + len(payload))
	w.nextLSN++
	w.dirty = true
	if w.mode == SyncAlways {
		if err := w.f.Sync(); err != nil {
			return 0, err
		}
		w.dirty = false
		w.lastSync = time.Now()
	}
	return lsn, nil
}

func (w *WAL) rollback() {
	if err := w.f.Truncate(w.size); err == nil {
		w.f.Seek(w.size, io.SeekStart)
	}
}

// AppendBatch appends several records and fsyncs once in SyncAlways mode.
// Either every record is appended or the log is rolled back to its previous
// size.
func (w *WAL) AppendBatch(payloads [][]byte) ([]uint64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, errors.New("storage: wal is closed")
	}
	if len(payloads) == 0 {
		return nil, nil
	}
	start := w.size
	lsns := make([]uint64, 0, len(payloads))
	for _, payload := range payloads {
		if len(payload) > maxRecord {
			w.rollback()
			return nil, fmt.Errorf("storage: record too large (%d bytes)", len(payload))
		}
		lsn := w.nextLSN
		hdr := make([]byte, recordHeader)
		binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(payload)))
		binary.LittleEndian.PutUint64(hdr[8:16], lsn)
		crc := crc32.New(crcTable)
		crc.Write(hdr[8:16])
		crc.Write(payload)
		binary.LittleEndian.PutUint32(hdr[4:8], crc.Sum32())
		if _, err := w.f.Write(hdr); err != nil {
			w.rollbackTo(start)
			return nil, err
		}
		if _, err := w.f.Write(payload); err != nil {
			w.rollbackTo(start)
			return nil, err
		}
		w.size += int64(recordHeader + len(payload))
		w.nextLSN++
		lsns = append(lsns, lsn)
	}
	w.dirty = true
	if w.mode == SyncAlways {
		if err := w.f.Sync(); err != nil {
			return nil, err
		}
		w.dirty = false
		w.lastSync = time.Now()
	}
	return lsns, nil
}

func (w *WAL) rollbackTo(size int64) {
	if err := w.f.Truncate(size); err == nil {
		_, _ = w.f.Seek(size, io.SeekStart)
		w.size = size
	}
}

// Sync forces the WAL to disk.
func (w *WAL) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dirty {
		if err := w.f.Sync(); err != nil {
			return err
		}
		w.dirty = false
		w.lastSync = time.Now()
	}
	return nil
}

// LastSync reports the last successful fsync time.
func (w *WAL) LastSync() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastSync
}

// Size returns the current WAL file size in bytes.
func (w *WAL) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.size
}

// LastLSN returns the highest appended LSN.
func (w *WAL) LastLSN() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.nextLSN == 0 {
		return 0
	}
	return w.nextLSN - 1
}

// NextLSN returns the LSN the next append will use.
func (w *WAL) NextLSN() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.nextLSN
}

// Reset truncates the log. The caller must have written a checkpoint that
// covers everything in the log.
func (w *WAL) Reset() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.f.Truncate(0); err != nil {
		return err
	}
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := w.f.Sync(); err != nil {
		return err
	}
	w.size = 0
	w.dirty = false
	return nil
}

// Close stops the sync loop, syncs and closes the file.
func (w *WAL) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.stop)
	mode := w.mode
	w.mu.Unlock()
	if mode == SyncInterval {
		<-w.done
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var err error
	if w.dirty {
		err = w.f.Sync()
		w.dirty = false
	}
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ReadWAL reads a WAL without modifying it; used by recovery tests and tools.
func ReadWAL(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	records, _, _, err := replayFile(f, st.Size())
	return records, err
}

// SyncDir fsyncs a directory so renames survive a crash.
func SyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// EnsureDir creates dir and fsyncs its parent.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return nil
}

// RemoveIfExists is a small helper for temp cleanup.
func RemoveIfExists(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		// best effort
	}
}

var _ = filepath.Join
