package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"

	"github.com/Sifr-Dev/Lithos/internal/bson"
)

const snapMagic = "LTHSNAP1"

// Snapshot is a full checkpoint: every live document plus index definitions.
type Snapshot struct {
	LSN     uint64
	Docs    []bson.Doc
	Indexes []bson.Doc
}

type crcWriter struct {
	w io.Writer
	h hash.Hash32
}

func (c *crcWriter) Write(p []byte) (int, error) {
	c.h.Write(p)
	return c.w.Write(p)
}

// WriteSnapshot writes a checkpoint atomically: temp file, fsync, rename,
// directory fsync. A crash leaves either the old snapshot or the new one.
func WriteSnapshot(path string, snap Snapshot) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	cleanup := func() {
		f.Close()
		RemoveIfExists(tmp)
	}
	bw := newBufWriter(f)
	cw := &crcWriter{w: bw, h: crc32.New(crcTable)}

	if _, err := cw.Write([]byte(snapMagic)); err != nil {
		cleanup()
		return err
	}
	var hdr [16]byte
	binary.LittleEndian.PutUint64(hdr[0:8], snap.LSN)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(snap.Docs)))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(len(snap.Indexes)))
	if _, err := cw.Write(hdr[:]); err != nil {
		cleanup()
		return err
	}
	for _, d := range snap.Docs {
		if err := writeSnapDoc(cw, d); err != nil {
			cleanup()
			return fmt.Errorf("snapshot doc: %w", err)
		}
	}
	for _, d := range snap.Indexes {
		if err := writeSnapDoc(cw, d); err != nil {
			cleanup()
			return fmt.Errorf("snapshot index: %w", err)
		}
	}
	sum := cw.h.Sum32()
	if err := bw.Flush(); err != nil {
		cleanup()
		return err
	}
	var crcBuf [4]byte
	binary.LittleEndian.PutUint32(crcBuf[:], sum)
	if _, err := f.Write(crcBuf[:]); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		RemoveIfExists(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		RemoveIfExists(tmp)
		return err
	}
	return SyncDir(dir)
}

// bufio.Writer alias kept local so tests can substitute if needed.
func newBufWriter(w io.Writer) *bufWriter { return &bufWriter{w: w} }

type bufWriter struct {
	w   io.Writer
	buf [64 << 10]byte
	n   int
}

func (b *bufWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		if b.n == len(b.buf) {
			if err := b.Flush(); err != nil {
				return written, err
			}
		}
		c := copy(b.buf[b.n:], p)
		b.n += c
		p = p[c:]
		written += c
	}
	return written, nil
}

func (b *bufWriter) Flush() error {
	if b.n == 0 {
		return nil
	}
	_, err := b.w.Write(b.buf[:b.n])
	b.n = 0
	return err
}

func writeSnapDoc(w io.Writer, d bson.Doc) error {
	b, err := bson.Encode(d)
	if err != nil {
		return err
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(b)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// ReadSnapshot loads and verifies a checkpoint. A missing file returns
// os.ErrNotExist.
func ReadSnapshot(path string) (*Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < len(snapMagic)+16+4 {
		return nil, fmt.Errorf("%w: snapshot too short", bson.ErrInvalid)
	}
	if string(data[:len(snapMagic)]) != snapMagic {
		return nil, fmt.Errorf("%w: bad snapshot magic", bson.ErrInvalid)
	}
	body := data[:len(data)-4]
	want := binary.LittleEndian.Uint32(data[len(data)-4:])
	if crc32.Checksum(body, crcTable) != want {
		return nil, fmt.Errorf("%w: snapshot checksum mismatch", bson.ErrInvalid)
	}
	off := len(snapMagic)
	lsn := binary.LittleEndian.Uint64(body[off : off+8])
	ndocs := int(binary.LittleEndian.Uint32(body[off+8 : off+12]))
	nidx := int(binary.LittleEndian.Uint32(body[off+12 : off+16]))
	off += 16
	readDoc := func() (bson.Doc, error) {
		if off+4 > len(body) {
			return nil, io.ErrUnexpectedEOF
		}
		n := int(binary.LittleEndian.Uint32(body[off : off+4]))
		off += 4
		if n < 5 || off+n > len(body) {
			return nil, fmt.Errorf("%w: bad snapshot record length", bson.ErrInvalid)
		}
		d, err := bson.Decode(body[off : off+n])
		off += n
		return d, err
	}
	snap := &Snapshot{LSN: lsn}
	for i := 0; i < ndocs; i++ {
		d, err := readDoc()
		if err != nil {
			return nil, err
		}
		snap.Docs = append(snap.Docs, d)
	}
	for i := 0; i < nidx; i++ {
		d, err := readDoc()
		if err != nil {
			return nil, err
		}
		snap.Indexes = append(snap.Indexes, d)
	}
	if off != len(body) {
		return nil, fmt.Errorf("%w: %d trailing snapshot bytes", bson.ErrInvalid, len(body)-off)
	}
	return snap, nil
}

// ErrNoSnapshot is returned by tools when a checkpoint does not exist.
var ErrNoSnapshot = errors.New("storage: no snapshot")
