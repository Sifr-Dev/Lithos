# lithos-sql

A SQL front end for [Lithos](https://github.com/Sifr-Dev/Lithos), plus a differential simulation harness that checks it against SQLite.

Lithos stores BSON documents and speaks a subset of the MongoDB wire protocol. This project puts a small SQL surface on top of it without changing a line of Lithos: it speaks the wire protocol itself, translates SQL into Lithos commands, and returns rows.

## What works

```
CREATE TABLE people (id INT PRIMARY KEY, name TEXT, score INT);
INSERT INTO people (id, name, score) VALUES (1, 'a', 10), (2, 'b', 20);
SELECT id, name FROM people WHERE score > 5 ORDER BY score DESC LIMIT 10 OFFSET 0;
SELECT COUNT(*), SUM(score) FROM people GROUP BY name;
UPDATE people SET score = 99 WHERE id = 1;
DELETE FROM people WHERE id = 2;
```

- `CREATE TABLE` with a primary key, which becomes a unique index.
- `INSERT` with multiple rows.
- `SELECT` with `WHERE` (`=`, `!=`, `<`, `<=`, `>`, `>=`, `AND`, `OR`, `NOT`), `ORDER BY ... ASC|DESC`, `LIMIT`, `OFFSET`, `GROUP BY`, and `COUNT`/`SUM`/`AVG`/`MIN`/`MAX`.
- `UPDATE ... SET ... WHERE` and `DELETE ... WHERE`.
- A REPL: statements from standard input terminated by a semicolon, or one statement with `-q`.

## How it is built

| Package | What it does |
|---|---|
| `sql/` | lexer and recursive-descent parser producing an AST |
| `bson/` | BSON encode and decode for the types Lithos uses |
| `wire/` | OP_MSG framing, sections, document sequences |
| `driver/` | a client over `net.Conn`: find with cursor draining, insert, update, delete, count, aggregate, indexes |
| `translate/` | AST to filter documents, sort documents, update documents and aggregation pipelines |
| `exec/` | runs a statement and returns rows |
| `cmd/lithos-sql` | the REPL |
| `sim/` | the differential simulation harness |

The BSON codec and the wire client are written here rather than imported because the packages inside the Lithos module are internal to that module, so a separate program cannot import them. Writing them also keeps this project free of any dependency on a particular Lithos build.

## Verification

48 tests, run with `go test ./...`.

- 13 parser tests, 12 BSON tests (one of which checks `{"hello": "world"}` encodes to the exact bytes printed in the BSON specification), 7 wire tests, 12 translation tests.
- 4 live tests that start the real `lithosd` binary on a free port in a temporary directory and exercise insert, find with filter and sort, count, delete, update, cursor draining across batches, index creation and aggregation. They skip themselves when `LITHOSD_BIN` is not set, so the unit suite runs without the server.
- The simulation harness: `python3 sim/run_sim.py --addr 127.0.0.1:27017 --seeds 3 --ops 40`. It generates a seeded operation stream, applies each operation to lithos-sql and to Python's `sqlite3`, and compares the entire table after every step, plus a direct comparison of filtered selects.

## What the simulation found

`ORDER BY` on an integer column does not come back in order once values pass 9.

Insert ids 1 through 13 in order into a table with an `INT PRIMARY KEY`, then:

```
SELECT id FROM a ORDER BY id
```

returns `1 2 11 12 13 3 4 5 6 7 8 9 10`. Delete 9 and 10 and it returns `1 2 13 3 4 5 6 7 8 11 12`. The order is neither numeric (10 would sit before 11) nor lexicographic (11 would sit before 2), so it is only partially ordered.

My reading, which I have not confirmed by reading the comparison code, is that the engine's ordered index is keyed by a stringified key, so an indexed scan and a numeric comparison disagree. Whatever the cause, it is in Lithos, not in this SQL layer, and I have not changed Lithos.

Until that is fixed, treat `ORDER BY` on an integer column as unreliable, and sort in the caller when the order matters.

## What it does not do

- No joins. One table per statement.
- No transactions. Each statement is one command.
- No `ALTER TABLE`, no `DROP TABLE`, no views.
- No SQL `NULL` semantics. `WHERE a = NULL` is a comparison against null, not an unknown.
- No type checking on insert: a column declared `INT` will happily hold a string, because Lithos is schemaless and this layer does not enforce a schema.
- No authentication or TLS. Lithos has none.

## Running it

```
go build -o /tmp/lithosd ./...   # in a Lithos checkout: go build -o /tmp/lithosd ./cmd/lithosd
/tmp/lithosd -dir /tmp/data -addr 127.0.0.1:27017

go build -o /tmp/lithos-sql ./cmd/lithos-sql
/tmp/lithos-sql -addr 127.0.0.1:27017 -db demo
```

## Licence

MIT. See [LICENSE](LICENSE).
