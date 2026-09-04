// Command lithos-bench measures end-to-end performance against a local server.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Sifr-Dev/Lithos/client"
	"github.com/Sifr-Dev/Lithos/internal/bson"
	"github.com/Sifr-Dev/Lithos/internal/engine"
	"github.com/Sifr-Dev/Lithos/internal/storage"
	"github.com/Sifr-Dev/Lithos/internal/wire"
)

type latency struct {
	P50US   int64 `json:"p50_us"`
	P95US   int64 `json:"p95_us"`
	Samples int   `json:"samples"`
}

type results struct {
	InsertDocsPerSecond   float64 `json:"insert_docs_per_second"`
	InsertElapsedSeconds  float64 `json:"insert_elapsed_seconds"`
	IndexedEquality       latency `json:"indexed_equality"`
	IndexedRangeSortLimit latency `json:"indexed_range_sort_limit"`
	CollectionScan        latency `json:"collection_scan"`
	Aggregation           latency `json:"aggregation"`
	UpdateOpsPerSecond    float64 `json:"update_ops_per_second"`
	UpdateElapsedSeconds  float64 `json:"update_elapsed_seconds"`
	DeleteOpsPerSecond    float64 `json:"delete_ops_per_second"`
	DeleteElapsedSeconds  float64 `json:"delete_elapsed_seconds"`
	FinalDocuments        int64   `json:"final_documents"`
	DataDirBytes          int64   `json:"data_dir_bytes"`
}

type hardware struct {
	CPU         string `json:"cpu"`
	LogicalCPUs int    `json:"logical_cpus"`
	OS          string `json:"os"`
	Go          string `json:"go"`
}

type config struct {
	Docs         int    `json:"docs"`
	BatchSize    int    `json:"batch_size"`
	WALSync      string `json:"wal_sync"`
	QuerySamples int    `json:"query_samples"`
	UpdateOps    int    `json:"update_ops"`
	DeleteOps    int    `json:"delete_ops"`
	PayloadBytes int    `json:"payload_bytes"`
}

type report struct {
	GeneratedAt string   `json:"generated_at"`
	Hardware    hardware `json:"hardware"`
	Config      config   `json:"config"`
	Results     results  `json:"results"`
	Limitations []string `json:"limitations"`
}

// version is stamped at build time with -ldflags "-X main.version=<version>".
var version = "0.2.1"

func main() {
	var (
		showVersion = flag.Bool("version", false, "print the version and exit")
		docs        = flag.Int("docs", 20000, "documents to insert")
		queries     = flag.Int("queries", 300, "query samples")
		updates     = flag.Int("updates", 2000, "single-document updates")
		deletes     = flag.Int("deletes", 2000, "single-document deletes")
		batch       = flag.Int("batch", 500, "insert batch size")
		syncMode    = flag.String("sync", "always", "WAL fsync policy")
		dir         = flag.String("dir", ".bench-data", "parent data directory")
		out         = flag.String("out", "", "Markdown output path")
		jsonOut     = flag.String("json-out", "", "JSON output path")
	)
	flag.Parse()
	if *showVersion {
		fmt.Printf("lithos-bench %s\n", version)
		return
	}

	mode, err := storage.ParseSyncMode(*syncMode)
	if err != nil {
		fatal(err)
	}
	dataDir := filepath.Join(*dir, fmt.Sprintf("%s-%d", mode, time.Now().UnixNano()))
	eng, err := engine.Open(engine.Options{
		Dir:             dataDir,
		Sync:            mode,
		CheckpointBytes: 1 << 30,
		CheckpointOps:   1 << 30,
	})
	if err != nil {
		fatal(err)
	}
	defer eng.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal(err)
	}
	srv := wire.NewServer(eng, nil)
	go srv.Serve(ln)
	defer srv.Close()

	c, err := client.Dial(ln.Addr().String())
	if err != nil {
		fatal(err)
	}
	defer c.Close()

	rep := report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Hardware: hardware{
			CPU:         cpuModel(),
			LogicalCPUs: runtime.NumCPU(),
			OS:          runtime.GOOS + "/" + runtime.GOARCH,
			Go:          runtime.Version(),
		},
		Config: config{
			Docs:         *docs,
			BatchSize:    *batch,
			WALSync:      mode.String(),
			QuerySamples: *queries,
			UpdateOps:    *updates,
			DeleteOps:    *deletes,
			PayloadBytes: 120,
		},
		Limitations: []string{
			"single synchronous client over loopback TCP; one writer at a time",
			"working set fits in page cache; not a disk-bound or multi-node benchmark",
			"latency is per OP_MSG round trip and includes cursor draining",
		},
	}

	run(&rep, c, dataDir, *docs, *queries, *updates, *deletes, *batch)
	if err := writeOutputs(rep, *out, *jsonOut); err != nil {
		fatal(err)
	}
}

func run(rep *report, c *client.Client, dataDir string, docs, queries, updates, deletes, batch int) {
	payload := strings.Repeat("x", rep.Config.PayloadBytes)
	if err := c.Ping("bench"); err != nil {
		fatal(err)
	}

	start := time.Now()
	for i := 0; i < docs; i += batch {
		n := batch
		if i+n > docs {
			n = docs - i
		}
		batchDocs := make([]bson.Doc, 0, n)
		for j := 0; j < n; j++ {
			id := i + j
			batchDocs = append(batchDocs, bson.D(
				bson.F("_id", int32(id)),
				bson.F("k", int32(id)),
				bson.F("bucket", int32(id%100)),
				bson.F("payload", payload),
			))
		}
		if _, err := c.InsertMany("bench", "docs", batchDocs); err != nil {
			fatal(err)
		}
	}
	elapsed := time.Since(start)
	rep.Results.InsertDocsPerSecond = float64(docs) / elapsed.Seconds()
	rep.Results.InsertElapsedSeconds = elapsed.Seconds()

	if err := c.CreateIndex("bench", "docs", "k_1", bson.D(bson.F("k", int32(1))), false, false); err != nil {
		fatal(err)
	}

	equality := make([]time.Duration, 0, queries)
	for i := 0; i < queries; i++ {
		start := time.Now()
		_, err := c.Find("bench", "docs", client.FindOptions{
			Filter: bson.D(bson.F("k", int32(i%docs))),
			Limit:  1,
		})
		if err != nil {
			fatal(err)
		}
		equality = append(equality, time.Since(start))
	}
	rep.Results.IndexedEquality = stats(equality)

	ranges := make([]time.Duration, 0, queries)
	span := docs - 100
	if span < 1 {
		span = 1
	}
	for i := 0; i < queries; i++ {
		lo := int32((i * 37) % span)
		start := time.Now()
		_, err := c.Find("bench", "docs", client.FindOptions{
			Filter: bson.D(bson.F("k", bson.D(bson.F("$gte", lo), bson.F("$lt", lo+100)))),
			Sort:   bson.D(bson.F("k", int32(1))),
			Limit:  10,
		})
		if err != nil {
			fatal(err)
		}
		ranges = append(ranges, time.Since(start))
	}
	rep.Results.IndexedRangeSortLimit = stats(ranges)

	scans := make([]time.Duration, 0, queries)
	for i := 0; i < 100; i++ {
		start := time.Now()
		_, err := c.Find("bench", "docs", client.FindOptions{
			Filter: bson.D(bson.F("payload", fmt.Sprintf("missing-%d", i))),
		})
		if err != nil {
			fatal(err)
		}
		scans = append(scans, time.Since(start))
	}
	rep.Results.CollectionScan = stats(scans)

	aggs := make([]time.Duration, 0, 20)
	pipeline := []bson.Doc{
		bson.D(bson.F("$match", bson.D(bson.F("bucket", bson.D(bson.F("$lt", int32(20))))))),
		bson.D(bson.F("$group", bson.D(
			bson.F("_id", "$bucket"),
			bson.F("n", bson.D(bson.F("$sum", int32(1)))),
		))),
	}
	for i := 0; i < 20; i++ {
		start := time.Now()
		if _, err := c.Aggregate("bench", "docs", pipeline, 0); err != nil {
			fatal(err)
		}
		aggs = append(aggs, time.Since(start))
	}
	rep.Results.Aggregation = stats(aggs)

	start = time.Now()
	for i := 0; i < updates; i++ {
		if _, err := c.UpdateOne("bench", "docs",
			bson.D(bson.F("_id", int32(i%docs))),
			bson.D(bson.F("$inc", bson.D(bson.F("bucket", int32(1)))))); err != nil {
			fatal(err)
		}
	}
	updateElapsed := time.Since(start)
	rep.Results.UpdateOpsPerSecond = float64(updates) / updateElapsed.Seconds()
	rep.Results.UpdateElapsedSeconds = updateElapsed.Seconds()

	start = time.Now()
	for i := 0; i < deletes; i++ {
		if _, err := c.DeleteOne("bench", "docs", bson.D(bson.F("_id", int32(i)))); err != nil {
			fatal(err)
		}
	}
	deleteElapsed := time.Since(start)
	rep.Results.DeleteOpsPerSecond = float64(deletes) / deleteElapsed.Seconds()
	rep.Results.DeleteElapsedSeconds = deleteElapsed.Seconds()

	n, err := c.Count("bench", "docs", nil)
	if err != nil {
		fatal(err)
	}
	rep.Results.FinalDocuments = n
	rep.Results.DataDirBytes = dirSize(dataDir)
}

func stats(samples []time.Duration) latency {
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return latency{
		P50US:   pct(samples, 50).Microseconds(),
		P95US:   pct(samples, 95).Microseconds(),
		Samples: len(samples),
	}
}

func pct(samples []time.Duration, p float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100*float64(len(samples)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(samples) {
		idx = len(samples) - 1
	}
	return samples[idx]
}

func writeOutputs(rep report, mdPath, jsonPath string) error {
	if mdPath != "" {
		if err := os.MkdirAll(filepath.Dir(mdPath), 0o755); err != nil && filepath.Dir(mdPath) != "." {
			return err
		}
		if err := os.WriteFile(mdPath, []byte(markdown(rep)), 0o644); err != nil {
			return err
		}
	}
	if jsonPath != "" {
		if err := os.MkdirAll(filepath.Dir(jsonPath), 0o755); err != nil && filepath.Dir(jsonPath) != "." {
			return err
		}
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		if err := os.WriteFile(jsonPath, b, 0o644); err != nil {
			return err
		}
	}
	if mdPath == "" && jsonPath == "" {
		fmt.Print(markdown(rep))
	}
	return nil
}

func markdown(rep report) string {
	r := rep.Results
	var b strings.Builder
	fmt.Fprintf(&b, "# Lithos benchmark results\n\n")
	fmt.Fprintf(&b, "- Date: %s\n", rep.GeneratedAt[:10])
	fmt.Fprintf(&b, "- Host: %s, %d logical CPUs, %s\n", rep.Hardware.CPU, rep.Hardware.LogicalCPUs, rep.Hardware.OS)
	fmt.Fprintf(&b, "- Go: %s\n", rep.Hardware.Go)
	fmt.Fprintf(&b, "- Mode: in-process engine and server, client over loopback TCP; one synchronous client\n")
	fmt.Fprintf(&b, "- WAL sync: %s; batch insert size %d\n", rep.Config.WALSync, rep.Config.BatchSize)
	fmt.Fprintf(&b, "- Dataset: %d documents, %d-byte payload field, index on k\n", rep.Config.Docs, rep.Config.PayloadBytes)
	fmt.Fprintf(&b, "- Data directory size after run: %s\n\n", humanBytes(r.DataDirBytes))
	fmt.Fprintf(&b, "| workload | operations | elapsed | rate | p50 | p95 |\n")
	fmt.Fprintf(&b, "|---|---:|---:|---:|---:|---:|\n")
	fmt.Fprintf(&b, "| insertMany | %d docs | %s | %.0f docs/s | - | - |\n", rep.Config.Docs, seconds(r.InsertElapsedSeconds), r.InsertDocsPerSecond)
	fmt.Fprintf(&b, "| indexed equality (k = value) | %d | - | - | %s | %s |\n", r.IndexedEquality.Samples, micro(r.IndexedEquality.P50US), micro(r.IndexedEquality.P95US))
	fmt.Fprintf(&b, "| indexed range + sort + limit 10 | %d | - | - | %s | %s |\n", r.IndexedRangeSortLimit.Samples, micro(r.IndexedRangeSortLimit.P50US), micro(r.IndexedRangeSortLimit.P95US))
	fmt.Fprintf(&b, "| collection scan (unindexed payload =) | %d | - | - | %s | %s |\n", r.CollectionScan.Samples, micro(r.CollectionScan.P50US), micro(r.CollectionScan.P95US))
	fmt.Fprintf(&b, "| updateOne ($inc by _id) | %d | %s | %.0f ops/s | - | - |\n", rep.Config.UpdateOps, seconds(r.UpdateElapsedSeconds), r.UpdateOpsPerSecond)
	fmt.Fprintf(&b, "| deleteOne (by _id) | %d | %s | %.0f ops/s | - | - |\n", rep.Config.DeleteOps, seconds(r.DeleteElapsedSeconds), r.DeleteOpsPerSecond)
	fmt.Fprintf(&b, "| aggregation ($match + $group), 20 groups | %d | - | - | %s | %s |\n", r.Aggregation.Samples, micro(r.Aggregation.P50US), micro(r.Aggregation.P95US))
	fmt.Fprintf(&b, "\nDocuments after deletes: %d.\n\n", r.FinalDocuments)
	fmt.Fprintf(&b, "## Methodology and limitations\n\n")
	for _, l := range rep.Limitations {
		fmt.Fprintf(&b, "- %s\n", l)
	}
	fmt.Fprintf(&b, "- The collection-scan workload is intentionally unindexed and grows linearly with collection size; indexed workloads do not.\n")
	fmt.Fprintf(&b, "- Latency percentiles are nearest-rank over the sample counts shown.\n")
	return b.String()
}

func micro(us int64) string {
	if us < 1000 {
		return fmt.Sprintf("%d µs", us)
	}
	return fmt.Sprintf("%.2f ms", float64(us)/1000)
}

func seconds(s float64) string {
	return fmt.Sprintf("%.3fs", s)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			n += info.Size()
		}
		return nil
	})
	return n
}

func cpuModel() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "model name") {
			if _, v, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return "unknown"
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "lithos-bench: %v\n", err)
	os.Exit(1)
}
