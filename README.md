# Lithos

[![CI](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml/badge.svg)](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**English** | [العربية](README.ar.md)

A document database in Go, built to study durability and query planning. It
stores BSON documents, protects writes with a CRC-checked write-ahead log and
snapshots, has ordered indexes, explains its query plans, supports aggregation,
and speaks a small subset of the MongoDB wire protocol (OP_MSG).

Go 1.24 or newer. No Docker, no external services, no third-party Go modules.

It is not MongoDB and not for production. There is no authentication or TLS: do
not expose it to an untrusted network.

## What it is

Lithos is a single-process document database. Documents are BSON, stored in
per-database/per-collection files, made durable by an append-only write-ahead
log with CRC32C framing and checkpoint snapshots. It speaks a deliberately
narrow subset of MongoDB's OP_MSG wire protocol, so the included Go client and
simple Mongo-shaped tools can insert, query, index and aggregate over TCP.

## Current capabilities

Everything in this list has a test or a command in this repository.

- **BSON codec implemented in-repo** (`internal/bson`): ordered documents,
  doubles, strings, documents, arrays, binary, ObjectId, bool, UTC datetime,
  null, regex, int32/int64, timestamp, MinKey/MaxKey; encode/decode, deep copy,
  path lookup, MongoDB type ordering and canonical map keys. Tests:
  `internal/bson/bson_test.go`.
- **12-byte ObjectId** with 4-byte timestamp, process value and counter
  (`bson.NewObjectID`, `TestObjectID`).
- **WAL durability** (`internal/storage`): length + CRC32C + LSN framing,
  fsync policies (`always`, `interval`, `never`), torn-tail detection and
  truncation, batch appends with a single fsync. Tests:
  `TestWALAppendReplay`, `TestWALReplayTruncatesTornTail`,
  `TestWALDetectsCorruptCRCTail`.
- **Checkpoint snapshots**: atomic temp-file + fsync + rename, checksum, LSN
  watermark, recovery skips WAL records already covered by a snapshot.
  Tests: `TestSnapshotRoundTrip`, `TestSnapshotOverwriteLeavesNoTemp`.
- **Crash recovery proven in a child process**: writes, updates and deletes,
  checkpoint mid-way, more writes, `os.Exit(0)` without shutdown; reopen and
  verify every pre/post-checkpoint change. A separate test appends a torn WAL
  record after the crash and verifies truncation and replay.
  Commands: `go test ./internal/engine -run 'TestCrash' -v`.
- **CRUD**: `insertOne`/`insertMany` (ordered and unordered), filters with
  `$eq,$ne,$gt,$gte,$lt,$lte,$in,$nin,$and,$or,$nor,$exists,$regex,$options,
  $not,$size,$all,$elemMatch,$type`; projection; sort; skip/limit;
  `updateOne/Many` with `$set,$unset,$inc,$push,$pull`; delete one/many;
  upsert; `findAndModify`. Tests: `TestCRUDBasics`, `TestUpdateOperators`,
  `TestUpsertAndFindAndModify`.
- **Indexes**: `_id` unique index, single-field, compound, unique and sparse
  indexes in an ordered treap; maintained on every insert/update/delete;
  definitions persisted in snapshots and the WAL, entries rebuilt on open.
  Tests: `TestUniqueAndSparseIndexes`, `TestIndexesAndExplain`,
  `TestPersistenceReopen`.
- **Query planner with explain output**: equality-prefix and range bounds,
  selectivity estimate by exact prefix count, compound prefix planning,
  index-covered sort, limit-aware early stop, rejected-plan reasons,
  `keysExamined`/`docsExamined`/`nReturned`/`executionTimeMillis`.
  Tests: `TestIndexesAndExplain`; CLI: `lithos explain ...`.
- **Aggregation**: `$match` (leading stage pushed into the query planner),
  `$project`, `$sort`, `$limit`, `$skip`, `$group` with `$sum`, `$avg`, `$min`,
  `$max`, `$count` (Lithos extension), plus `$first`, `$last`, `$push`,
  `$addToSet`, `$unwind`, `$count`, `$addFields`/`$set`. Tests:
  `TestAggregation`.
- **Wire protocol subset**: OP_MSG (2013), body section and kind-1 document
  sequences, optional inbound checksum verification, request/reply IDs.
  Commands: `hello`/`isMaster`, `ping`, `insert`, `find`, `update`, `delete`,
  `createIndexes`, `listIndexes`, `dropIndexes`, `drop`, `dropDatabase`,
  `aggregate`, `count`, `distinct`, `findAndModify`, `create`,
  `listCollections`, `listDatabases`, `getMore`, `killCursors`, `explain`,
  `buildInfo`, `serverStatus`, `endSessions`. Cursors return
  `firstBatch`/`nextBatch`, close at exhaustion, and report code 43 for unknown
  ids. Tests: `internal/wire/wire_test.go`, `internal/wire/protocol_test.go`.
- **Go client** (`client`): connection, typed CRUD/index/aggregation helpers,
  command errors with MongoDB codes, cursor draining.
- **Concurrency**: per-collection RWMutex, immutable stored documents, concurrent
  readers and writers, `go test -race ./...` clean. Test:
  `TestConcurrentReadersWriters`, `TestConcurrentClients`.
- **Graceful shutdown**: checkpoint + WAL close on SIGINT/SIGTERM in `lithosd`.

### MongoDB compatibility matrix

| Area | Status | Detail |
|---|---|---|
| BSON core types | subset | no Decimal128, Code/CodeWScope, DBPointer, Symbol |
| ObjectId | yes | 12-byte, hex/extended JSON |
| OP_MSG | subset | body + document-sequence sections; replies use body only |
| OP_QUERY / OP_COMPRESSED | no | rejected |
| hello / ping | yes | standalone server handshake fields |
| insert/find/update/delete | yes | commands above |
| Cursors / getMore / killCursors | yes | fully materialized server-side batches |
| Indexes | subset | single, compound, unique, sparse, `_id` |
| Multikey array indexes | no | arrays are indexed as whole values |
| Text / geo / hashed / TTL / wildcard / partial indexes | no | — |
| Query planner | subset | single-index selection, prefix/range bounds, covered sort |
| Explain | yes | plan, rejected plans, execution stats |
| Aggregation stages | subset | listed stages above; no `$lookup`, `$facet`, `$bucket`, `$merge`/`$out`, `$graphLookup`, window functions |
| Update operators | subset | `$set,$unset,$inc,$push,$pull`; no update pipelines, `arrayFilters`, `$rename`, `$mul` |
| Upsert / findAndModify | yes | basic forms |
| Authentication / TLS | no | server is unauthenticated plaintext TCP |
| Sessions / retryable writes | no | `endSessions` is a no-op |
| Transactions | no | per-document atomicity and per-operation WAL batches only |
| Write concern | ignored | every write is acknowledged locally; `w:0` still replies |
| Read concern / read preference | no | — |
| Replication / sharding | no | single node, single process |
| Change streams / oplog | no | — |
| Collation | no | binary comparison only |
| Views / schema validation / time series | no | — |
| MongoDB drivers | not verified | protocol subset only; tested with the bundled Go client |
| `$group: {$count: ...}` | Lithos extension | not valid MongoDB syntax; `$sum: 1` also works |

## Install

From source:

```sh
git clone https://github.com/Sifr-Dev/Lithos.git
cd Lithos
make build           # writes bin/lithosd (server) and bin/lithos (client)
```

## Quick start

```sh
# Terminal 1
./bin/lithosd -dir ./lithos-data -addr 127.0.0.1:27017 -sync always

# Terminal 2
./bin/lithos ping
./bin/lithos insert app users '{"name":"ada","age":36}'
./bin/lithos insert app users '{"name":"grace","age":45}'
./bin/lithos find app users '{"age":{"$gte":30}}' -sort '{"age":1}'
./bin/lithos createindex app users age_1 '{"age":1}'
./bin/lithos explain app users '{"age":36}'
./bin/lithos aggregate app users '[{"$group":{"_id":null,"n":{"$count":1},"avg":{"$avg":"$age"}}}]'
```

The CLI prints extended JSON, one document per line. Default address is
`127.0.0.1:27017`; use `-addr` to override. Passing `-addr` before the command
is required (`lithos -addr host:port ping`).

Real explain output from the commands above:

```json
{"explainVersion":"lithos-1","namespace":"app.users",
 "queryPlanner":{"winningPlan":{"stage":"IXSCAN","indexName":"age_1",
   "keyPattern":{"age":1},"direction":"forward","indexBounds":{"age":["[36, 36]"]}},
  "rejectedPlans":[
   {"stage":"IXSCAN","indexName":"_id_","reason":"no usable equality or range constraint on the leading field"},
   {"stage":"COLLSCAN","reason":"index age_1 estimates 1 examined keys vs 2 documents"}]},
 "executionStats":{"nReturned":1,"keysExamined":1,"docsExamined":1,"executionTimeMillis":0.02},"ok":1}
```

On-disk layout:

```
lithos-data/
  app/
    users/
      data.wal     append-only CRC-framed operations
      data.snap    latest checkpoint (documents + index definitions)
```

## Verification

```sh
go build ./...
go vet ./...
go test -race ./...
go test ./... -v          # 40 test functions: 39 run, 1 crash helper skipped in-process
```

`go build` and `go vet` are clean; `go test -race ./...` passes for
`internal/bson`, `internal/storage`, `internal/engine` and `internal/wire`.
Counts per file:

| File | Test functions |
|---|---:|
| `internal/bson/bson_test.go` | 8 |
| `internal/storage/storage_test.go` | 6 |
| `internal/engine/engine_test.go` | 9 |
| `internal/engine/recovery_test.go` | 4 (includes child-process crash helper) |
| `internal/wire/wire_test.go` | 8 |
| `internal/wire/protocol_test.go` | 5 |

The crash tests spawn the test binary as a child, write with `-sync=always`,
`os.Exit(0)` without closing, then reopen in the parent and check every
document, deletion, index and torn-tail truncation.

## Architecture

| Path | Role |
|---|---|
| `internal/bson` | BSON types, ordered documents, encode/decode, comparison, ObjectId, extended JSON |
| `internal/storage` | WAL framing/CRC/fsync/replay, atomic snapshot files |
| `internal/engine` | engine/database/collection lifecycle, CRUD, filters, updates, indexes, planner, aggregation |
| `internal/wire` | OP_MSG codec, TCP server, command dispatch, cursor registry, explain command |
| `client` | Go client and typed helpers |
| `cmd/lithosd` | server binary with graceful shutdown |
| `cmd/lithos` | CLI |
| `cmd/lithos-bench` | end-to-end benchmark producing Markdown + JSON |

Write path: validate and check unique indexes under the collection write lock →
append one or more WAL records (one fsync for the batch with `-sync=always`) →
apply to the in-memory document map and ordered indexes → maybe checkpoint.
Stored documents are immutable; updates replace pointers, so readers hold a
read lock only for the lookup and can keep returned documents after unlock.

Query path: extract equality/range constraints from the top-level filter and
`$and` branches → build a bound plan per index → estimate by exact prefix count
→ choose the lowest estimate (collscan if no index is better) → scan the treap
→ apply the full filter → covered-sort or in-memory sort → skip/limit →
projection. Explain reports both the winning and rejected plans.

## Benchmarks

Full reports: [`benchmarks/results-always.md`](benchmarks/results-always.md),
[`benchmarks/results-interval.md`](benchmarks/results-interval.md), raw JSON in
[`benchmarks/results.json`](benchmarks/results.json) and
[`benchmarks/results-interval.json`](benchmarks/results-interval.json), Go
microbenchmarks in [`benchmarks/go-bench.txt`](benchmarks/go-bench.txt).

Hardware: AMD Ryzen 7 7435HS, 16 logical CPUs, 15 GiB RAM, Linux 6.x, XFS on
LVM; Go 1.27.4. Workload: 20,000 documents, 120-byte payload field, batch size
500, one index on `k`, one synchronous client over loopback TCP, in-process
engine and server. Data directory 4.8 MiB. Seed 42. `-sync=always` means one
fsync per write batch (for single-document updates/deletes, one fsync per
operation).

`-sync=always` (durable acknowledgements):

| Workload | Operations | Rate | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany, 500/batch | 20,000 docs | 82,567 docs/s | — | — |
| indexed equality (`k = value`) | 300 | — | 33 µs | 46 µs |
| indexed range + sort + limit 10 | 300 | — | 47 µs | 93 µs |
| collection scan, unindexed `payload =` | 100 | — | 3.77 ms | 5.19 ms |
| updateOne (`$inc` by `_id`) | 2,000 | 768 ops/s | — | — |
| deleteOne (by `_id`) | 2,000 | 810 ops/s | — | — |
| aggregation (`$match` + `$group`) | 20 | — | 5.05 ms | 6.68 ms |

`-sync=interval` (100 ms fsync window):

| Workload | Operations | Rate | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany, 500/batch | 20,000 docs | 94,377 docs/s | — | — |
| indexed equality | 300 | — | 34 µs | 61 µs |
| indexed range + sort + limit 10 | 300 | — | 48 µs | 79 µs |
| collection scan | 100 | — | 3.60 ms | 5.10 ms |
| updateOne | 2,000 | 16,967 ops/s | — | — |
| deleteOne | 2,000 | 21,291 ops/s | — | — |
| aggregation | 20 | — | 5.45 ms | 8.31 ms |

In-process Go microbenchmarks (`Benchmark*`, 20,000 documents, sync=never):
insert 5.9 µs/op, indexed equality find 3.6 µs/op, full collection scan 3.51
ms/op, update 13.9 µs/op, aggregation 4.45 ms/op, BSON encode 257 ns/op.

Methodology: every query is a full OP_MSG round trip including cursor draining;
percentiles are nearest-rank over 300 samples (100 for scans, 20 for
aggregation). Insert throughput excludes index creation. The dataset and all
indexes fit in memory/page cache; this is not a disk-bound, concurrent or
multi-node benchmark. One writer is active at a time because writes take a
per-collection lock. Earlier exploratory runs on `/tmp` (tmpfs) were discarded;
the numbers above use XFS so `fsync` costs are real.

## Limitations

- **Not MongoDB compatible.** It implements a document model and a wire subset,
  not MongoDB semantics. Drivers other than the bundled client are not tested.
- No authentication, TLS, users, roles, or network access control. Do not expose
  it to an untrusted network.
- No transactions, sessions, retryable writes, write concern, read concern,
  change streams, replication or sharding. Atomicity is per document. A
  multi-document update/delete is validated up front, appended as one WAL batch,
  then applied under the write lock; if the process dies while that batch is
  being written and before its fsync completes, recovery keeps the intact record
  prefix and truncates the torn tail, so part of the batch can survive. Reads are
  not isolated across collections.
- Indexes are rebuilt in memory on open. Definitions and documents are durable;
  index entries are not stored on disk. Startup time grows with collection size.
- Arrays are not multikey-indexed; an array value is indexed as a single key.
  Sparse indexes skip documents missing any indexed field (MongoDB's compound
  sparse rule differs).
- Planner is single-index and heuristic: no index intersection, no multi-plan
  trial, no cost model, no histogram statistics. Sort can use an index only when
  the index supplies the order with uniform directions.
- Cursors are materialized: `find`/`aggregate` compute the full result before
  the first batch. A cursor is not tied to a connection and is not expired on
  disconnect; it lives until exhausted or killed. No tailable/exhaust cursors.
- Aggregation is in-memory, single-threaded, with no spill-to-disk and no
  `$lookup`, `$facet`, `$bucket`, `$merge`, `$out`, `$graphLookup`,
  `$setWindowFields`, or `$function`. `$group: {$count: ...}` is a Lithos
  extension.
- BSON support is a subset: no Decimal128, Code, DBPointer, Symbol, or
  deprecation of undefined values.
- Namespace rules are narrower than MongoDB: database names are
  `[A-Za-z0-9_-]{1,64}`; collection names may not start with `.` or use
  `system.`, and are at most 120 characters.
- The WAL is truncated only at checkpoints; with `-sync=never` or a long
  interval, a crash loses the un-fsynced window by definition.
- Regex uses Go's RE2 syntax, not PCRE. Filter validation is lazy: an unknown
  operator or invalid regex is reported when a document is examined, so an
  empty collection can accept a filter that MongoDB would reject.
- Single process only: no file locking to prevent two `lithosd` instances from
  opening the same data directory.

## What it does not do

These are explicitly future work, not features:

- Authentication, TLS, and user/role management.
- Multi-document transactions and sessions.
- Multikey indexes, partial/TTL/text/geospatial indexes.
- On-disk index files and incremental index recovery.
- A cost-based planner with multi-plan trial and index intersection.
- Streaming aggregation with spill-to-disk, `$lookup`, `$facet`, window stages.
- Cursor timeouts, tailable cursors, and connection-scoped cursor cleanup.
- Replication, sharding, change streams, and an oplog.
- Official MongoDB driver compatibility testing.
- `OP_QUERY`/`OP_COMPRESSED` and legacy wire versions.

## License

MIT. See [`LICENSE`](LICENSE).
