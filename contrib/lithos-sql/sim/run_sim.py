"""Deterministic simulation test: lithos-sql against SQLite.

The harness generates a seeded operation stream over one table, applies every
operation to both engines, and compares the whole table after each step. SQLite
is the oracle; a mismatch is printed with the operation that produced it, so a
failure is reproducible from the seed alone.

Usage:
    python3 sim/run_sim.py --lithos-sql /tmp/lithos-sql --addr 127.0.0.1:28112 \
        --seeds 3 --ops 40
"""

import argparse
import random
import sqlite3
import subprocess
import sys

COLUMNS = ["id", "name", "qty"]


def snapshot_sqlite(conn):
    cur = conn.execute("SELECT id, name, qty FROM items ORDER BY id")
    return [tuple(r) for r in cur.fetchall()]


def snapshot_lithos(binary, addr, db):
    out = subprocess.run(
        [binary, "-addr", addr, "-db", db, "-q", "SELECT id, name, qty FROM items ORDER BY id"],
        capture_output=True, text=True,
    )
    if out.returncode != 0:
        raise RuntimeError(f"lithos-sql failed: {out.stderr.strip()}")
    rows = []
    for line in out.stdout.splitlines():
        if line.startswith("id\t") or line.startswith("("):
            continue
        if not line.strip():
            continue
        parts = line.split("\t")
        if len(parts) != 3:
            raise RuntimeError(f"unexpected output line: {line!r}")
        rows.append((int(parts[0]), parts[1], int(parts[2])))
    return rows


def apply_sqlite(conn, statement):
    conn.execute(statement)
    conn.commit()


def apply_lithos(binary, addr, db, statement):
    out = subprocess.run(
        [binary, "-addr", addr, "-db", db, "-q", statement],
        capture_output=True, text=True,
    )
    if out.returncode != 0:
        raise RuntimeError(f"lithos-sql failed on {statement!r}: {out.stderr.strip()}")
    return out.stdout


def generate(seed, ops):
    rng = random.Random(seed)
    stream = []
    live_ids = []
    next_id = 1
    names = ["alpha", "beta", "gamma", "delta", "epsilon"]
    for _ in range(ops):
        choice = rng.random()
        if choice < 0.45 or not live_ids:
            name = rng.choice(names)
            qty = rng.randint(0, 50)
            stream.append(("insert", next_id, name, qty))
            live_ids.append(next_id)
            next_id += 1
        elif choice < 0.70:
            target = rng.choice(live_ids)
            qty = rng.randint(0, 50)
            stream.append(("update", target, qty))
        elif choice < 0.90:
            target = rng.choice(live_ids)
            stream.append(("delete", target))
            live_ids.remove(target)
        else:
            threshold = rng.randint(0, 50)
            stream.append(("select_gt", threshold))
    return stream


def statement_for(op):
    kind = op[0]
    if kind == "insert":
        _, i, name, qty = op
        return f"INSERT INTO items (id, name, qty) VALUES ({i}, '{name}', {qty})"
    if kind == "update":
        _, i, qty = op
        return f"UPDATE items SET qty = {qty} WHERE id = {i}"
    if kind == "delete":
        _, i = op
        return f"DELETE FROM items WHERE id = {i}"
    if kind == "select_gt":
        _, threshold = op
        return f"SELECT id, name, qty FROM items WHERE qty > {threshold} ORDER BY id"
    raise ValueError(kind)


def run_seed(seed, ops, binary, addr, db, verbose=False):
    stream = generate(seed, ops)
    lite = sqlite3.connect(":memory:")
    lite.execute("CREATE TABLE items (id INT PRIMARY KEY, name TEXT, qty INT)")
    subprocess.run([binary, "-addr", addr, "-db", db, "-q", "DELETE FROM items WHERE qty >= 0"],
                   capture_output=True, text=True)

    checked = 0
    for index, op in enumerate(stream):
        statement = statement_for(op)
        if op[0] == "select_gt":
            # A read is compared directly rather than through the table snapshot.
            lite_rows = [tuple(r) for r in lite.execute(
                f"SELECT id, name, qty FROM items WHERE qty > {op[1]} ORDER BY id").fetchall()]
            out = apply_lithos(binary, addr, db, statement)
            rows = []
            for line in out.splitlines():
                if line.startswith("id\t") or line.startswith("(") or not line.strip():
                    continue
                parts = line.split("\t")
                rows.append((int(parts[0]), parts[1], int(parts[2])))
            if rows != lite_rows:
                return f"seed {seed} step {index}: SELECT qty > {op[1]} differs\n  sqlite: {lite_rows}\n  lithos: {rows}"
            checked += 1
            continue

        apply_sqlite(lite, statement)
        apply_lithos(binary, addr, db, statement)
        want = snapshot_sqlite(lite)
        got = snapshot_lithos(binary, addr, db)
        if want != got:
            return (f"seed {seed} step {index} after {statement!r} differs\n"
                    f"  sqlite: {want}\n  lithos: {got}")
        checked += 1
        if verbose:
            print(f"  step {index}: {len(got)} rows")
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--lithos-sql", default="/tmp/lithos-sql")
    ap.add_argument("--addr", default="127.0.0.1:28112")
    ap.add_argument("--db", default="sim")
    ap.add_argument("--seeds", type=int, default=3)
    ap.add_argument("--ops", type=int, default=40)
    ap.add_argument("--start-seed", type=int, default=1)
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()

    failures = 0
    total = 0
    for seed in range(args.start_seed, args.start_seed + args.seeds):
        result = run_seed(seed, args.ops, args.lithos_sql, args.addr, args.db, args.verbose)
        total += args.ops
        if result:
            failures += 1
            print(result)
        else:
            print(f"seed {seed}: {args.ops} operations agree")
    print(f"\n{args.seeds} seeds, {total} operations, {failures} failing seed(s)")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
