# Lithos benchmark results

- Date: 2025-05-16
- Host: AMD Ryzen 7 7435HS, 16 logical CPUs, linux/amd64
- Go: go1.27.4-X:nodwarf5
- Mode: in-process engine, client and server over loopback TCP; one synchronous client
- WAL sync: always; batch insert size 500
- Dataset: 20000 documents, ~120-byte payload field, index on k
- Data directory size after run: 4.8 MiB

| workload | operations | elapsed | rate | p50 | p95 |
|---|---:|---:|---:|---:|---:|
| insertMany | 20000 docs | 0.242s | 82567 docs/s | - | - |
| indexed equality (k = value) | 300 | - | - | 33.189µs | 45.758µs |
| indexed range + sort + limit 10 | 300 | - | - | 46.561µs | 93.001µs |
| collection scan (unindexed payload =) | 100 | - | - | 3.766042ms | 5.194826ms |
| updateOne ($inc by _id) | 2000 | 2.604s | 768 ops/s | - | - |
| deleteOne (by _id) | 2000 | 2.469s | 810 ops/s | - | - |
| aggregation ($match + $group), 20 groups | 20 | - | - | 5.045171ms | 6.675632ms |

Documents after deletes: 18096. Data directory: `.bench-data/always`.

## Methodology and limitations

- Each operation is a full OP_MSG round trip on loopback, measured per call; cursor draining is included.
- Insert throughput excludes client setup and index creation.
- Latency percentiles are nearest-rank over the sample counts shown; the machine is a shared laptop (CPU frequency scaling enabled).
- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.
- All data fits in page cache and the working set is in memory; these numbers are not a disk-bound or multi-node benchmark.
- Single writer at a time due to the per-collection lock; the benchmark uses one client and does not measure concurrent throughput.
