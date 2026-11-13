# Lithos benchmark results

- Date: 2025-11-12
- Host: AMD Ryzen 7 7435HS, 16 logical CPUs, linux/amd64
- Go: go1.27.4-X:nodwarf5
- Mode: in-process engine and server, client over loopback TCP; one synchronous client
- WAL sync: interval; batch insert size 500
- Dataset: 20000 documents, 120-byte payload field, index on k
- Data directory size after run: 4.5 MiB

| workload | operations | elapsed | rate | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany | 20000 docs | 0.151s | 132730 docs/s | - | - |
| indexed equality (k = value) | 300 | - | - | 24 µs | 44 µs |
| indexed range + sort + limit 10 | 300 | - | - | 38 µs | 79 µs |
| collection scan (unindexed payload =) | 100 | - | - | 4.30 ms | 6.35 ms |
| updateOne ($inc by _id) | 2000 | 0.076s | 26165 ops/s | - | - |
| deleteOne (by _id) | 2000 | 0.065s | 30624 ops/s | - | - |
| aggregation ($match + $group), 20 groups | 20 | - | - | 4.93 ms | 8.37 ms |

Documents after deletes: 18000.

## Methodology and limitations

- single synchronous client over loopback TCP; one writer at a time
- working set fits in page cache; not a disk-bound or multi-node benchmark
- latency is per OP_MSG round trip and includes cursor draining
- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.
- Latency percentiles are nearest-rank over the sample counts shown.

