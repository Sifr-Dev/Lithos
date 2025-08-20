package wire

import (
	"time"

	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/engine"
)

func nowFunc() time.Time { return time.Now() }

func (s *Server) cmdHello(body bson.Doc) (bson.Doc, error) {
	return bson.D(
		bson.F("isWritablePrimary", true),
		bson.F("ismaster", true),
		bson.F("helloOk", true),
		bson.F("maxBsonObjectSize", int32(MaxBsonObjectSize)),
		bson.F("maxMessageSizeBytes", int32(MaxMessageSize)),
		bson.F("maxWriteBatchSize", int32(100000)),
		bson.F("localTime", bson.DateTimeFromTime(nowFunc())),
		bson.F("minWireVersion", int32(0)),
		bson.F("maxWireVersion", int32(13)),
		bson.F("readOnly", false),
		bson.F("connectionId", int32(1)),
	), nil
}

func (s *Server) cmdInsert(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "insert")
	if err != nil {
		return nil, err
	}
	arr, ok, err := arrayField(body, "documents")
	if err != nil {
		return nil, err
	}
	if !ok || len(arr) == 0 {
		return nil, engine.Errf(engine.CodeFailedToParse, "insert needs a non-empty documents array")
	}
	docs, err := docArrayToSlice(arr)
	if err != nil {
		return nil, err
	}
	ordered, err := boolField(body, "ordered", true)
	if err != nil {
		return nil, err
	}
	c, err := s.coll(dbName(body), coll, true)
	if err != nil {
		return nil, err
	}
	res, werrs := c.InsertMany(docs, ordered)
	reply := bson.D(bson.F("n", int32(res.N)))
	if len(werrs) > 0 {
		errs := make(bson.Array, len(werrs))
		for i, we := range werrs {
			errs[i] = bson.D(
				bson.F("index", int32(we.Index)),
				bson.F("code", int32(we.Code)),
				bson.F("errmsg", we.Message),
			)
		}
		reply = reply.Set("writeErrors", errs)
	}
	return reply, nil
}

func (s *Server) cmdFind(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "find")
	if err != nil {
		return nil, err
	}
	filter, _, err := docField(body, "filter")
	if err != nil {
		return nil, err
	}
	projection, _, err := docField(body, "projection")
	if err != nil {
		return nil, err
	}
	sortSpec, _, err := docField(body, "sort")
	if err != nil {
		return nil, err
	}
	skip, err := intField(body, "skip", 0)
	if err != nil {
		return nil, err
	}
	limit, err := intField(body, "limit", 0)
	if err != nil {
		return nil, err
	}
	singleBatch, err := boolField(body, "singleBatch", false)
	if err != nil {
		return nil, err
	}
	if limit < 0 {
		limit = -limit
		singleBatch = true
	}
	batchSize, err := intField(body, "batchSize", 101)
	if err != nil {
		return nil, err
	}
	db := dbName(body)
	ns := nsFor(db, coll)
	c, ok := s.eng.GetDatabase(db)
	var docs []bson.Doc
	if ok {
		if collC, exists := c.GetCollection(coll); exists {
			res, err := collC.Find(engine.FindOptions{
				Filter:     filter,
				Projection: projection,
				Sort:       sortSpec,
				Skip:       skip,
				Limit:      limit,
			})
			if err != nil {
				return nil, err
			}
			docs = res.Docs
		}
	}
	var id int64
	var first bson.Array
	if singleBatch {
		n := int(batchSize)
		if n <= 0 || n > len(docs) {
			n = len(docs)
		}
		first = docSliceToArray(docs[:n])
	} else {
		var batch []bson.Doc
		id, batch = s.createCursor(ns, coll, docs, int(batchSize))
		first = docSliceToArray(batch)
	}
	return bson.D(bson.F("cursor", bson.D(
		bson.F("firstBatch", first),
		bson.F("id", id),
		bson.F("ns", ns),
	))), nil
}

func (s *Server) cmdUpdate(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "update")
	if err != nil {
		return nil, err
	}
	arr, ok, err := arrayField(body, "updates")
	if err != nil {
		return nil, err
	}
	if !ok || len(arr) == 0 {
		return nil, engine.Errf(engine.CodeFailedToParse, "update needs a non-empty updates array")
	}
	ordered, err := boolField(body, "ordered", true)
	if err != nil {
		return nil, err
	}
	c, err := s.coll(dbName(body), coll, true)
	if err != nil {
		return nil, err
	}
	var n, nModified int64
	upserted := bson.Array{}
	werrs := bson.Array{}
	for i, raw := range arr {
		u, ok := raw.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "updates[%d] is not a document", i)
		}
		q, _, err := docField(u, "q")
		if err != nil {
			return nil, err
		}
		if q == nil {
			q = bson.New()
		}
		uv, has := u.Get("u")
		if !has {
			return nil, engine.Errf(engine.CodeFailedToParse, "updates[%d] missing u", i)
		}
		update, ok := uv.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "updates[%d].u must be a document (update pipelines are not supported)", i)
		}
		upsert, err := boolField(u, "upsert", false)
		if err != nil {
			return nil, err
		}
		multi, err := boolField(u, "multi", false)
		if err != nil {
			return nil, err
		}
		res, err := c.Update(q, update, multi, upsert)
		if err != nil {
			e := engine.AsError(err)
			werrs = append(werrs, bson.D(
				bson.F("index", int32(i)),
				bson.F("code", int32(e.Code)),
				bson.F("errmsg", e.Message),
			))
			if ordered {
				break
			}
			continue
		}
		n += res.MatchedCount
		nModified += res.ModifiedCount
		if res.UpsertedID != nil {
			n++
			upserted = append(upserted, bson.D(bson.F("index", int32(i)), bson.F("_id", res.UpsertedID)))
		}
	}
	reply := bson.D(bson.F("n", int32(n)), bson.F("nModified", int32(nModified)))
	if len(upserted) > 0 {
		reply = reply.Set("upserted", upserted)
	}
	if len(werrs) > 0 {
		reply = reply.Set("writeErrors", werrs)
	}
	return reply, nil
}

func (s *Server) cmdDelete(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "delete")
	if err != nil {
		return nil, err
	}
	arr, ok, err := arrayField(body, "deletes")
	if err != nil {
		return nil, err
	}
	if !ok || len(arr) == 0 {
		return nil, engine.Errf(engine.CodeFailedToParse, "delete needs a non-empty deletes array")
	}
	ordered, err := boolField(body, "ordered", true)
	if err != nil {
		return nil, err
	}
	c, err := s.coll(dbName(body), coll, true)
	if err != nil {
		return nil, err
	}
	var n int64
	werrs := bson.Array{}
	for i, raw := range arr {
		d, ok := raw.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "deletes[%d] is not a document", i)
		}
		q, _, err := docField(d, "q")
		if err != nil {
			return nil, err
		}
		if q == nil {
			q = bson.New()
		}
		limit, err := intField(d, "limit", 0)
		if err != nil {
			return nil, err
		}
		if limit != 0 && limit != 1 {
			return nil, engine.Errf(engine.CodeFailedToParse, "deletes[%d].limit must be 0 or 1", i)
		}
		res, err := c.Delete(q, limit == 0)
		if err != nil {
			e := engine.AsError(err)
			werrs = append(werrs, bson.D(
				bson.F("index", int32(i)),
				bson.F("code", int32(e.Code)),
				bson.F("errmsg", e.Message),
			))
			if ordered {
				break
			}
			continue
		}
		n += res.DeletedCount
	}
	reply := bson.D(bson.F("n", int32(n)))
	if len(werrs) > 0 {
		reply = reply.Set("writeErrors", werrs)
	}
	return reply, nil
}

func (s *Server) cmdCount(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "count")
	if err != nil {
		return nil, err
	}
	filter, _, err := docField(body, "query")
	if err != nil {
		return nil, err
	}
	skip, err := intField(body, "skip", 0)
	if err != nil {
		return nil, err
	}
	limit, err := intField(body, "limit", 0)
	if err != nil {
		return nil, err
	}
	if limit < 0 {
		limit = -limit
	}
	db := dbName(body)
	var n int64
	if d, ok := s.eng.GetDatabase(db); ok {
		if c, ok := d.GetCollection(coll); ok {
			n, err = c.Count(filter, skip, limit)
			if err != nil {
				return nil, err
			}
		}
	}
	return bson.D(bson.F("n", int64(n))), nil
}

func (s *Server) cmdDistinct(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "distinct")
	if err != nil {
		return nil, err
	}
	key, err := strField(body, "key")
	if err != nil {
		return nil, err
	}
	filter, _, err := docField(body, "query")
	if err != nil {
		return nil, err
	}
	values := bson.Array{}
	db := dbName(body)
	if d, ok := s.eng.GetDatabase(db); ok {
		if c, ok := d.GetCollection(coll); ok {
			vals, err := c.Distinct(key, filter)
			if err != nil {
				return nil, err
			}
			values = make(bson.Array, len(vals))
			copy(values, vals)
		}
	}
	return bson.D(bson.F("values", values)), nil
}

func (s *Server) cmdAggregate(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "aggregate")
	if err != nil {
		return nil, err
	}
	arr, ok, err := arrayField(body, "pipeline")
	if err != nil {
		return nil, err
	}
	if !ok {
		arr = bson.Array{}
	}
	pipeline, err := docArrayToSlice(arr)
	if err != nil {
		return nil, err
	}
	batchSize := int64(101)
	if cursorDoc, has, err := docField(body, "cursor"); err != nil {
		return nil, err
	} else if has {
		batchSize, err = intField(cursorDoc, "batchSize", 101)
		if err != nil {
			return nil, err
		}
	}
	db := dbName(body)
	ns := nsFor(db, coll)
	var docs []bson.Doc
	if d, ok := s.eng.GetDatabase(db); ok {
		if c, ok := d.GetCollection(coll); ok {
			docs, err = c.Aggregate(pipeline)
			if err != nil {
				return nil, err
			}
		}
	}
	id, batch := s.createCursor(ns, coll, docs, int(batchSize))
	return bson.D(bson.F("cursor", bson.D(
		bson.F("firstBatch", docSliceToArray(batch)),
		bson.F("id", id),
		bson.F("ns", ns),
	))), nil
}

func (s *Server) cmdCreateIndexes(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "createIndexes")
	if err != nil {
		return nil, err
	}
	arr, ok, err := arrayField(body, "indexes")
	if err != nil {
		return nil, err
	}
	if !ok || len(arr) == 0 {
		return nil, engine.Errf(engine.CodeFailedToParse, "createIndexes needs an indexes array")
	}
	db := dbName(body)
	c, err := s.coll(db, coll, true)
	if err != nil {
		return nil, err
	}
	before := len(c.ListIndexes())
	for i, raw := range arr {
		spec, ok := raw.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "indexes[%d] is not a document", i)
		}
		keyv, has := spec.Get("key")
		if !has {
			return nil, engine.Errf(engine.CodeFailedToParse, "indexes[%d] missing key", i)
		}
		keys, ok := keyv.(bson.Doc)
		if !ok {
			return nil, engine.Errf(engine.CodeFailedToParse, "indexes[%d].key must be a document", i)
		}
		name := ""
		if v, has := spec.Get("name"); has {
			name, _ = v.(string)
		}
		unique, err := boolField(spec, "unique", false)
		if err != nil {
			return nil, err
		}
		sparse, err := boolField(spec, "sparse", false)
		if err != nil {
			return nil, err
		}
		if _, err := c.CreateIndex(engine.IndexSpec{Name: name, Keys: keys, Unique: unique, Sparse: sparse}); err != nil {
			return nil, err
		}
	}
	after := len(c.ListIndexes())
	return bson.D(
		bson.F("createdCollectionAutomatically", before == 0),
		bson.F("numIndexesBefore", int32(before)),
		bson.F("numIndexesAfter", int32(after)),
	), nil
}

func (s *Server) cmdListIndexes(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "listIndexes")
	if err != nil {
		return nil, err
	}
	db := dbName(body)
	c, ok := s.eng.GetDatabase(db)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	collC, ok := c.GetCollection(coll)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	specs := collC.ListIndexes()
	docs := make([]bson.Doc, 0, len(specs))
	for _, info := range specs {
		d := bson.D(
			bson.F("v", int32(2)),
			bson.F("key", info.Spec.Keys.Copy()),
			bson.F("name", info.Spec.Name),
		)
		if info.Spec.Unique {
			d = d.Set("unique", true)
		}
		if info.Spec.Sparse {
			d = d.Set("sparse", true)
		}
		docs = append(docs, d)
	}
	ns := nsFor(db, coll)
	id, batch := s.createCursor(ns, coll, docs, 101)
	return bson.D(bson.F("cursor", bson.D(
		bson.F("firstBatch", docSliceToArray(batch)),
		bson.F("id", id),
		bson.F("ns", ns),
	))), nil
}

func (s *Server) cmdDropIndexes(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "dropIndexes")
	if err != nil {
		return nil, err
	}
	c, err := s.coll(dbName(body), coll, false)
	if err != nil {
		return nil, err
	}
	before := len(c.ListIndexes())
	iv, has := body.Get("index")
	if !has {
		return nil, engine.Errf(engine.CodeFailedToParse, "dropIndexes needs an index")
	}
	switch x := iv.(type) {
	case string:
		if x == "*" {
			for _, info := range c.ListIndexes() {
				if info.Spec.Name == "_id_" {
					continue
				}
				if err := c.DropIndex(info.Spec.Name); err != nil {
					return nil, err
				}
			}
		} else {
			if err := c.DropIndex(x); err != nil {
				return nil, err
			}
		}
	case bson.Doc:
		infos := c.ListIndexes()
		found := ""
		for _, info := range infos {
			if bson.Compare(info.Spec.Keys, x) == 0 {
				found = info.Spec.Name
				break
			}
		}
		if found == "" {
			return nil, engine.Errf(engine.CodeIndexNotFound, "index not found with key %s", x.String())
		}
		if err := c.DropIndex(found); err != nil {
			return nil, err
		}
	default:
		return nil, engine.Errf(engine.CodeFailedToParse, "dropIndexes index must be a string or document")
	}
	return bson.D(bson.F("nIndexesWas", int32(before))), nil
}

func (s *Server) cmdDrop(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "drop")
	if err != nil {
		return nil, err
	}
	db := dbName(body)
	d, ok := s.eng.GetDatabase(db)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	c, ok := d.GetCollection(coll)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	nIndexes := len(c.ListIndexes())
	if err := d.DropCollection(coll); err != nil {
		return nil, err
	}
	return bson.D(bson.F("ns", nsFor(db, coll)), bson.F("nIndexesWas", int32(nIndexes))), nil
}

func (s *Server) cmdDropDatabase(body bson.Doc) (bson.Doc, error) {
	db := dbName(body)
	if db == "" {
		return nil, engine.Errf(engine.CodeFailedToParse, "dropDatabase needs $db")
	}
	if _, err := s.eng.DropDatabase(db); err != nil {
		return nil, err
	}
	return bson.D(bson.F("dropped", db)), nil
}

func (s *Server) cmdListCollections(body bson.Doc) (bson.Doc, error) {
	db := dbName(body)
	ns := db + ".$cmd.listCollections"
	docs := []bson.Doc{}
	if d, ok := s.eng.GetDatabase(db); ok {
		for _, info := range d.ListCollections() {
			docs = append(docs, bson.D(
				bson.F("name", info.Name),
				bson.F("type", "collection"),
				bson.F("options", bson.New()),
				bson.F("info", bson.D(bson.F("readOnly", false))),
			))
		}
	}
	id, batch := s.createCursor(ns, "$cmd.listCollections", docs, 101)
	return bson.D(bson.F("cursor", bson.D(
		bson.F("firstBatch", docSliceToArray(batch)),
		bson.F("id", id),
		bson.F("ns", ns),
	))), nil
}

func (s *Server) cmdListDatabases(body bson.Doc) (bson.Doc, error) {
	infos := s.eng.ListDatabases()
	dbs := make(bson.Array, 0, len(infos))
	var total int64
	for _, info := range infos {
		total += info.SizeBytes
		dbs = append(dbs, bson.D(
			bson.F("name", info.Name),
			bson.F("sizeOnDisk", info.SizeBytes),
			bson.F("empty", info.Collections == 0),
		))
	}
	return bson.D(bson.F("databases", dbs), bson.F("totalSize", total)), nil
}

func (s *Server) cmdFindAndModify(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "findAndModify")
	if err != nil {
		return nil, err
	}
	query, _, err := docField(body, "query")
	if err != nil {
		return nil, err
	}
	sortSpec, _, err := docField(body, "sort")
	if err != nil {
		return nil, err
	}
	update, hasUpdate, err := docField(body, "update")
	if err != nil {
		return nil, err
	}
	projection, _, err := docField(body, "fields")
	if err != nil {
		return nil, err
	}
	remove, err := boolField(body, "remove", false)
	if err != nil {
		return nil, err
	}
	returnNew, err := boolField(body, "new", false)
	if err != nil {
		return nil, err
	}
	upsert, err := boolField(body, "upsert", false)
	if err != nil {
		return nil, err
	}
	if !remove && !hasUpdate {
		return nil, engine.Errf(engine.CodeFailedToParse, "findAndModify needs update or remove")
	}
	db := dbName(body)
	var c *engine.Collection
	if d, ok := s.eng.GetDatabase(db); ok {
		c, _ = d.GetCollection(coll)
	}
	if c == nil {
		if !upsert {
			return bson.D(bson.F("lastErrorObject", bson.D(bson.F("n", int32(0)), bson.F("updatedExisting", false))), bson.F("value", nil)), nil
		}
		c, err = s.coll(db, coll, true)
		if err != nil {
			return nil, err
		}
	}
	res, err := c.FindAndModify(engine.FindAndModifyOptions{
		Filter:     query,
		Sort:       sortSpec,
		Update:     update,
		Projection: projection,
		Remove:     remove,
		ReturnNew:  returnNew,
		Upsert:     upsert,
	})
	if err != nil {
		return nil, err
	}
	leo := bson.D(bson.F("n", int32(0)), bson.F("updatedExisting", res.UpdatedExisting))
	if res.UpdatedExisting {
		leo = leo.Set("n", int32(1))
	}
	if res.UpsertedID != nil {
		leo = leo.Set("n", int32(1))
		leo = leo.Set("upserted", res.UpsertedID)
	}
	var value any
	if res.Value != nil {
		value = res.Value
	} else {
		value = nil
	}
	return bson.D(bson.F("lastErrorObject", leo), bson.F("value", value)), nil
}

func (s *Server) cmdGetMore(body bson.Doc) (bson.Doc, error) {
	id, err := intField(body, "getMore", 0)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, engine.Errf(engine.CodeBadValue, "getMore needs a non-zero cursor id")
	}
	batchSize, err := intField(body, "batchSize", 101)
	if err != nil {
		return nil, err
	}
	ns, batch, _, err := s.nextBatch(id, int(batchSize))
	if err != nil {
		return nil, err
	}
	var nextID int64
	s.mu.Lock()
	if _, ok := s.cursors[id]; ok {
		nextID = id
	}
	s.mu.Unlock()
	return bson.D(bson.F("cursor", bson.D(
		bson.F("nextBatch", docSliceToArray(batch)),
		bson.F("id", nextID),
		bson.F("ns", ns),
	))), nil
}

func (s *Server) cmdKillCursors(body bson.Doc) (bson.Doc, error) {
	arr, ok, err := arrayField(body, "cursors")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, engine.Errf(engine.CodeFailedToParse, "killCursors needs a cursors array")
	}
	killed := bson.Array{}
	notFound := bson.Array{}
	s.mu.Lock()
	for _, raw := range arr {
		id, isInt := toInt64(raw)
		if !isInt {
			continue
		}
		if _, ok := s.cursors[id]; ok {
			delete(s.cursors, id)
			killed = append(killed, id)
		} else {
			notFound = append(notFound, id)
		}
	}
	s.mu.Unlock()
	return bson.D(
		bson.F("cursorsKilled", killed),
		bson.F("cursorsNotFound", notFound),
		bson.F("cursorsAlive", bson.Array{}),
		bson.F("cursorsUnknown", bson.Array{}),
	), nil
}

func (s *Server) cmdCreate(body bson.Doc) (bson.Doc, error) {
	coll, err := strField(body, "create")
	if err != nil {
		return nil, err
	}
	db := dbName(body)
	d, err := s.eng.GetOrCreateDatabase(db)
	if err != nil {
		return nil, err
	}
	if _, err := d.CreateCollection(coll); err != nil {
		return nil, err
	}
	return bson.New(), nil
}

func (s *Server) cmdExplain(body bson.Doc) (bson.Doc, error) {
	arg, ok, err := docField(body, "explain")
	if err != nil {
		return nil, err
	}
	if !ok || len(arg) == 0 {
		return nil, engine.Errf(engine.CodeFailedToParse, "explain needs a command document")
	}
	inner := arg
	if v, ok := arg.Get("$db"); ok {
		body = body.Set("$db", v)
	}
	coll, err := strField(inner, "find")
	if err != nil {
		return nil, engine.Errf(engine.CodeFailedToParse, "explain supports the find command only")
	}
	filter, _, err := docField(inner, "filter")
	if err != nil {
		return nil, err
	}
	sortSpec, _, err := docField(inner, "sort")
	if err != nil {
		return nil, err
	}
	db := dbName(body)
	d, ok := s.eng.GetDatabase(db)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	c, ok := d.GetCollection(coll)
	if !ok {
		return nil, engine.Errf(engine.CodeNamespaceNotFound, "ns not found: %s", nsFor(db, coll))
	}
	exp, err := c.Explain(filter, sortSpec)
	if err != nil {
		return nil, err
	}
	return exp.ToDoc(), nil
}

func toInt64(v any) (int64, bool) {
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
