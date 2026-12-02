# Lithos benchmark results

- Date: 2026-12-02
- Host: AMD Ryzen 7 7435HS, 16 logical CPUs, linux/amd64
- Go: go1.27.4-X:nodwarf5
- Mode: in-process engine and server, client over loopback TCP; one synchronous client
- WAL sync: interval; batch insert size 500
- Dataset: 20000 documents, 120-byte payload field, index on k
- Data directory size after run: 4.5 MiB

| workload | operations | elapsed | rate | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany | 20000 docs | - | 153923 docs/s | - | - |
| indexed equality (k = value) | 300 | - | - | 20 µs | 29 µs |
| indexed range + sort + limit 10 | 300 | - | - | 30 µs | 64 µs |
| collection scan (unindexed payload =) | 100 | - | - | 2.55 ms | 3.65 ms |
| updateOne ($inc by _id) | 2000 | - | 29861 ops/s | - | - |
| deleteOne (by _id) | 2000 | - | 38154 ops/s | - | - |
| aggregation ($match + $group), 20 groups | 20 | - | - | 2.72 ms | 4.43 ms |

Documents after deletes: 18000.

## Methodology and limitations

- single synchronous client over loopback TCP; one writer at a time
- working set fits in page cache; not a disk-bound or multi-node benchmark
- latency is per OP_MSG round trip and includes cursor draining
- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.
- Latency percentiles are nearest-rank over the sample counts shown.
