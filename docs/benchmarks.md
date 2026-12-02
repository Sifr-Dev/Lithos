# Benchmarks

Measured on 2026-12-02 on the machine that builds this repository:

- AMD Ryzen 7 7435HS, 16 logical CPUs
- 15 GiB RAM, Linux, XFS on LVM
- Go 1.27.4, linux/amd64
- Data directory on XFS, so `fsync` cost is real
- 20,000 documents, 120-byte payload, index on `k`
- Batch size 500, one synchronous client over loopback TCP
- Seed 42
- Engine, server and client in one process; each measured operation is a full
  OP_MSG round trip with cursor draining

Raw reports: [results-always.md](../benchmarks/results-always.md),
[results-interval.md](../benchmarks/results-interval.md),
[results.json](../benchmarks/results.json),
[results-interval.json](../benchmarks/results-interval.json),
[go-bench.txt](../benchmarks/go-bench.txt).

## `-sync=always`

Every acknowledged write has been fsynced.

| Workload | Operations | Rate | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany, 500 per batch | 20,000 docs | 103,899 docs/s | - | - |
| indexed equality (`k = value`) | 300 | - | 21 µs | 35 µs |
| indexed range, sort, limit 10 | 300 | - | 31 µs | 56 µs |
| collection scan, unindexed `payload =` | 100 | - | 2.48 ms | 3.56 ms |
| updateOne (`$inc` by `_id`) | 2,000 | 804 ops/s | - | - |
| deleteOne (by `_id`) | 2,000 | 825 ops/s | - | - |
| aggregation (`$match` + `$group`) | 20 | - | 2.96 ms | 4.01 ms |

Documents after the delete workload: 18,000. Data directory: 4.5 MiB.

## `-sync=interval`

The WAL is fsynced every 100 ms.

| Workload | Operations | Rate | p50 | p95 |
|---|---:|---:|---:|---:|
| insertMany, 500 per batch | 20,000 docs | 153,923 docs/s | - | - |
| indexed equality | 300 | - | 20 µs | 29 µs |
| indexed range, sort, limit 10 | 300 | - | 30 µs | 64 µs |
| collection scan | 100 | - | 2.55 ms | 3.65 ms |
| updateOne | 2,000 | 29,861 ops/s | - | - |
| deleteOne | 2,000 | 38,154 ops/s | - | - |
| aggregation | 20 | - | 2.72 ms | 4.43 ms |

## Go microbenchmarks

In-process, `-sync=never`, 1000 iterations per benchmark, 20,000 documents
where the benchmark needs a collection:

```
BenchmarkInsertOne-16              1000    9443 ns/op
BenchmarkFindIndexedEquality-16    1000    2632 ns/op
BenchmarkFindCollectionScan-16     1000 2434528 ns/op
BenchmarkUpdateOne-16              1000   10668 ns/op
BenchmarkAggregate-16              1000 3076543 ns/op
BenchmarkEncode-16                 1000   188.9 ns/op
```

## Reproduce

```sh
make build
./bin/lithos-bench -docs 20000 -queries 300 -updates 2000 -deletes 2000 \
  -sync always -out benchmarks/results-always.md -json-out benchmarks/results.json
./bin/lithos-bench -docs 20000 -queries 300 -updates 2000 -deletes 2000 \
  -sync interval -out benchmarks/results-interval.md -json-out benchmarks/results-interval.json
make bench-go > benchmarks/go-bench.txt
```

`lithos-bench` creates a fresh directory under `.bench-data/` for every run.
It does not reuse or delete earlier runs.

## What these numbers mean

The indexed equality lookup is one treap descent and one document fetch. The
range query descends to a lower bound, walks 100 keys in order, applies the
filter and stops after 10 returned documents because the index supplies the
sort. The collection scan reads every document, which is why it grows linearly
with collection size.

The update and delete rates with `-sync=always` are dominated by one fsync per
operation, not by the data structure. The interval mode shows the same
operation without that fsync.

The dataset and all indexes fit in page cache. This is not a disk-bound
benchmark, a concurrent benchmark or a multi-node benchmark. One writer is
active at a time because writes take the per-collection lock. Insert throughput
excludes index creation.
