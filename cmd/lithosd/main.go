// Command lithosd runs the Lithos server.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Sifr-Dev/Lithos/internal/engine"
	"github.com/Sifr-Dev/Lithos/internal/storage"
	"github.com/Sifr-Dev/Lithos/internal/wire"
)

// version is stamped at build time with -ldflags "-X main.version=<version>".
var version = "0.2.1"

func main() {
	var (
		showVersion     = flag.Bool("version", false, "print the version and exit")
		dir             = flag.String("dir", "./lithos-data", "data directory")
		addr            = flag.String("addr", "127.0.0.1:27017", "listen address")
		syncMode        = flag.String("sync", "always", "WAL fsync policy: always, interval or never")
		syncInterval    = flag.Duration("sync-interval", 100*time.Millisecond, "fsync interval when -sync=interval")
		checkpointBytes = flag.Int64("checkpoint-bytes", 32<<20, "checkpoint after the WAL reaches this many bytes")
		checkpointOps   = flag.Int64("checkpoint-ops", 20000, "checkpoint after this many write operations")
	)
	flag.Parse()
	if *showVersion {
		fmt.Printf("lithosd %s\n", version)
		return
	}
	if flag.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "lithosd: unexpected arguments: %v\n", flag.Args())
		os.Exit(2)
	}

	mode, err := storage.ParseSyncMode(*syncMode)
	if err != nil {
		log.Fatalf("lithosd: %v", err)
	}
	eng, err := engine.Open(engine.Options{
		Dir:             *dir,
		Sync:            mode,
		SyncInterval:    *syncInterval,
		CheckpointBytes: *checkpointBytes,
		CheckpointOps:   *checkpointOps,
	})
	if err != nil {
		log.Fatalf("lithosd: open %s: %v", *dir, err)
	}

	srv := wire.NewServer(eng, func(format string, args ...any) {
		log.Printf(format, args...)
	})
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		eng.Close()
		log.Fatalf("lithosd: listen on %s: %v", *addr, err)
	}
	errc := make(chan error, 1)
	go func() {
		errc <- srv.Serve(ln)
	}()

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	log.Printf("listening on %s, data %s, sync %s", ln.Addr(), *dir, mode)

	var serveErr error
	select {
	case sig := <-sigc:
		log.Printf("received %s, shutting down", sig)
	case serveErr = <-errc:
	}
	if err := srv.Close(); err != nil {
		log.Printf("close server: %v", err)
	}
	if err := eng.Close(); err != nil {
		log.Printf("close engine: %v", err)
		os.Exit(1)
	}
	if serveErr != nil {
		log.Printf("serve: %v", serveErr)
		os.Exit(1)
	}
}
