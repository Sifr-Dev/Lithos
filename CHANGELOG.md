# Changelog

All notable changes to Lithos are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.1] - 2026-12-03

Patch release: no functional change; the release workflow now checks out before
publishing so the tag builds its own release without manual upload.

## [0.2.0] - 2026-12-03

The first release that ships runnable binaries. The `v0.1.0` tag contains the
BSON codec, WAL, storage and engine packages but predates `cmd/`, so it cannot
build `lithosd`, `lithos` or `lithos-bench`.

### Added

- **Server.** `cmd/lithosd` runs the OP_MSG TCP server with flags for the data
  directory, listen address, WAL sync policy (`always`, `interval`, `never`),
  sync interval, checkpoint thresholds and `-version`, plus graceful shutdown
  on SIGINT and SIGTERM that checkpoints and closes the WAL.
- **CLI.** `cmd/lithos` provides `version`, `ping`, `insert`, `find`, `count`,
  `update`, `delete`, `aggregate`, `createindex`, `indexes`, `explain`, `drop`,
  `dropdb`, `dbs` and `collections`, with sort, projection, limit, skip, batch,
  upsert, multi, unique and sparse options, and extended JSON output.
- **Benchmark runner.** `cmd/lithos-bench` measures insert throughput, indexed
  equality and range-with-sort-and-limit latency, collection scans, aggregation,
  update and delete rates, and data directory size, writing Markdown and JSON
  reports and supporting `-version`.
- **Documentation set.** `docs/architecture.md`, `docs/verification.md`,
  `docs/benchmarks.md` and `docs/limits.md` cover the write path, recovery,
  indexes, planner, wire protocol, test inventory, measured results and the
  supported boundary.
- **Release workflow.** `.github/workflows/release.yml` runs vet and the test
  suite, cross-compiles the three binaries with CGO disabled for linux and
  darwin on amd64 and arm64 and windows on amd64, builds reproducible tar and
  zip archives, writes `SHA256SUMS` and attaches everything to the tag's GitHub
  Release.
- **Distribution packaging.** Debian, Fedora, openSUSE, Gentoo and Nix recipes
  under `packaging/` install `lithosd`, `lithos` and `lithos-bench` and stamp
  the package version into the binaries.

### Changed

- Rewrote both READMEs around the intended audience, the quick-start transcript
  and the explicit non-goals, and refreshed the verification numbers.
- Refreshed the committed benchmark results with elapsed times and measurements
  from the current host.
- Updated the brand assets to the v7 product mark and added light and dark
  horizontal lockups.
- `lithos`, `lithosd` and `lithos-bench` default to version `0.2.0`, and the
  release workflow strips the leading `v` from the tag so tagged builds report
  the bare version too.
- Extended `.gitignore` for build output, local data directories and packaging
  artefacts.

## [0.1.0]

- Initial tag: BSON codec, CRC-framed WAL, checkpoint snapshots, ordered
  indexes, query planner, aggregation and OP_MSG wire handling, with the Go
  client and engine tests. No command packages.
