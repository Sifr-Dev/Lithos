// Command lithos-sql is a small SQL front end for a Lithos server. It reads
// statements from standard input, one per line or terminated by a semicolon, and
// prints rows as tab-separated values.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Sifr-Dev/lithos-sql/bson"
	"github.com/Sifr-Dev/lithos-sql/driver"
	"github.com/Sifr-Dev/lithos-sql/exec"
	"github.com/Sifr-Dev/lithos-sql/sql"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:27017", "Lithos server address")
	db := flag.String("db", "sql", "database name")
	query := flag.String("q", "", "run one statement and exit")
	flag.Parse()

	conn, err := driver.Dial(*addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lithos-sql: cannot reach %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer conn.Close()

	session := &exec.Session{Conn: conn, DB: *db}

	if *query != "" {
		if err := runOne(session, *query); err != nil {
			fmt.Fprintf(os.Stderr, "lithos-sql: %v\n", err)
			os.Exit(1)
		}
		return
	}

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var buf strings.Builder
	for in.Scan() {
		line := strings.TrimSpace(in.Text())
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		if line == ".quit" || line == ".exit" {
			return
		}
		buf.WriteString(line)
		buf.WriteString(" ")
		if !strings.HasSuffix(line, ";") {
			continue
		}
		statement := strings.TrimSuffix(strings.TrimSpace(buf.String()), ";")
		buf.Reset()
		if statement == "" {
			continue
		}
		if err := runOne(session, statement); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
		}
	}
	if err := in.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "lithos-sql: read: %v\n", err)
		os.Exit(1)
	}
}

func runOne(session *exec.Session, text string) error {
	st, err := sql.Parse(text)
	if err != nil {
		return err
	}
	res, err := session.Execute(st)
	if err != nil {
		return err
	}
	if len(res.Columns) > 0 {
		fmt.Println(strings.Join(res.Columns, "\t"))
		for _, row := range res.Rows {
			fmt.Println(formatRow(row))
		}
		fmt.Printf("(%d row(s))\n", len(res.Rows))
		return nil
	}
	if res.Message != "" {
		fmt.Println(res.Message)
	}
	return nil
}

func formatRow(row []any) string {
	parts := make([]string, len(row))
	for i, v := range row {
		parts[i] = formatValue(v)
	}
	return strings.Join(parts, "\t")
}

func formatValue(v any) string {
	switch n := v.(type) {
	case nil:
		return "NULL"
	case string:
		return n
	case bool:
		if n {
			return "true"
		}
		return "false"
	case int32:
		return fmt.Sprintf("%d", n)
	case int64:
		return fmt.Sprintf("%d", n)
	case float64:
		return fmt.Sprintf("%v", n)
	case bson.Doc, bson.Array:
		return "<nested>"
	}
	return fmt.Sprintf("%v", v)
}
