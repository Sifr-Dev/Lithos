package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/storage"
)

var (
	dbNameRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	collNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,119}$`)
)

// ValidateDBName enforces Lithos' database name rules.
func ValidateDBName(name string) error {
	if !dbNameRe.MatchString(name) {
		return Errf(CodeInvalidNamespace, "invalid database name %q: use 1-64 letters, digits, '_' or '-'", name)
	}
	return nil
}

// ValidateCollectionName enforces Lithos' collection name rules. This is
// narrower than MongoDB: no '$', no leading '.', max 120 characters.
func ValidateCollectionName(name string) error {
	if !collNameRe.MatchString(name) {
		return Errf(CodeInvalidNamespace, "invalid collection name %q: use letters, digits, '_', '-' or '.', 1-120 characters", name)
	}
	if strings.HasPrefix(name, "system.") {
		return Errf(CodeInvalidNamespace, "collection name %q uses the reserved system. prefix", name)
	}
	return nil
}

// Options configures an Engine.
type Options struct {
	Dir             string
	Sync            storage.SyncMode
	SyncInterval    time.Duration
	CheckpointBytes int64
	CheckpointOps   int64
}

// Engine owns the on-disk data directory and all databases.
type Engine struct {
	mu     sync.RWMutex
	dir    string
	opts   Options
	dbs    map[string]*Database
	closed bool
}

// DatabaseInfo summarizes a database for listDatabases.
type DatabaseInfo struct {
	Name        string
	Collections int
	SizeBytes   int64
}

// Database is a named group of collections.
type Database struct {
	mu     sync.RWMutex
	engine *Engine
	name   string
	dir    string
	colls  map[string]*Collection
	closed bool
}

// Open opens (and recovers) the data directory.
func Open(opts Options) (*Engine, error) {
	if opts.Dir == "" {
		return nil, Errf(CodeBadValue, "engine: data directory is required")
	}
	if opts.SyncInterval <= 0 {
		opts.SyncInterval = time.Second
	}
	if err := storage.EnsureDir(opts.Dir); err != nil {
		return nil, err
	}
	e := &Engine{dir: opts.Dir, opts: opts, dbs: map[string]*Database{}}
	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		return nil, err
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		name := ent.Name()
		if ValidateDBName(name) != nil {
			continue
		}
		db, err := openDatabase(e, name)
		if err != nil {
			e.Close()
			return nil, err
		}
		e.dbs[name] = db
	}
	return e, nil
}

func openDatabase(e *Engine, name string) (*Database, error) {
	dir := filepath.Join(e.dir, name)
	if err := storage.EnsureDir(dir); err != nil {
		return nil, err
	}
	db := &Database{engine: e, name: name, dir: dir, colls: map[string]*Collection{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		cname := ent.Name()
		if ValidateCollectionName(cname) != nil {
			continue
		}
		c, err := openCollection(db, cname)
		if err != nil {
			return nil, err
		}
		db.colls[cname] = c
	}
	return db, nil
}

// Dir returns the data directory.
func (e *Engine) Dir() string { return e.dir }

// GetDatabase looks up an existing database.
func (e *Engine) GetDatabase(name string) (*Database, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	db, ok := e.dbs[name]
	return db, ok
}

// GetOrCreateDatabase returns a database, creating it on first use.
func (e *Engine) GetOrCreateDatabase(name string) (*Database, error) {
	if err := ValidateDBName(name); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, Errf(CodeOperationFailed, "engine is closed")
	}
	if db, ok := e.dbs[name]; ok {
		return db, nil
	}
	db, err := openDatabase(e, name)
	if err != nil {
		return nil, err
	}
	e.dbs[name] = db
	return db, nil
}

// ListDatabases returns database summaries.
func (e *Engine) ListDatabases() []DatabaseInfo {
	e.mu.RLock()
	names := make([]string, 0, len(e.dbs))
	for n := range e.dbs {
		names = append(names, n)
	}
	e.mu.RUnlock()
	sort.Strings(names)
	out := make([]DatabaseInfo, 0, len(names))
	for _, n := range names {
		db, ok := e.GetDatabase(n)
		if !ok {
			continue
		}
		info := db.Info()
		out = append(out, info)
	}
	return out
}

// DropDatabase removes a database and its files.
func (e *Engine) DropDatabase(name string) (bool, error) {
	e.mu.Lock()
	db, ok := e.dbs[name]
	if !ok {
		e.mu.Unlock()
		return false, nil
	}
	delete(e.dbs, name)
	e.mu.Unlock()
	if err := db.close(); err != nil {
		return true, err
	}
	if err := os.RemoveAll(db.dir); err != nil {
		return true, err
	}
	return true, nil
}

// Close checkpoints and closes every collection.
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	dbs := make([]*Database, 0, len(e.dbs))
	for _, db := range e.dbs {
		dbs = append(dbs, db)
	}
	e.mu.Unlock()
	var first error
	for _, db := range dbs {
		if err := db.close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Name returns the database name.
func (db *Database) Name() string { return db.name }

// GetCollection looks up an existing collection.
func (db *Database) GetCollection(name string) (*Collection, bool) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	c, ok := db.colls[name]
	return c, ok
}

// GetOrCreateCollection returns a collection, creating it on first use.
func (db *Database) GetOrCreateCollection(name string) (*Collection, error) {
	if err := ValidateCollectionName(name); err != nil {
		return nil, err
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil, Errf(CodeOperationFailed, "database is closed")
	}
	if c, ok := db.colls[name]; ok {
		return c, nil
	}
	c, err := openCollection(db, name)
	if err != nil {
		return nil, err
	}
	db.colls[name] = c
	return c, nil
}

// CreateCollection explicitly creates a collection.
func (db *Database) CreateCollection(name string) (*Collection, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil, Errf(CodeOperationFailed, "database is closed")
	}
	if _, ok := db.colls[name]; ok {
		return nil, Errf(CodeNamespaceExists, "collection %s.%s already exists", db.name, name)
	}
	if err := ValidateCollectionName(name); err != nil {
		return nil, err
	}
	c, err := openCollection(db, name)
	if err != nil {
		return nil, err
	}
	db.colls[name] = c
	return c, nil
}

// CollectionInfo summarizes a collection.
type CollectionInfo struct {
	Name      string
	Documents int
	Indexes   int
}

// ListCollections returns collection summaries sorted by name.
func (db *Database) ListCollections() []CollectionInfo {
	db.mu.RLock()
	colls := make([]*Collection, 0, len(db.colls))
	for _, c := range db.colls {
		colls = append(colls, c)
	}
	db.mu.RUnlock()
	out := make([]CollectionInfo, 0, len(colls))
	for _, c := range colls {
		n, idx := c.Stats()
		out = append(out, CollectionInfo{Name: c.Name(), Documents: n, Indexes: idx})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// DropCollection closes and removes a collection.
func (db *Database) DropCollection(name string) error {
	db.mu.Lock()
	c, ok := db.colls[name]
	if !ok {
		db.mu.Unlock()
		return Errf(CodeNamespaceNotFound, "ns not found: %s.%s", db.name, name)
	}
	delete(db.colls, name)
	db.mu.Unlock()
	if err := c.close(); err != nil {
		return err
	}
	return os.RemoveAll(c.dir)
}

func (db *Database) close() error {
	db.mu.Lock()
	if db.closed {
		db.mu.Unlock()
		return nil
	}
	db.closed = true
	colls := make([]*Collection, 0, len(db.colls))
	for _, c := range db.colls {
		colls = append(colls, c)
	}
	db.mu.Unlock()
	var first error
	for _, c := range colls {
		if err := c.close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Info summarizes a database.
func (db *Database) Info() DatabaseInfo {
	colls := db.ListCollections()
	var size int64
	_ = filepath.Walk(db.dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return DatabaseInfo{Name: db.name, Collections: len(colls), SizeBytes: size}
}

// Stats returns engine-wide counters used by tests and diagnostics.
func (e *Engine) Stats() (databases, collections, documents int) {
	for _, info := range e.ListDatabases() {
		db, ok := e.GetDatabase(info.Name)
		if !ok {
			continue
		}
		databases++
		for _, ci := range db.ListCollections() {
			collections++
			documents += ci.Documents
		}
	}
	return
}

// Namespace returns the db.collection string.
func (c *Collection) String() string { return c.Namespace() }
