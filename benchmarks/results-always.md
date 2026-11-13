# Lithos benchmark results

- Date: 2025-11-12
- Host: AMD Ryzen 7 7435HS, 16 logical CPUs, linux/amd64
- Go: go1.27.4-X:nodwarf5
- Mode: in-process engine and server, client over loopback TCP; one synchronous client
- WAL sync: always; batch insert size 500
- Dataset: 20000 documents, 120-byte payload field, index on k
- Data directory size after run: 4.5 MiB

| workload | operations | elapsed | rate | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany | 20000 docs | 0.235s | 84928 docs/s | - | - |
| indexed equality (k = value) | 300 | - | - | 24 µs | 46 µs |
| indexed range + sort + limit 10 | 300 | - | - | 38 µs | 76 µs |
| collection scan (unindexed payload =) | 100 | - | - | 3.37 ms | 5.12 ms |
| updateOne ($inc by _id) | 2000 | 3.705s | 540 ops/s | - | - |
| deleteOne (by _id) | 2000 | 3.523s | 568 ops/s | - | - |
| aggregation ($match + $group), 20 groups | 20 | - | - | 3.88 ms | 5.24 ms |

Documents after deletes: 18000.

## Methodology and limitations

- single synchronous client over loopback TCP; one writer at a time
- working set fits in page cache; not a disk-bound or multi-node benchmark
- latency is per OP_MSG round trip and includes cursor draining
- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.
- Latency percentiles are nearest-rank over the sample counts shown.

