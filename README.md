<p align="center"><img src="assets/brand/product.svg" alt="Lithos" width="64" height="64"></p>

# Lithos

[![CI](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml/badge.svg)](https://github.com/Sifr-Dev/Lithos/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8)
![Version](https://img.shields.io/badge/version-0.2.1-blue)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

**English** | [العربية](README.ar.md)

Lithos is a document database written in Go. It stores BSON documents, protects
writes with a CRC-checked write-ahead log and checkpoint snapshots, maintains
ordered indexes, explains its query plans, runs an aggregation pipeline, and
answers a subset of the MongoDB OP_MSG wire protocol.

The whole storage path is in this repository: BSON codec, log, recovery,
indexes, planner, server and client, with no third-party Go modules. It is for
Go developers who want a compact database to read and run, and for anyone
studying how a write-ahead log, recovery, ordered indexes and a query planner
fit together. It is not MongoDB and it is not ready for production. There is no
authentication and no TLS, so never expose it to an untrusted network.

## What it is

Lithos is a single-process, single-node database. A data directory contains one
directory per database and one directory per collection. Each collection has a
write-ahead log and a checkpoint snapshot. Documents are stored as BSON in a map
with an insertion-order list, and every index is an ordered treap rebuilt in
memory when the collection opens.

The server speaks OP_MSG over TCP. It supports insert, find, update, delete,
count, distinct, aggregate, index management, cursor batches, list commands and
explain. The included Go client and the `lithos` CLI use that protocol; there is
no second API path.

## Build

Go 1.24 or newer.

```sh
git clone https://github.com/Sifr-Dev/Lithos.git
cd Lithos
make build
```

This writes three binaries: `bin/lithosd` (server), `bin/lithos` (CLI) and
`bin/lithos-bench` (benchmark runner). Build from source as above; no prebuilt
binaries are published for this version.

## Quick start

Start the server in one terminal. The data directory is created on first use.

```console
$ ./bin/lithosd -dir ./lithos-data -addr 127.0.0.1:27017 -sync always
2026/12/02 06:34:57 listening on 127.0.0.1:27017, data ./lithos-data, sync always
```

In a second terminal, insert two documents, query them, create an index, and
read the plan:

```console
$ ./bin/lithos ping
{"ok":1}

$ ./bin/lithos insert app users '{"name":"ada","age":36}'
{"n":1,"insertedId":{"$oid":"6b0f9ff9d8ba1316bf000002"}}

$ ./bin/lithos insert app users '{"name":"grace","age":45}'
{"n":1,"insertedId":{"$oid":"6b0f9ff9beaea316bf000002"}}

$ ./bin/lithos find app users '{"age":{"$gte":30}}' -sort '{"age":1}'
{"_id":{"$oid":"6b0f9ff9d8ba1316bf000002"},"name":"ada","age":36}
{"_id":{"$oid":"6b0f9ff9beaea316bf000002"},"name":"grace","age":45}

$ ./bin/lithos createindex app users age_1 '{"age":1}'
{"createdIndex":"age_1"}

$ ./bin/lithos explain app users '{"age":36}'
{
  "explainVersion": "lithos-1",
  "namespace": "app.users",
  "queryPlanner": {
    "winningPlan": {
      "stage": "IXSCAN",
      "indexName": "age_1",
      "keyPattern": {
        "age": 1
      },
      "direction": "forward",
      "indexBounds": {
        "age": [
          "[36, 36]"
        ]
      }
    },
    "rejectedPlans": [
      {
        "stage": "IXSCAN",
        "indexName": "_id_",
        "reason": "no usable equality or range constraint on the leading field"
      },
      {
        "stage": "COLLSCAN",
        "reason": "index age_1 estimates 1 examined keys vs 2 documents"
      }
    ]
  },
  "executionStats": {
    "nReturned": 1,
    "keysExamined": 1,
    "docsExamined": 1,
    "executionTimeMillis": 0.013
  },
  "ok": 1
}

$ ./bin/lithos aggregate app users '[{"$group":{"_id":null,"n":{"$count":1},"avg":{"$avg":"$age"}}}]'
{"_id":null,"n":2,"avg":40.5}
```

Stop the server with Ctrl-C or SIGTERM. It writes a checkpoint and closes the
WAL. Start it again on the same directory and the documents are still there:

```console
$ ./bin/lithos count app users
{"n":2}
```

The explain output names the winning index, the rejected alternatives with
their reasons, and the work the query performed. `keysExamined` and
`docsExamined` are 1 because the `age_1` index pointed at exactly one document.

On disk:

```text
lithos-data/
  app/
    users/
      data.wal     append-only CRC-framed operations since the checkpoint
      data.snap    latest checkpoint with documents and index definitions
```

The default address is `127.0.0.1:27017`. Put `-addr host:port` before the
command to use another server: `lithos -addr 127.0.0.1:27018 ping`.

## What it does

- A BSON codec with ordered documents, ObjectId, UTC datetime, binary, regex,
  the numeric types and extended JSON.
- A write-ahead log with length and CRC32C framing, LSNs, `always`, `interval`
  and `never` fsync policies, torn-tail detection and batch appends.
- Atomic checkpoints: temp file, fsync, rename, directory fsync, checksum and
  an LSN watermark that recovery uses to skip already-covered records.
- Ordered single-field and compound indexes, unique and sparse indexes, and an
  `_id` unique index. Index definitions survive restart; entries are rebuilt
  from documents on open.
- A query planner that builds equality and range bounds, estimates result size
  by exact prefix count, chooses the lowest estimate, uses an index for sort
  when the order matches, stops early for a limit, and reports rejected plans.
- Filters, projection, sort, skip and limit; update operators `$set`, `$unset`,
  `$inc`, `$push` and `$pull`; upsert and `findAndModify`.
- Aggregation with `$match`, `$project`, `$sort`, `$limit`, `$skip`, `$group`,
  `$unwind`, `$count` and `$addFields`, including `$sum`, `$avg`, `$min`,
  `$max`, `$first`, `$last`, `$push` and `$addToSet`.
- An OP_MSG server with cursors, index and collection management, explain,
  build info and server status, plus a Go client and a CLI.
- Crash recovery proven by a child process that writes, checkpoints, writes
  again, and exits without closing.

## What it does not do

- **Single node only.** There is no replication, no failover, no sharding and no
  distributed transaction. One `lithosd` process owns one data directory.
- **No SQL.** The query surface is the document filter language, the update
  operators and the aggregation pipeline. There is no SQL parser, no joins and
  no query language beyond that.
- **Not production.** No authentication, TLS, users, roles or network access
  control. The server is plaintext TCP and trusts every client.
- **No transactions or sessions.** Atomicity is per document. There are no
  multi-document transactions, retryable writes, read concern or write concern.
- **A subset of MongoDB.** Not every BSON type, index type, aggregation stage,
  update operator or wire opcode exists. Official MongoDB drivers are not
  tested against it.

The full boundary list is in [docs/limits.md](docs/limits.md).

## Documentation

- [Architecture](docs/architecture.md): write path, WAL, snapshots, recovery,
  indexes, planner, wire protocol and concurrency.
- [Verification](docs/verification.md): build and test commands, the test
  inventory, crash tests and the quick-start proof.
- [Benchmarks](docs/benchmarks.md): throughput and latency measured on this
  machine, with the exact reproduction commands.
- [Limits](docs/limits.md): deployment, transaction, index, query, cursor,
  aggregation, BSON, namespace, durability and protocol limits.
- [Arabic editions](docs/ar/architecture.md): the same four documents in
  Arabic.
- [Changelog](CHANGELOG.md): what changed in each release.

## Verification

```sh
go build ./...
go vet ./...
go test -race -count=1 ./...
```

`go build` and `go vet` are clean. `go test -race` passes for `internal/bson`,
`internal/storage`, `internal/engine` and `internal/wire`. There are 40 test
functions; 39 run normally and the crash helper runs in a child process.

<p align="center"><picture><source media="(prefers-color-scheme: light)" srcset="assets/brand/lockup-horizontal-light.svg"><img src="assets/brand/lockup-horizontal-dark.svg" alt="Sifr" width="240"></picture><br><sub><a href="https://sifr.is-a.dev/p/lithos/">Lithos</a> · part of <a href="https://sifr.is-a.dev">Sifr</a> · <a href="assets/brand/README.md">Brand assets</a></sub></p>

## License

MIT. See [LICENSE](LICENSE).
