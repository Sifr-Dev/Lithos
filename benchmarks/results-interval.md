# Lithos benchmark results

- Date: 2025-05-16
- Host: AMD Ryzen 7 7435HS, 16 logical CPUs, linux/amd64
- Go: go1.27.4-X:nodwarf5
- Mode: in-process engine, client and server over loopback TCP; one synchronous client
- WAL sync: interval; batch insert size 500
- Dataset: 20000 documents, ~120-byte payload field, index on k
- Data directory size after run: 4.8 MiB

| workload | operations | elapsed | rate | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany | 20000 docs | 0.212s | 94377 docs/s | - | - |
| indexed equality (k = value) | 300 | - | - | 34.071µs | 60.714µs |
| indexed range + sort + limit 10 | 300 | - | - | 47.582µs | 78.697µs |
| collection scan (unindexed payload =) | 100 | - | - | 3.600831ms | 5.10406ms |
| updateOne ($inc by _id) | 2000 | 0.118s | 16967 ops/s | - | - |
| deleteOne (by _id) | 2000 | 0.094s | 21291 ops/s | - | - |
| aggregation ($match + $group), 20 groups | 20 | - | - | 5.453891ms | 8.310314ms |

Documents after deletes: 18096. Data directory: `.bench-data/interval`.

## Methodology and limitations

- Each operation is a full OP_MSG round trip on loopback, measured per call; cursor draining is included.
- Insert throughput excludes client setup and index creation.
- Latency percentiles are nearest-rank over the sample counts shown; the machine is a shared laptop (CPU frequency scaling enabled).
- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.
- All data fits in page cache and the working set is in memory; these numbers are not a disk-bound or multi-node benchmark.
- Single writer at a time due to the per-collection lock; the benchmark uses one client and does not measure concurrent throughput.
