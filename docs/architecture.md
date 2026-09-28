# Architecture

**English** | [العربية](ar/architecture.md)

Lithos is one process holding one data directory. The process contains an
engine, the server and one collection object per namespace. There is no
supervisor, no metadata service and no external dependency.

```
cmd/lithosd      flags, signals, shutdown
internal/wire    OP_MSG codec, TCP server, command dispatch, cursors
internal/engine  databases, collections, CRUD, filters, indexes, planner, aggregation
internal/storage WAL framing, fsync policy, snapshots
internal/bson    ordered documents, codec, comparison, ObjectId, extended JSON
client           Go client over OP_MSG
cmd/lithos       CLI over the client
```

## Data directory

```
lithos-data/
  app/                  database directory
    users/              collection directory
      data.wal          append-only operations since the last checkpoint
      data.snap         latest checkpoint
```

A database is a directory. A collection is a directory under it. The engine
only opens directories whose names pass the namespace rules, so stray files do
not become databases or collections.

## Write path

A write takes the collection write lock and performs four steps in order:

1. Validate the document and test every unique index against the proposed
   value. A failure returns before any bytes are written.
2. Encode the operation as a BSON record and append it to the WAL. A batch
   writes every record and then performs one `fsync` when the policy is
   `always`.
3. Apply the operation to the in-memory document map and to every index.
4. Check the WAL size and operation count. When either threshold is crossed,
   write a checkpoint and truncate the WAL.

Stored documents are immutable. An update builds a new document and swaps the
pointer under the write lock. A reader holds the read lock only while it looks
up pointers, then releases it and keeps the immutable documents it returned.
This is why the race detector stays clean under concurrent readers and writers.

WAL records are framed as:

```
4 bytes  payload length (little endian)
4 bytes  CRC32C of LSN and payload
8 bytes  log sequence number
N bytes  BSON payload
```

A record starts with `op` (`i` insert, `u` update, `d` delete, `ci` create
index, `di` drop index). Replay is idempotent because every record carries the
full document or the affected `_id`.

`-sync=always` fsyncs before an acknowledged write. `-sync=interval` fsyncs on
a timer, 100 ms by default. `-sync=never` leaves the write in the operating
system page cache. The first mode can lose nothing after a successful reply.
The other two lose the current window by definition.

## Recovery

Opening a collection reads `data.snap` if it exists, applies every document,
then rebuilds the indexes from the definitions in the snapshot. The snapshot
carries an LSN watermark. The WAL is replayed from the beginning, but records
with an LSN at or below the watermark are skipped.

Replay stops at the first short record, oversized length or CRC mismatch. The
WAL is then truncated at the last intact record boundary. A torn tail is
therefore removed instead of failing the open, and every complete record before
it is applied.

Snapshots are written to `data.snap.tmp`, flushed, fsynced, renamed over
`data.snap`, and the directory is fsynced. A crash during a checkpoint leaves
either the previous snapshot or the new one, never a mixture. The WAL is
truncated only after the rename succeeds.

## Indexes

Each collection has an `_id_` unique index and any number of single-field or
compound indexes. Index entries live in a treap ordered by the MongoDB
comparison rules for BSON values. Priorities are deterministic hashes of the
key and document id, so the tree shape is stable for the same data. Every entry
stores the full key and the `_id` key of the document, so a scan can reject
duplicate entries and fetch the document without a second structure.

An index definition is durable. Index entries are not written to disk. They
are rebuilt from the documents on open, which keeps recovery simple and makes
startup time proportional to collection size.

Unique indexes reject a conflicting key before the WAL append. Sparse indexes
skip documents that are missing any indexed field. A missing field in a
non-sparse index indexes as `null`. Array values are indexed as one key; there
is no multikey expansion.

## Query planner

The planner receives the filter, the sort specification and, indirectly, the
limit. It extracts equality and range constraints from the top level and from
`$and` branches. For each index it builds a plan:

1. Consume leading equality fields into a prefix.
2. Use the next field as a lower bound, an upper bound or both.
3. Estimate the result size by counting entries with the exact prefix in the
   treap, bounded by the collection size plus one.
4. Record whether the index can supply the requested sort order.

The winning plan is the usable plan with the lowest estimate. A collection
scan wins when the best index estimate is not smaller than the document count.
Every rejected plan is kept with a reason: no usable leading constraint, a
higher estimated key count, or an index that is not more selective than a
collection scan.

Execution scans the treap within the bounds, applies the complete filter,
honours a covered sort or sorts in memory, applies skip and limit, and
projects. When an index supplies the sort and a limit is present, the scan
stops after skip plus limit matching documents instead of materialising the
whole range.

`explain` reports the winning plan, the rejected plans and execution counters:
`nReturned`, `keysExamined`, `docsExamined` and `executionTimeMillis`.

## Wire protocol

The server accepts TCP connections and decodes OP_MSG (opcode 2013). It
supports a body section and kind-1 document sequence sections, checksums when
present, request and reply identifiers, and one reply per request.

Commands are dispatched by the first field of the body document. The supported
set is `hello`, `isMaster`, `ping`, `insert`, `find`, `update`, `delete`,
`count`, `distinct`, `aggregate`, `createIndexes`, `listIndexes`,
`dropIndexes`, `drop`, `dropDatabase`, `create`, `listCollections`,
`listDatabases`, `findAndModify`, `getMore`, `killCursors`, `explain`,
`buildInfo`, `serverStatus` and `endSessions`.

Find and aggregate results are fully materialised before the first batch. A
cursor is a server-side slice with a position and a namespace. It is not tied
to the connection that created it and does not expire on disconnect. It lives
until it is exhausted or killed.

## Aggregation

A pipeline runs in memory. A leading `$match` is executed through the query
planner, so it can use an index. The remaining stages are `$project`, `$sort`,
`$limit`, `$skip`, `$group`, `$unwind`, `$count` and `$addFields`/`$set`.
`$group` accumulators are `$sum`, `$avg`, `$min`, `$max`, `$count` (a Lithos
extension), `$first`, `$last`, `$push` and `$addToSet`.

There is no spill to disk, no `$lookup`, no `$facet`, no window stage and no
JavaScript stage. See [limits](limits.md).

## Concurrency model

The engine and each database have an RWMutex protecting their child maps. Each
collection has an RWMutex protecting documents, order and indexes. Writes
serialise on the collection lock. Reads share it and keep immutable documents
after release. The WAL has its own mutex, and a batch is one critical section
with one fsync.

There is no cross-collection lock, no transaction and no isolation guarantee
across namespaces. A multi-document update or delete is validated first and
appended as one WAL batch, but it is applied document by document under the
collection lock.
