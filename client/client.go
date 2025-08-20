// Package client is a small Go client for the Lithos OP_MSG subset. It is not
// a replacement for the official MongoDB Go driver.
package client

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/wire"
)

// CommandError is a server-side command failure.
type CommandError struct {
	Code     int
	CodeName string
	Message  string
}

func (e *CommandError) Error() string {
	if e.CodeName != "" {
		return fmt.Sprintf("%s (%d): %s", e.CodeName, e.Code, e.Message)
	}
	return fmt.Sprintf("command failed (%d): %s", e.Code, e.Message)
}

// Client is a serialized connection to a Lithos server. It is safe for
// concurrent use; commands are serialized on the connection.
type Client struct {
	conn    net.Conn
	mu      sync.Mutex
	nextID  int32
	timeout time.Duration
}

// Dial connects to addr with a 10s timeout.
func Dial(addr string) (*Client, error) {
	return DialTimeout(addr, 10*time.Second)
}

// DialTimeout connects to addr with an explicit timeout.
func DialTimeout(addr string, timeout time.Duration) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	return &Client{conn: conn, timeout: timeout}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// RunCommand sends a command to db and returns the reply body.
func (c *Client) RunCommand(db string, cmd bson.Doc) (bson.Doc, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("lithos: empty command")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	body := cmd.Copy()
	if !body.Has("$db") {
		body = body.Set("$db", db)
	}
	id := atomic.AddInt32(&c.nextID, 1)
	const reqID = int32(0)
	msg, err := wire.EncodeMessage(id, reqID, body)
	if err != nil {
		return nil, err
	}
	if c.timeout > 0 {
		c.conn.SetDeadline(time.Now().Add(c.timeout))
	}
	if _, err := c.conn.Write(msg); err != nil {
		return nil, err
	}
	reply, err := wire.ReadMessage(c.conn)
	if err != nil {
		return nil, err
	}
	if reply.ResponseTo != id {
		return nil, fmt.Errorf("lithos: response mismatch (got %d want %d)", reply.ResponseTo, id)
	}
	return c.check(reply.Body)
}

func (c *Client) check(reply bson.Doc) (bson.Doc, error) {
	okv, _ := reply.Get("ok")
	ok := false
	switch x := okv.(type) {
	case float64:
		ok = x == 1
	case int32:
		ok = x == 1
	case int64:
		ok = x == 1
	case bool:
		ok = x
	}
	if ok {
		return reply, nil
	}
	e := &CommandError{}
	if v, ok := reply.Get("code"); ok {
		if n, ok := numToInt64(v); ok {
			e.Code = int(n)
		}
	}
	if v, ok := reply.Get("codeName"); ok {
		e.CodeName, _ = v.(string)
	}
	if v, ok := reply.Get("errmsg"); ok {
		e.Message, _ = v.(string)
	}
	if e.Message == "" {
		e.Message = "command failed"
	}
	return reply, e
}

func numToInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	}
	return 0, false
}

func writeError(reply bson.Doc) error {
	v, ok := reply.Get("writeErrors")
	if !ok {
		return nil
	}
	arr, ok := v.(bson.Array)
	if !ok || len(arr) == 0 {
		return nil
	}
	d, ok := arr[0].(bson.Doc)
	if !ok {
		return fmt.Errorf("lithos: malformed writeErrors")
	}
	e := &CommandError{}
	if cv, ok := d.Get("code"); ok {
		if n, ok := numToInt64(cv); ok {
			e.Code = int(n)
		}
	}
	if mv, ok := d.Get("errmsg"); ok {
		e.Message, _ = mv.(string)
	}
	return e
}

// Ping checks connectivity.
func (c *Client) Ping(db string) error {
	_, err := c.RunCommand(db, bson.D(bson.F("ping", int32(1))))
	return err
}

// InsertOne inserts a document and returns its _id. When the document has no
// _id, the client generates one, matching MongoDB driver behaviour.
func (c *Client) InsertOne(db, coll string, doc bson.Doc) (any, error) {
	out := doc.Copy()
	if !out.Has("_id") {
		out = append(bson.Doc{bson.F("_id", bson.NewObjectID())}, out...)
	}
	reply, err := c.RunCommand(db, bson.D(
		bson.F("insert", coll),
		bson.F("documents", bson.Array{out}),
	))
	if err != nil {
		return nil, err
	}
	if err := writeError(reply); err != nil {
		return nil, err
	}
	if n, _ := numToInt64(reply.MustGet("n")); n != 1 {
		return nil, fmt.Errorf("lithos: insert inserted %d documents", n)
	}
	return out.MustGet("_id"), nil
}

// InsertMany inserts documents, generating an _id for any document that lacks
// one.
func (c *Client) InsertMany(db, coll string, docs []bson.Doc) (int, error) {
	arr := make(bson.Array, len(docs))
	for i := range docs {
		d := docs[i].Copy()
		if !d.Has("_id") {
			d = append(bson.Doc{bson.F("_id", bson.NewObjectID())}, d...)
		}
		arr[i] = d
	}
	reply, err := c.RunCommand(db, bson.D(
		bson.F("insert", coll),
		bson.F("documents", arr),
	))
	if err != nil {
		return 0, err
	}
	if err := writeError(reply); err != nil {
		return 0, err
	}
	n, _ := numToInt64(reply.MustGet("n"))
	return int(n), nil
}

// FindOptions controls a find.
type FindOptions struct {
	Filter     bson.Doc
	Projection bson.Doc
	Sort       bson.Doc
	Skip       int32
	Limit      int32
	BatchSize  int32
}

// Find returns all matching documents, draining cursors as needed.
func (c *Client) Find(db, coll string, opts FindOptions) ([]bson.Doc, error) {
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
	if opts.Limit != 0 {
		cmd = cmd.Set("limit", opts.Limit)
	}
	if opts.BatchSize > 0 {
		cmd = cmd.Set("batchSize", opts.BatchSize)
	}
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return nil, err
	}
	return c.drainCursor(db, coll, reply, opts.BatchSize)
}

// FindOne returns the first matching document, or nil.
func (c *Client) FindOne(db, coll string, filter bson.Doc) (bson.Doc, error) {
	docs, err := c.Find(db, coll, FindOptions{Filter: filter, Limit: 1})
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	return docs[0], nil
}

func (c *Client) drainCursor(db, coll string, reply bson.Doc, batchSize int32) ([]bson.Doc, error) {
	curv, ok := reply.Get("cursor")
	if !ok {
		return nil, fmt.Errorf("lithos: reply has no cursor")
	}
	cur, ok := curv.(bson.Doc)
	if !ok {
		return nil, fmt.Errorf("lithos: cursor is not a document")
	}
	var out []bson.Doc
	bv, _ := cur.Get("firstBatch")
	if batch, ok := bv.(bson.Array); ok {
		for _, d := range batch {
			if dd, ok := d.(bson.Doc); ok {
				out = append(out, dd)
			}
		}
	}
	idv, _ := cur.Get("id")
	id, _ := numToInt64(idv)
	for id != 0 {
		cmd := bson.D(
			bson.F("getMore", id),
			bson.F("collection", coll),
		)
		if batchSize > 0 {
			cmd = cmd.Set("batchSize", batchSize)
		}
		next, err := c.RunCommand(db, cmd)
		if err != nil {
			return nil, err
		}
		cv, _ := next.Get("cursor")
		cd, ok := cv.(bson.Doc)
		if !ok {
			return nil, fmt.Errorf("lithos: getMore reply has no cursor")
		}
		nv, _ := cd.Get("nextBatch")
		if batch, ok := nv.(bson.Array); ok {
			for _, d := range batch {
				if dd, ok := d.(bson.Doc); ok {
					out = append(out, dd)
				}
			}
		}
		nidv, _ := cd.Get("id")
		id, _ = numToInt64(nidv)
	}
	return out, nil
}

// Update describes one update statement.
type Update struct {
	Filter bson.Doc
	Update bson.Doc
	Upsert bool
	Multi  bool
}

// UpdateResult reports counts from an update command.
type UpdateResult struct {
	Matched  int64
	Modified int64
	Upserted any
}

// UpdateOne updates one document.
func (c *Client) UpdateOne(db, coll string, filter, update bson.Doc) (UpdateResult, error) {
	return c.update(db, coll, Update{Filter: filter, Update: update})
}

// UpdateMany updates all matching documents.
func (c *Client) UpdateMany(db, coll string, filter, update bson.Doc) (UpdateResult, error) {
	return c.update(db, coll, Update{Filter: filter, Update: update, Multi: true})
}

// Upsert inserts one document when no match exists.
func (c *Client) Upsert(db, coll string, filter, update bson.Doc) (UpdateResult, error) {
	return c.update(db, coll, Update{Filter: filter, Update: update, Upsert: true})
}

func (c *Client) update(db, coll string, u Update) (UpdateResult, error) {
	ud := bson.D(bson.F("q", u.Filter), bson.F("u", u.Update))
	if u.Upsert {
		ud = ud.Set("upsert", true)
	}
	if u.Multi {
		ud = ud.Set("multi", true)
	}
	reply, err := c.RunCommand(db, bson.D(
		bson.F("update", coll),
		bson.F("updates", bson.Array{ud}),
	))
	if err != nil {
		return UpdateResult{}, err
	}
	if err := writeError(reply); err != nil {
		return UpdateResult{}, err
	}
	var res UpdateResult
	if v, ok := reply.Get("n"); ok {
		res.Matched, _ = numToInt64(v)
	}
	if v, ok := reply.Get("nModified"); ok {
		res.Modified, _ = numToInt64(v)
	}
	if uv, ok := reply.Get("upserted"); ok {
		if arr, ok := uv.(bson.Array); ok && len(arr) > 0 {
			if d, ok := arr[0].(bson.Doc); ok {
				res.Upserted, _ = d.Get("_id")
			}
		}
	}
	return res, nil
}

// DeleteMany deletes matching documents and returns the count.
func (c *Client) DeleteMany(db, coll string, filter bson.Doc) (int64, error) {
	return c.delete(db, coll, filter, 0)
}

// DeleteOne deletes at most one document.
func (c *Client) DeleteOne(db, coll string, filter bson.Doc) (int64, error) {
	return c.delete(db, coll, filter, 1)
}

func (c *Client) delete(db, coll string, filter bson.Doc, limit int32) (int64, error) {
	reply, err := c.RunCommand(db, bson.D(
		bson.F("delete", coll),
		bson.F("deletes", bson.Array{bson.D(bson.F("q", filter), bson.F("limit", limit))}),
	))
	if err != nil {
		return 0, err
	}
	if err := writeError(reply); err != nil {
		return 0, err
	}
	n, _ := numToInt64(reply.MustGet("n"))
	return n, nil
}

// Count returns the number of matching documents.
func (c *Client) Count(db, coll string, filter bson.Doc) (int64, error) {
	reply, err := c.RunCommand(db, bson.D(bson.F("count", coll), bson.F("query", filter)))
	if err != nil {
		return 0, err
	}
	n, _ := numToInt64(reply.MustGet("n"))
	return n, nil
}

// Distinct returns distinct values for key.
func (c *Client) Distinct(db, coll, key string, filter bson.Doc) ([]any, error) {
	reply, err := c.RunCommand(db, bson.D(bson.F("distinct", coll), bson.F("key", key), bson.F("query", filter)))
	if err != nil {
		return nil, err
	}
	v, _ := reply.Get("values")
	arr, _ := v.(bson.Array)
	return []any(arr), nil
}

// Aggregate runs a pipeline and drains its cursor.
func (c *Client) Aggregate(db, coll string, pipeline []bson.Doc, batchSize int32) ([]bson.Doc, error) {
	arr := make(bson.Array, len(pipeline))
	for i := range pipeline {
		arr[i] = pipeline[i]
	}
	cursor := bson.D(bson.F("batchSize", batchSize))
	reply, err := c.RunCommand(db, bson.D(
		bson.F("aggregate", coll),
		bson.F("pipeline", arr),
		bson.F("cursor", cursor),
	))
	if err != nil {
		return nil, err
	}
	return c.drainCursor(db, coll, reply, batchSize)
}

// CreateIndex creates an index.
func (c *Client) CreateIndex(db, coll, name string, keys bson.Doc, unique, sparse bool) error {
	spec := bson.D(bson.F("key", keys), bson.F("name", name))
	if unique {
		spec = spec.Set("unique", true)
	}
	if sparse {
		spec = spec.Set("sparse", true)
	}
	_, err := c.RunCommand(db, bson.D(
		bson.F("createIndexes", coll),
		bson.F("indexes", bson.Array{spec}),
	))
	return err
}

// ListIndexes returns index specifications.
func (c *Client) ListIndexes(db, coll string) ([]bson.Doc, error) {
	reply, err := c.RunCommand(db, bson.D(bson.F("listIndexes", coll)))
	if err != nil {
		return nil, err
	}
	return c.drainCursor(db, coll, reply, 101)
}

// DropCollection drops a collection.
func (c *Client) DropCollection(db, coll string) error {
	_, err := c.RunCommand(db, bson.D(bson.F("drop", coll)))
	return err
}

// DropDatabase drops a database.
func (c *Client) DropDatabase(db string) error {
	_, err := c.RunCommand(db, bson.D(bson.F("dropDatabase", int32(1))))
	return err
}

// FindAndModifyOptions controls findAndModify.
type FindAndModifyOptions struct {
	Filter     bson.Doc
	Sort       bson.Doc
	Update     bson.Doc
	Projection bson.Doc
	Remove     bool
	ReturnNew  bool
	Upsert     bool
}

// FindAndModifyResult is the decoded findAndModify response.
type FindAndModifyResult struct {
	Value      bson.Doc
	UpsertedID any
	Updated    bool
}

// FindAndModify runs a findAndModify command.
func (c *Client) FindAndModify(db, coll string, opts FindAndModifyOptions) (*FindAndModifyResult, error) {
	cmd := bson.D(bson.F("findAndModify", coll))
	if opts.Filter != nil {
		cmd = cmd.Set("query", opts.Filter)
	}
	if opts.Sort != nil {
		cmd = cmd.Set("sort", opts.Sort)
	}
	if opts.Update != nil {
		cmd = cmd.Set("update", opts.Update)
	}
	if opts.Projection != nil {
		cmd = cmd.Set("fields", opts.Projection)
	}
	if opts.Remove {
		cmd = cmd.Set("remove", true)
	}
	if opts.ReturnNew {
		cmd = cmd.Set("new", true)
	}
	if opts.Upsert {
		cmd = cmd.Set("upsert", true)
	}
	reply, err := c.RunCommand(db, cmd)
	if err != nil {
		return nil, err
	}
	res := &FindAndModifyResult{}
	if v, ok := reply.Get("value"); ok {
		if d, ok := v.(bson.Doc); ok {
			res.Value = d
		}
	}
	if leo, ok := reply.Get("lastErrorObject"); ok {
		if d, ok := leo.(bson.Doc); ok {
			if u, ok := d.Get("upserted"); ok {
				res.UpsertedID = u
			}
			if ue, ok := d.Get("updatedExisting"); ok {
				res.Updated, _ = ue.(bool)
			}
		}
	}
	return res, nil
}

// Impersonate adds $db to a command; useful for raw command tests.
func Impersonate(db string, cmd bson.Doc) bson.Doc {
	return cmd.Set("$db", db)
}
