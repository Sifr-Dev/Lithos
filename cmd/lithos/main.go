// Command lithos is the Lithos command-line client.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Sifr-Dev/Lithos/client"
	"github.com/Sifr-Dev/Lithos/internal/bson"
)

const usageText = `usage: lithos [-addr host:port] <command> [arguments]

commands:
  version
  ping
  insert <db> <coll> <json>
  find <db> <coll> [filter-json] [-sort json] [-projection json] [-limit n] [-skip n] [-batch n]
  count <db> <coll> [filter-json]
  update <db> <coll> <filter-json> <update-json> [-upsert] [-multi]
  delete <db> <coll> [filter-json] [-one]
  aggregate <db> <coll> <pipeline-json-array> [-batch n]
  createindex <db> <coll> <name> <key-json> [-unique] [-sparse]
  indexes <db> <coll>
  explain <db> <coll> [filter-json] [-sort json]
  drop <db> <coll>
  dropdb <db>
  dbs
  collections <db>

The default address is 127.0.0.1:27017. Documents are printed as extended JSON,
one per line.`

// version is stamped at build time with -ldflags "-X main.version=<version>".
var version = "0.2.0"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}

	addr := "127.0.0.1:27017"
	if args[0] == "-addr" || args[0] == "--addr" {
		if len(args) < 2 {
			fail("missing value for -addr")
		}
		addr = args[1]
		args = args[2:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "-version" || args[0] == "--version") {
		fmt.Println(version)
		return
	}
	command, rest := args[0], args[1:]

	c, err := client.Dial(addr)
	if err != nil {
		fail("connect to %s: %v", addr, err)
	}
	defer c.Close()

	switch command {
	case "help", "-h", "--help":
		fmt.Println(usageText)
	case "ping":
		need(rest, 0, "ping takes no arguments")
		reply, err := c.RunCommand("admin", bson.D(bson.F("ping", int32(1))))
		check(err)
		printDoc(reply)
	case "insert":
		need(rest, 3, "insert <db> <coll> <json>")
		doc := parseDoc(rest[2])
		id, err := c.InsertOne(rest[0], rest[1], doc)
		check(err)
		printDoc(bson.D(bson.F("n", int32(1)), bson.F("insertedId", id)))
	case "find":
		runFind(c, rest)
	case "count":
		need(rest, 2, "count <db> <coll> [filter-json]")
		var filter bson.Doc
		if len(rest) > 2 {
			filter = parseDoc(rest[2])
		}
		n, err := c.Count(rest[0], rest[1], filter)
		check(err)
		printDoc(bson.D(bson.F("n", n)))
	case "update":
		runUpdate(c, rest)
	case "delete":
		runDelete(c, rest)
	case "aggregate":
		runAggregate(c, rest)
	case "createindex":
		runCreateIndex(c, rest)
	case "indexes":
		need(rest, 2, "indexes <db> <coll>")
		docs, err := c.ListIndexes(rest[0], rest[1])
		check(err)
		printDocs(docs)
	case "explain":
		runExplain(c, rest)
	case "drop":
		need(rest, 2, "drop <db> <coll>")
		check(c.DropCollection(rest[0], rest[1]))
		printDoc(bson.D(bson.F("dropped", rest[0]+"."+rest[1])))
	case "dropdb":
		need(rest, 1, "dropdb <db>")
		check(c.DropDatabase(rest[0]))
		printDoc(bson.D(bson.F("dropped", rest[0])))
	case "dbs":
		need(rest, 0, "dbs takes no arguments")
		reply, err := c.RunCommand("admin", bson.D(bson.F("listDatabases", int32(1))))
		check(err)
		if v, ok := reply.Get("databases"); ok {
			if arr, ok := v.(bson.Array); ok {
				for _, item := range arr {
					if d, ok := item.(bson.Doc); ok {
						printDoc(d)
					}
				}
				return
			}
		}
		printDoc(reply)
	case "collections":
		need(rest, 1, "collections <db>")
		reply, err := c.RunCommand(rest[0], bson.D(bson.F("listCollections", int32(1))))
		check(err)
		if v, ok := reply.Get("cursor"); ok {
			if cur, ok := v.(bson.Doc); ok {
				if v, ok := cur.Get("firstBatch"); ok {
					if arr, ok := v.(bson.Array); ok {
						for _, item := range arr {
							if d, ok := item.(bson.Doc); ok {
								printDoc(d)
							}
						}
						return
					}
				}
			}
		}
		printDoc(reply)
	default:
		fmt.Fprintf(os.Stderr, "lithos: unknown command %q\n\n%s\n", command, usageText)
		os.Exit(2)
	}
}

func runFind(c *client.Client, args []string) {
	if len(args) < 2 {
		fail("find <db> <coll> [filter-json] [-sort json] [-projection json] [-limit n] [-skip n] [-batch n]")
	}
	db, coll := args[0], args[1]
	opts := client.FindOptions{}
	pos := []string{}
	rest := args[2:]
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "-sort":
			opts.Sort = parseDoc(flagValue(rest, &i, "-sort"))
		case "-projection":
			opts.Projection = parseDoc(flagValue(rest, &i, "-projection"))
		case "-limit":
			opts.Limit = int32(parseInt(flagValue(rest, &i, "-limit")))
		case "-skip":
			opts.Skip = int32(parseInt(flagValue(rest, &i, "-skip")))
		case "-batch":
			opts.BatchSize = int32(parseInt(flagValue(rest, &i, "-batch")))
		default:
			if strings.HasPrefix(rest[i], "-") {
				fail("find: unknown option %q", rest[i])
			}
			pos = append(pos, rest[i])
		}
	}
	if len(pos) > 1 {
		fail("find: too many positional arguments")
	}
	if len(pos) == 1 {
		opts.Filter = parseDoc(pos[0])
	}
	docs, err := c.Find(db, coll, opts)
	check(err)
	printDocs(docs)
}

func runUpdate(c *client.Client, args []string) {
	var upsert, multi bool
	pos := []string{}
	for _, a := range args {
		switch a {
		case "-upsert":
			upsert = true
		case "-multi":
			multi = true
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 4 {
		fail("update <db> <coll> <filter-json> <update-json> [-upsert] [-multi]")
	}
	filter, update := parseDoc(pos[2]), parseDoc(pos[3])
	var (
		res client.UpdateResult
		err error
	)
	switch {
	case upsert && multi:
		res, err = updateWithOptions(c, pos[0], pos[1], filter, update)
	case upsert:
		res, err = c.Upsert(pos[0], pos[1], filter, update)
	case multi:
		res, err = c.UpdateMany(pos[0], pos[1], filter, update)
	default:
		res, err = c.UpdateOne(pos[0], pos[1], filter, update)
	}
	check(err)
	out := bson.D(bson.F("matched", res.Matched), bson.F("modified", res.Modified))
	if res.Upserted != nil {
		out = out.Set("upserted", res.Upserted)
	}
	printDoc(out)
}

func runDelete(c *client.Client, args []string) {
	one := false
	pos := []string{}
	for _, a := range args {
		if a == "-one" {
			one = true
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) < 2 || len(pos) > 3 {
		fail("delete <db> <coll> [filter-json] [-one]")
	}
	var filter bson.Doc
	if len(pos) == 3 {
		filter = parseDoc(pos[2])
	}
	var (
		n   int64
		err error
	)
	if one {
		n, err = c.DeleteOne(pos[0], pos[1], filter)
	} else {
		n, err = c.DeleteMany(pos[0], pos[1], filter)
	}
	check(err)
	printDoc(bson.D(bson.F("deleted", n)))
}

func runAggregate(c *client.Client, args []string) {
	if len(args) < 3 {
		fail("aggregate <db> <coll> <pipeline-json-array> [-batch n]")
	}
	db, coll := args[0], args[1]
	pipeline := parseDocArray(args[2])
	batch := int32(0)
	for i := 3; i < len(args); i++ {
		switch args[i] {
		case "-batch":
			batch = int32(parseInt(flagValue(args, &i, "-batch")))
		default:
			fail("aggregate: unknown argument %q", args[i])
		}
	}
	docs, err := c.Aggregate(db, coll, pipeline, batch)
	check(err)
	printDocs(docs)
}

func runCreateIndex(c *client.Client, args []string) {
	var unique, sparse bool
	pos := []string{}
	for _, a := range args {
		switch a {
		case "-unique":
			unique = true
		case "-sparse":
			sparse = true
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 4 {
		fail("createindex <db> <coll> <name> <key-json> [-unique] [-sparse]")
	}
	check(c.CreateIndex(pos[0], pos[1], pos[2], parseDoc(pos[3]), unique, sparse))
	printDoc(bson.D(bson.F("createdIndex", pos[2])))
}

func runExplain(c *client.Client, args []string) {
	if len(args) < 2 {
		fail("explain <db> <coll> [filter-json] [-sort json]")
	}
	db, coll := args[0], args[1]
	inner := bson.D(bson.F("find", coll))
	pos := []string{}
	rest := args[2:]
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "-sort":
			inner = inner.Set("sort", parseDoc(flagValue(rest, &i, "-sort")))
		default:
			if strings.HasPrefix(rest[i], "-") {
				fail("explain: unknown option %q", rest[i])
			}
			pos = append(pos, rest[i])
		}
	}
	if len(pos) > 1 {
		fail("explain: too many positional arguments")
	}
	if len(pos) == 1 {
		inner = inner.Set("filter", parseDoc(pos[0]))
	}
	reply, err := c.RunCommand(db, bson.D(bson.F("explain", inner)))
	check(err)
	printPretty(reply)
}

// updateWithOptions sends the full update form for upsert plus multi, which the
// typed helpers do not expose together.
func updateWithOptions(c *client.Client, db, coll string, filter, update bson.Doc) (client.UpdateResult, error) {
	u := bson.D(bson.F("q", filter), bson.F("u", update), bson.F("upsert", true), bson.F("multi", true))
	reply, err := c.RunCommand(db, bson.D(bson.F("update", coll), bson.F("updates", bson.Array{u})))
	if err != nil {
		return client.UpdateResult{}, err
	}
	var res client.UpdateResult
	if v, ok := reply.Get("n"); ok {
		res.Matched, _ = number(v)
	}
	if v, ok := reply.Get("nModified"); ok {
		res.Modified, _ = number(v)
	}
	if v, ok := reply.Get("upserted"); ok {
		if arr, ok := v.(bson.Array); ok && len(arr) > 0 {
			if d, ok := arr[0].(bson.Doc); ok {
				res.Upserted, _ = d.Get("_id")
			}
		}
	}
	return res, nil
}

func number(v any) (int64, bool) {
	switch x := v.(type) {
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	}
	return 0, false
}

func parseDoc(s string) bson.Doc {
	d, err := bson.ParseJSON([]byte(s))
	check(err)
	return d
}

func parseDocArray(s string) []bson.Doc {
	d, err := bson.ParseJSONArray([]byte(s))
	check(err)
	return d
}

func parseInt(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		fail("invalid integer %q: %v", s, err)
	}
	return n
}

func flagValue(args []string, i *int, name string) string {
	if *i+1 >= len(args) {
		fail("%s needs a value", name)
	}
	*i = *i + 1
	return args[*i]
}

func need(args []string, n int, usage string) {
	if len(args) != n {
		fail(usage)
	}
}

func printDoc(d bson.Doc) {
	fmt.Println(d.String())
}

func printDocs(docs []bson.Doc) {
	for _, d := range docs {
		printDoc(d)
	}
}

func printPretty(d bson.Doc) {
	raw, err := json.Marshal(d)
	check(err)
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		check(err)
	}
	fmt.Println(out.String())
}

func check(err error) {
	if err != nil {
		fail("%v", err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "lithos: "+format+"\n", args...)
	os.Exit(1)
}
