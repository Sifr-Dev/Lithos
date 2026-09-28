# Verification

**English** | [العربية](ar/verification.md)

Every claim below comes from a command run in this repository on
2025-11-12, Go 1.27.4, linux/amd64, AMD Ryzen 7 7435HS.

## Build and static checks

```sh
gofmt -l .
go build ./...
go vet ./...
```

`gofmt -l .` prints nothing. `go build ./...` and `go vet ./...` exit 0.

## Tests

```sh
go test -race -count=1 ./...
```

```
?   	github.com/Sifr-Dev/Lithos/client	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithos	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithos-bench	[no test files]
?   	github.com/Sifr-Dev/Lithos/cmd/lithosd	[no test files]
ok  	github.com/Sifr-Dev/Lithos/internal/bson	1.012s
ok  	github.com/Sifr-Dev/Lithos/internal/engine	4.400s
ok  	github.com/Sifr-Dev/Lithos/internal/storage	1.048s
ok  	github.com/Sifr-Dev/Lithos/internal/wire	1.535s
```

There are 40 test functions. Thirty-nine run normally in the four packages
above. `TestCrashHelper` is the fortieth: it skips when it is not a child
process and is launched by the two crash-recovery tests.

| File | Test functions |
|---|---:|
| `internal/bson/bson_test.go` | 8 |
| `internal/storage/storage_test.go` | 6 |
| `internal/engine/engine_test.go` | 9 |
| `internal/engine/recovery_test.go` | 4, including the crash helper |
| `internal/wire/wire_test.go` | 8 |
| `internal/wire/protocol_test.go` | 5 |

The packages `client` and `cmd/*` have no test files. The CLI is exercised by
the quick-start transcript below and by the client tests that cover the same
commands over the wire.

## What the tests cover

`internal/bson` covers encode and decode round trips, truncated input, BSON
type ordering, ObjectId layout, numeric key normalisation, extended JSON,
path updates and the document size header.

`internal/storage` covers WAL append and replay, torn-tail truncation, CRC
damage, snapshot round trips, temp-file cleanup on overwrite, and the interval
sync loop.

`internal/engine` covers CRUD, generated IDs, duplicate keys, every update
operator, upsert, findAndModify, compound and unique and sparse indexes,
explain output, aggregation stages, persistence across reopen, and drop
semantics. It also covers concurrent readers and writers under the race
detector.

`internal/wire` covers the OP_MSG codec, document sequences, checksum flags,
malformed messages, command dispatch, cursor batches and kill, error codes,
explain over the wire, aggregation over the wire and concurrent clients.

## Crash recovery

The crash tests run the test binary as a child process. The child opens a data
directory with `-sync=always`, inserts documents, updates some, deletes some,
optionally checkpoints, writes more records, and calls `os.Exit(0)` without
closing the engine or the WAL.

The parent reopens the directory and checks:

- every document before the checkpoint is present with the right value;
- every post-checkpoint insert, update and delete is present;
- the index definition survives and answers a query;
- the collection stats match the expected count.

`TestCrashRecoveryAfterCheckpoint` covers a checkpoint in the middle of the
workload. `TestCrashRecoveryWALOnly` covers a workload that exists only in the
WAL. A separate storage test appends a partial record after the crash and
verifies that replay truncates it and keeps every complete record before it.

Command:

```sh
go test ./internal/engine -run 'TestCrash' -v
```

## Quick start transcript

The transcript in the README was produced with the binaries from `make build`
on a fresh `./lithos-data` directory. The server was started with
`-sync always`. The commands were run in order, and the transcript includes
their real output, including the generated ObjectIds and the measured
`executionTimeMillis`.

The server was then stopped with SIGTERM, started again on the same directory,
and `lithos count app users` returned 2, proving that the checkpoint written on
shutdown is loaded on the next open.

## Continuous integration

`.github/workflows/ci.yml` runs `gofmt -l`, `go vet`, `go build`, `go test
-race` and a short benchmark smoke test on every push to `main` and on every
pull request.
