# Limits

**English** | [العربية](ar/limits.md)

Lithos is a single-node document database. These are the boundaries of the
current design, not configuration choices.

## Deployment

- One process owns one data directory. There is no replication, no primary,
  no secondary, no failover and no quorum.
- There is no sharding, no router and no distributed transaction.
- There is no SQL interface. The query surface is the document filter language,
  the update operators and the aggregation pipeline described below.
- There is no authentication, TLS, user, role or network access control. The
  server speaks plaintext TCP and trusts every connection.
- There is no file lock on the data directory. Do not start two `lithosd`
  processes on the same `-dir`.
- There are no sessions, retryable writes, read concern, write concern or
  causal consistency. `writeConcern` is ignored; every write is acknowledged
  locally.
- `endSessions` is accepted and does nothing.

## Transactions and isolation

Atomicity is per document. A multi-document update or delete validates the
whole set, appends it as one WAL batch and then applies it under the collection
write lock. If the process dies while the batch is being appended, recovery
keeps the intact prefix and truncates the torn tail, so part of the batch can
survive. Reads are not isolated across collections.

There are no multi-document transactions, no snapshots for readers, no
rollback and no conflict detection beyond unique index checks.

## Indexes

- Index types: `_id`, single-field, compound, unique and sparse.
- No multikey indexes. An array value is indexed as one key.
- No text, geospatial, hashed, TTL, wildcard, partial or collation-aware
  indexes.
- No on-disk index files. Index entries are rebuilt from documents on open,
  so startup time grows with collection size.
- Sparse indexes skip a document when any indexed field is missing. This is
  narrower than MongoDB's compound sparse rule.
- The planner chooses one index. There is no index intersection, no multi-plan
  trial, no cost model and no histogram statistics.
- A sort uses an index only when that index supplies the requested order with
  uniform directions and the filter constrains a prefix of the same index.

## Queries and updates

Supported filter operators:

`$eq`, `$ne`, `$gt`, `$gte`, `$lt`, `$lte`, `$in`, `$nin`, `$and`, `$or`,
`$nor`, `$exists`, `$regex`, `$options`, `$not`, `$size`, `$all`,
`$elemMatch`, `$type`.

Supported update operators:

`$set`, `$unset`, `$inc`, `$push`, `$pull`.

There are no update pipelines, no `arrayFilters`, no `$rename`, no `$mul`, no
positional operators and no array index operators.

Regex uses Go's RE2 syntax. Lookaround and backreferences are rejected.

Filter validation is lazy. An unknown operator or an invalid regex is reported
when a document is examined. An empty collection can therefore accept a filter
that MongoDB would reject immediately.

## Cursors

`find` and `aggregate` materialise the full result before the first batch. A
cursor is a server-side slice with a position, not a stream. It is not tied to
the connection that created it and is not closed when that connection drops.
It lives until it is exhausted or killed.

There are no tailable cursors, no awaitData cursors, no exhaust cursors and no
cursor timeout.

## Aggregation

Supported stages:

`$match`, `$project`, `$sort`, `$limit`, `$skip`, `$group`, `$unwind`,
`$count`, `$addFields`/`$set`.

Supported `$group` accumulators:

`$sum`, `$avg`, `$min`, `$max`, `$count`, `$first`, `$last`, `$push`,
`$addToSet`.

`$group: {$count: ...}` is a Lithos extension. It is not valid MongoDB syntax.
`$sum: 1` produces the same result.

The pipeline runs in memory on one goroutine. There is no spill to disk, no
`$lookup`, `$facet`, `$bucket`, `$graphLookup`, `$merge`, `$out`,
`$setWindowFields` or `$function`.

## BSON

Supported types: double, string, document, array, binary, ObjectId, bool, UTC
datetime, null, regex, int32, int64, timestamp, MinKey and MaxKey.

Not supported: Decimal128, Code and CodeWScope, DBPointer, Symbol, and the
deprecated undefined type.

Namespace rules are narrower than MongoDB:

- database name: `[A-Za-z0-9_-]{1,64}`;
- collection name: `[A-Za-z0-9_][A-Za-z0-9_.-]{0,119}`;
- collection names may not start with `.` and may not use the `system.` prefix.

## Durability

The WAL is truncated only at checkpoints. With `-sync=never`, or with a long
interval, a crash loses the un-fsynced window by definition. With
`-sync=always`, a successful reply means the record is on disk.

A torn record at the tail is detected by its length or CRC and removed during
replay. A CRC failure in the middle of the log is treated as the end of the
valid log and also truncates from that point. There is no redundancy inside the
log and no archive.

## Wire protocol

The server implements OP_MSG (opcode 2013) with body and kind-1 document
sequence sections. It rejects `OP_QUERY` and `OP_COMPRESSED`.

The command set is the one listed in the README. It is not the full MongoDB
command surface. Official MongoDB drivers are not tested against it; the tested
clients are the bundled Go client and the CLI.

## Go API

The `client` package imports `internal/bson` for its document types, so a Go
module outside this repository cannot import `client`. External use goes
through the CLI or through OP_MSG directly.

## What it does not do

- Replication, sharding, change streams and an oplog.
- Multi-document transactions and sessions.
- Authentication, TLS and authorisation.
- Multikey, partial, TTL, text and geospatial indexes.
- On-disk index files and incremental index recovery.
- A cost-based planner with multi-plan trial and index intersection.
- Streaming aggregation with spill to disk and the missing stages above.
- Cursor timeouts, tailable cursors and connection-scoped cursor cleanup.
- Official MongoDB driver compatibility testing.
- SQL.
