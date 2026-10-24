# Verification — 2025-11-18

Built against the local Lithos checkout at `/home/sifr/Workspaces/sifr/repos/Lithos`
(no changes made there).

## Commands

```
cd lithos-sql && go test ./...                    # all packages ok, 45 test funcs
cd /home/sifr/Workspaces/sifr/repos/Lithos \
  && go build -o /tmp/opencode/lithosd ./cmd/lithosd
cd lithos-sql && go build -o /tmp/opencode/lithos-sql ./cmd/lithos-sql

LITHOSD_BIN=/tmp/opencode/lithosd go test ./...
# ok bson, driver, sql, translate, wire; 4 live tests PASS
# (TestLiveInsertFindCountDelete, TestLiveUpdate,
#  TestLiveCursorDraining, TestLiveIndexAndAggregate)

/tmp/opencode/lithosd -dir /tmp/opencode/lithos-data -addr 127.0.0.1:28112 &
python3 sim/run_sim.py \
  --lithos-sql /tmp/opencode/lithos-sql --addr 127.0.0.1:28112 \
  --seeds 3 --ops 40
# 3 seeds, 120 operations, 3 failing seed(s)  (exit 1)
```

## Differential result

Every seed fails exactly when a two-digit id is inserted, matching the bug the
README documents:

```
seed 1 step 23 after INSERT ... VALUES (13, 'delta', 26)
  sqlite: 1 2 3 4 5 6 7 8 11 12 13
  lithos: 1 2 13 3 4 5 6 7 8 11 12
seed 2 step 18 after INSERT ... VALUES (12, ...)
  lithos: 1 3 12 4 5 6 7 8 9 10 11
seed 3 step 38 after INSERT ... VALUES (18, ...)
  lithos: 3 6 18 7 11 12 13 14 15 16 17
```

Control run with single-digit ids only (`--seeds 3 --ops 6`):

```
seed 1: 6 operations agree
seed 2: 6 operations agree
seed 3: 6 operations agree
3 seeds, 18 operations, 0 failing seed(s)   (exit 0)
```

So the disagreement is the documented Lithos integer-`ORDER BY` defect, not the
SQL layer; no project code was changed.
