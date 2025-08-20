package wire

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/engine"
)

// Server serves the Lithos OP_MSG subset over TCP.
type Server struct {
	eng   *engine.Engine
	ln    net.Listener
	logf  func(format string, args ...any)
	reqID int32

	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	cursors map[int64]*serverCursor
	nextCur int64
	closed  bool
	wg      sync.WaitGroup
	started time.Time
}

type serverCursor struct {
	id         int64
	ns         string
	collection string
	docs       []bson.Doc
	pos        int
}

// NewServer creates a server around an engine.
func NewServer(eng *engine.Engine, logf func(string, ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Server{
		eng:     eng,
		logf:    logf,
		conns:   map[net.Conn]struct{}{},
		cursors: map[int64]*serverCursor{},
		started: time.Now(),
	}
}

// ListenAndServe listens on addr and serves until Close.
func (s *Server) ListenAndServe(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts connections on ln.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return nil
	}
	s.ln = ln
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return err
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			conn.Close()
			return nil
		}
		s.conns[conn] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.handleConn(conn)
	}
}

// Addr returns the bound address (usable with port 0).
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Close stops the listener and all connections, then waits for handlers.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	var err error
	if ln != nil {
		err = ln.Close()
	}
	for _, c := range conns {
		c.Close()
	}
	s.wg.Wait()
	return err
}

func (s *Server) handleConn(conn net.Conn) {
	if tc, ok := conn.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	defer func() {
		conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		s.wg.Done()
	}()
	for {
		msg, err := ReadMessage(conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			var pe *ProtocolError
			if errors.As(err, &pe) {
				s.logf("protocol error from %s: %v", conn.RemoteAddr(), err)
			}
			return
		}
		msg.MergeSequences()
		reply := s.dispatch(msg.Body)
		if _, ok := reply.Get("ok"); !ok {
			reply = reply.Set("ok", float64(1))
		}
		id := atomic.AddInt32(&s.reqID, 1)
		if err := WriteMessage(conn, id, msg.RequestID, reply); err != nil {
			return
		}
	}
}

func (s *Server) dispatch(body bson.Doc) bson.Doc {
	if len(body) == 0 {
		return errorDoc(engine.Errf(engine.CodeFailedToParse, "empty command document"))
	}
	name := body[0].Key
	var (
		reply bson.Doc
		err   error
	)
	switch name {
	case "hello", "isMaster", "ismaster":
		reply, err = s.cmdHello(body)
	case "ping":
		reply = bson.D(bson.F("ok", float64(1)))
	case "insert":
		reply, err = s.cmdInsert(body)
	case "find":
		reply, err = s.cmdFind(body)
	case "update":
		reply, err = s.cmdUpdate(body)
	case "delete":
		reply, err = s.cmdDelete(body)
	case "count":
		reply, err = s.cmdCount(body)
	case "distinct":
		reply, err = s.cmdDistinct(body)
	case "aggregate":
		reply, err = s.cmdAggregate(body)
	case "createIndexes":
		reply, err = s.cmdCreateIndexes(body)
	case "listIndexes":
		reply, err = s.cmdListIndexes(body)
	case "dropIndexes":
		reply, err = s.cmdDropIndexes(body)
	case "drop":
		reply, err = s.cmdDrop(body)
	case "dropDatabase":
		reply, err = s.cmdDropDatabase(body)
	case "listCollections":
		reply, err = s.cmdListCollections(body)
	case "listDatabases":
		reply, err = s.cmdListDatabases(body)
	case "findAndModify", "findandmodify":
		reply, err = s.cmdFindAndModify(body)
	case "getMore":
		reply, err = s.cmdGetMore(body)
	case "killCursors":
		reply, err = s.cmdKillCursors(body)
	case "create":
		reply, err = s.cmdCreate(body)
	case "explain":
		reply, err = s.cmdExplain(body)
	case "buildInfo", "buildinfo":
		reply = bson.D(bson.F("version", "0.1.0"), bson.F("gitVersion", "lithos"), bson.F("versionArray", bson.Array{int32(0), int32(1), int32(0), int32(0)}), bson.F("bits", int32(64)))
	case "serverStatus":
		reply = bson.D(bson.F("host", "lithos"), bson.F("version", "0.1.0"), bson.F("uptime", float64(time.Since(s.started).Seconds())))
	case "endSessions", "whatsmyuri", "connectionStatus":
		reply = bson.New()
	default:
		err = engine.Errf(engine.CodeCommandNotFound, "no such command: %s", name)
	}
	if err != nil {
		return errorDoc(err)
	}
	if reply == nil {
		reply = bson.New()
	}
	return reply
}

func errorDoc(err error) bson.Doc {
	e := engine.AsError(err)
	return bson.D(
		bson.F("ok", float64(0)),
		bson.F("errmsg", e.Message),
		bson.F("code", int32(e.Code)),
		bson.F("codeName", e.CodeName()),
	)
}

// -- cursor registry -------------------------------------------------------

func (s *Server) createCursor(ns, collection string, docs []bson.Doc, batchSize int) (int64, []bson.Doc) {
	if batchSize <= 0 {
		batchSize = len(docs)
	}
	if len(docs) <= batchSize {
		return 0, docs
	}
	s.mu.Lock()
	s.nextCur++
	id := s.nextCur
	s.cursors[id] = &serverCursor{id: id, ns: ns, collection: collection, docs: docs, pos: batchSize}
	s.mu.Unlock()
	return id, docs[:batchSize]
}

func (s *Server) nextBatch(id int64, batchSize int) (string, []bson.Doc, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cursors[id]
	if !ok {
		return "", nil, false, engine.Errf(engine.CodeCursorNotFound, "cursor id %d not found", id)
	}
	if batchSize <= 0 {
		batchSize = 101
	}
	remaining := len(c.docs) - c.pos
	if remaining <= 0 {
		delete(s.cursors, id)
		return c.ns, nil, true, nil
	}
	n := batchSize
	if n > remaining {
		n = remaining
	}
	batch := c.docs[c.pos : c.pos+n]
	c.pos += n
	done := c.pos >= len(c.docs)
	if done {
		delete(s.cursors, id)
	}
	return c.ns, batch, done, nil
}

// -- common helpers --------------------------------------------------------

func dbName(body bson.Doc) string {
	if v, ok := body.Get("$db"); ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return "test"
}

func strField(body bson.Doc, key string) (string, error) {
	v, ok := body.Get(key)
	if !ok {
		return "", engine.Errf(engine.CodeFailedToParse, "missing %q field", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", engine.Errf(engine.CodeFailedToParse, "%q must be a string", key)
	}
	return s, nil
}

func docField(body bson.Doc, key string) (bson.Doc, bool, error) {
	v, ok := body.Get(key)
	if !ok {
		return nil, false, nil
	}
	d, ok := v.(bson.Doc)
	if !ok {
		return nil, false, engine.Errf(engine.CodeFailedToParse, "%q must be a document", key)
	}
	return d, true, nil
}

func intField(body bson.Doc, key string, def int64) (int64, error) {
	v, ok := body.Get(key)
	if !ok {
		return def, nil
	}
	switch x := v.(type) {
	case int32:
		return int64(x), nil
	case int64:
		return x, nil
	case int:
		return int64(x), nil
	case float64:
		if x == float64(int64(x)) {
			return int64(x), nil
		}
	}
	return 0, engine.Errf(engine.CodeFailedToParse, "%q must be an integer", key)
}

func boolField(body bson.Doc, key string, def bool) (bool, error) {
	v, ok := body.Get(key)
	if !ok {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, engine.Errf(engine.CodeFailedToParse, "%q must be a boolean", key)
	}
	return b, nil
}

func arrayField(body bson.Doc, key string) (bson.Array, bool, error) {
	v, ok := body.Get(key)
	if !ok {
		return nil, false, nil
	}
	a, ok := v.(bson.Array)
	if !ok {
		return nil, false, engine.Errf(engine.CodeFailedToParse, "%q must be an array", key)
	}
	return a, true, nil
}

func nsFor(db, coll string) string { return db + "." + coll }

func docArrayToSlice(a bson.Array) ([]bson.Doc, error) {
	out := make([]bson.Doc, len(a))
	for i, v := range a {
		d, ok := v.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "array element %d is not a document", i)
		}
		out[i] = d
	}
	return out, nil
}

func docSliceToArray(docs []bson.Doc) bson.Array {
	a := make(bson.Array, len(docs))
	for i := range docs {
		a[i] = docs[i]
	}
	return a
}

func (s *Server) coll(db, name string, create bool) (*engine.Collection, error) {
	d, err := s.eng.GetOrCreateDatabase(db)
	if err != nil {
		return nil, err
	}
	if create {
		return d.GetOrCreateCollection(name)
	}
	c, ok := d.GetCollection(name)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, name))
	}
	return c, nil
}

var _ = fmt.Sprintf
