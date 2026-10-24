// Package driver is a minimal Lithos client that speaks OP_MSG directly. It
// exists because the packages inside the Lithos module are internal, so a
// separate program cannot import them. The command names and reply shapes here
// follow what a Lithos server accepts: insert, find, update, delete, count,
// aggregate, createIndexes, drop and getMore.
package driver

import (
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"github.com/Sifr-Dev/lithos-sql/bson"
	"github.com/Sifr-Dev/lithos-sql/wire"
)

// Conn is one connection to a Lithos server.
type Conn struct {
	conn   net.Conn
	nextID int32
}

// Dial connects to a Lithos server.
func Dial(addr string) (*Conn, error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return &Conn{conn: c}, nil
}

// Close closes the connection.
func (c *Conn) Close() error { return c.conn.Close() }

// RunCommand sends one command and returns the reply document. A reply with
// ok != 1 is returned as an error carrying the server's errmsg.
func (c *Conn) RunCommand(db string, cmd bson.Doc) (bson.Doc, error) {
	id := atomic.AddInt32(&c.nextID, 1)
	body := cmd.Set("$db", db)
	raw, err := wire.Encode(id, body)
	if err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(raw); err != nil {
		return nil, err
	}
	if err := c.conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return nil, err
	}
	msg, err := wire.Decode(c.conn)
	if err != nil {
		return nil, err
	}
	if ok, present := msg.Body.Get("ok"); present {
		if f, isNum := toFloat(ok); isNum && f != 1 {
			msgText, _ := msg.Body.Get("errmsg")
			return nil, fmt.Errorf("lithos: %v", msgText)
		}
	}
	return msg.Body, nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// FindOptions mirrors the fields a Lithos find accepts.
type FindOptions struct {
	Filter     bson.Doc
	Projection bson.Doc
	Sort       bson.Doc
	Skip       int32
	Limit      int32
	BatchSize  int32
}

// Find returns every matching document, draining the cursor when the server
// hands back only the first batch.
func (c *Conn) Find(db, coll string, opts FindOptions) ([]bson.Doc, error) {
	cmd := bson.D(bson.F("find", coll))
	if opts.Filter != nil {
		cmd = cmd.Set("filter", opts.Filter)
	}
	if opts.Projection != nil {
		cmd = cmd.Set("projection", opts.Projection)
	}
	if opts.Sort != nil {
		cmd = cmd.Set("sort", opts.Sort)
	}
	if opts.Skip > 0 {
		cmd = cmd.Set("skip", opts.Skip)
	}
	if opts.Limit > 0 {
		cmd = cmd.Set("limit", opts.Limit)
	}
	if opts.BatchSize > 0 {
		cmd = cmd.Set("batchSize", opts.BatchSize)
	}
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return nil, err
	}
	return c.drain(db, coll, reply, opts.BatchSize)
}

func (c *Conn) drain(db, coll string, reply bson.Doc, batchSize int32) ([]bson.Doc, error) {
	cursorAny, ok := reply.Get("cursor")
	if !ok {
		return nil, nil
	}
	cursor, ok := cursorAny.(bson.Doc)
	if !ok {
		return nil, fmt.Errorf("lithos: cursor field is %T, want a document", cursorAny)
	}
	docs := batchDocs(cursor, "firstBatch")
	for {
		idAny, present := cursor.Get("id")
		if !present {
			return docs, nil
		}
		id, isNum := toFloat(idAny)
		if !isNum || id == 0 {
			return docs, nil
		}
		cmd := bson.D(
			bson.F("getMore", int64(id)),
			bson.F("collection", coll),
		)
		if batchSize > 0 {
			cmd = cmd.Set("batchSize", batchSize)
		}
		next, err := c.RunCommand(db, cmd)
		if err != nil {
			return docs, err
		}
		nextCursorAny, ok := next.Get("cursor")
		if !ok {
			return docs, nil
		}
		nextCursor, ok := nextCursorAny.(bson.Doc)
		if !ok {
			return docs, nil
		}
		docs = append(docs, batchDocs(nextCursor, "nextBatch")...)
		cursor = nextCursor
	}
}

func batchDocs(cursor bson.Doc, key string) []bson.Doc {
	anyBatch, ok := cursor.Get(key)
	if !ok {
		return nil
	}
	arr, ok := anyBatch.(bson.Array)
	if !ok {
		return nil
	}
	out := make([]bson.Doc, 0, len(arr))
	for _, item := range arr {
		if d, isDoc := item.(bson.Doc); isDoc {
			out = append(out, d)
		}
	}
	return out
}

// Insert adds documents to a collection.
func (c *Conn) Insert(db, coll string, docs []bson.Doc) (int64, error) {
	if len(docs) == 0 {
		return 0, nil
	}
	arr := make(bson.Array, len(docs))
	for i, d := range docs {
		arr[i] = d
	}
	cmd := bson.D(
		bson.F("insert", coll),
		bson.F("documents", arr),
	)
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return 0, err
	}
	if n, ok := reply.Get("n"); ok {
		if f, isNum := toFloat(n); isNum {
			return int64(f), nil
		}
	}
	return int64(len(docs)), nil
}

// UpdateStatement is one update in a batch.
type UpdateStatement struct {
	Filter bson.Doc
	Update bson.Doc
	Multi  bool
	Upsert bool
}

// Update runs update statements and returns how many documents matched.
func (c *Conn) Update(db, coll string, stmts []UpdateStatement) (int64, error) {
	arr := make(bson.Array, 0, len(stmts))
	for _, s := range stmts {
		u := bson.D(bson.F("q", s.Filter), bson.F("u", s.Update))
		if s.Multi {
			u = u.Set("multi", true)
		}
		if s.Upsert {
			u = u.Set("upsert", true)
		}
		arr = append(arr, u)
	}
	cmd := bson.D(bson.F("update", coll), bson.F("updates", arr))
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return 0, err
	}
	if n, ok := reply.Get("n"); ok {
		if f, isNum := toFloat(n); isNum {
			return int64(f), nil
		}
	}
	return 0, nil
}

// DeleteStatement is one delete in a batch.
type DeleteStatement struct {
	Filter bson.Doc
	Limit  int32 // 0 means all, 1 means one
}

// Delete runs delete statements and returns how many documents were removed.
func (c *Conn) Delete(db, coll string, stmts []DeleteStatement) (int64, error) {
	arr := make(bson.Array, 0, len(stmts))
	for _, s := range stmts {
		arr = append(arr, bson.D(bson.F("q", s.Filter), bson.F("limit", s.Limit)))
	}
	cmd := bson.D(bson.F("delete", coll), bson.F("deletes", arr))
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return 0, err
	}
	if n, ok := reply.Get("n"); ok {
		if f, isNum := toFloat(n); isNum {
			return int64(f), nil
		}
	}
	return 0, nil
}

// Count returns how many documents match a filter.
func (c *Conn) Count(db, coll string, filter bson.Doc) (int64, error) {
	cmd := bson.D(bson.F("count", coll))
	if filter != nil {
		cmd = cmd.Set("query", filter)
	}
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return 0, err
	}
	if n, ok := reply.Get("n"); ok {
		if f, isNum := toFloat(n); isNum {
			return int64(f), nil
		}
	}
	return 0, nil
}

// Aggregate runs a pipeline and drains the cursor.
func (c *Conn) Aggregate(db, coll string, pipeline bson.Array) ([]bson.Doc, error) {
	cmd := bson.D(
		bson.F("aggregate", coll),
		bson.F("pipeline", pipeline),
		bson.F("cursor", bson.D()),
	)
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return nil, err
	}
	return c.drain(db, coll, reply, 0)
}

// CreateIndex creates a named index over the given keys.
func (c *Conn) CreateIndex(db, coll, name string, keys bson.Doc, unique, sparse bool) error {
	spec := bson.D(
		bson.F("key", keys),
		bson.F("name", name),
		bson.F("unique", unique),
		bson.F("sparse", sparse),
	)
	cmd := bson.D(
		bson.F("createIndexes", coll),
		bson.F("indexes", bson.Array{spec}),
	)
	_, err := c.RunCommand(db, cmd)
	return err
}

// DropCollection removes a collection.
func (c *Conn) DropCollection(db, coll string) error {
	_, err := c.RunCommand(db, bson.D(bson.F("drop", coll)))
	return err
}

// Ping checks that the server answers.
func (c *Conn) Ping(db string) error {
	_, err := c.RunCommand(db, bson.D(bson.F("ping", int32(1))))
	return err
}
