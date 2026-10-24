// Package exec runs a parsed SQL statement against a Lithos server and returns
// rows in a shape a caller can print. It is the piece that decides whether a
// SELECT becomes a find or an aggregation pipeline.
package exec

import (
	"fmt"

	"github.com/Sifr-Dev/lithos-sql/bson"
	"github.com/Sifr-Dev/lithos-sql/driver"
	"github.com/Sifr-Dev/lithos-sql/sql"
	"github.com/Sifr-Dev/lithos-sql/translate"
)

// Result is the outcome of one statement.
type Result struct {
	Columns []string
	Rows    [][]any
	Message string
}

// Session binds a connection to a database name.
type Session struct {
	Conn *driver.Conn
	DB   string
}

// Execute runs one statement.
func (s *Session) Execute(st sql.Statement) (Result, error) {
	switch v := st.(type) {
	case *sql.CreateTable:
		return s.createTable(v)
	case *sql.Insert:
		return s.insert(v)
	case *sql.Select:
		return s.selectRows(v)
	case *sql.Update:
		return s.update(v)
	case *sql.Delete:
		return s.deleteRows(v)
	}
	return Result{}, fmt.Errorf("exec: unsupported statement %T", st)
}

func (s *Session) createTable(st *sql.CreateTable) (Result, error) {
	// Lithos creates a collection on first write, so a CREATE TABLE only needs
	// to exist when it carries a primary key, which becomes a unique index.
	var pk string
	for _, c := range st.Columns {
		if c.PrimaryKey {
			pk = c.Name
			break
		}
	}
	if pk == "" {
		return Result{Message: fmt.Sprintf("table %s is ready", st.Name)}, nil
	}
	keys := bson.D(bson.F(pk, int32(1)))
	if err := s.Conn.CreateIndex(s.DB, st.Name, pk+"_1", keys, true, false); err != nil {
		return Result{}, fmt.Errorf("exec: create primary key index on %s: %w", pk, err)
	}
	return Result{Message: fmt.Sprintf("table %s is ready, primary key %s", st.Name, pk)}, nil
}

func (s *Session) insert(st *sql.Insert) (Result, error) {
	docs, err := translate.Documents(st)
	if err != nil {
		return Result{}, err
	}
	n, err := s.Conn.Insert(s.DB, st.Table, docs)
	if err != nil {
		return Result{}, err
	}
	return Result{Message: fmt.Sprintf("%d row(s) inserted into %s", n, st.Table)}, nil
}

func (s *Session) selectRows(st *sql.Select) (Result, error) {
	if usesAggregate(st) {
		return s.aggregate(st)
	}
	filter, err := translate.Filter(st.Where)
	if err != nil {
		return Result{}, err
	}
	opts := driver.FindOptions{Filter: filter, Sort: translate.Sort(st.OrderBy, st.Desc)}
	if st.Offset != nil {
		opts.Skip = int32(*st.Offset)
	}
	if st.Limit != nil {
		opts.Limit = int32(*st.Limit)
	}
	docs, err := s.Conn.Find(s.DB, st.Table, opts)
	if err != nil {
		return Result{}, err
	}
	cols := selectColumns(st)
	if cols == nil && len(docs) > 0 {
		// SELECT *: take the column order from the first document, skipping the
		// server-assigned _id so the output matches what the table declares.
		for _, f := range docs[0] {
			if f.Key == "_id" {
				continue
			}
			cols = append(cols, f.Key)
		}
	}
	res := Result{Columns: cols, Rows: make([][]any, 0, len(docs))}
	for _, d := range docs {
		row := make([]any, len(cols))
		for i, c := range cols {
			row[i], _ = d.Get(c)
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

func (s *Session) aggregate(st *sql.Select) (Result, error) {
	stages, err := translate.Pipeline(st)
	if err != nil {
		return Result{}, err
	}
	docs, err := s.Conn.Aggregate(s.DB, st.Table, stages)
	if err != nil {
		return Result{}, err
	}
	cols := selectColumns(st)
	res := Result{Columns: cols, Rows: make([][]any, 0, len(docs))}
	for _, d := range docs {
		row := make([]any, len(cols))
		for i, c := range cols {
			row[i], _ = d.Get(c)
		}
		res.Rows = append(res.Rows, row)
	}
	return res, nil
}

func (s *Session) update(st *sql.Update) (Result, error) {
	filter, err := translate.Filter(st.Where)
	if err != nil {
		return Result{}, err
	}
	updateDoc, err := translate.UpdateDoc(st.Sets)
	if err != nil {
		return Result{}, err
	}
	n, err := s.Conn.Update(s.DB, st.Table, []driver.UpdateStatement{{
		Filter: filter,
		Update: updateDoc,
		Multi:  true,
	}})
	if err != nil {
		return Result{}, err
	}
	return Result{Message: fmt.Sprintf("%d row(s) updated in %s", n, st.Table)}, nil
}

func (s *Session) deleteRows(st *sql.Delete) (Result, error) {
	filter, err := translate.Filter(st.Where)
	if err != nil {
		return Result{}, err
	}
	n, err := s.Conn.Delete(s.DB, st.Table, []driver.DeleteStatement{{
		Filter: filter,
		Limit:  0,
	}})
	if err != nil {
		return Result{}, err
	}
	return Result{Message: fmt.Sprintf("%d row(s) deleted from %s", n, st.Table)}, nil
}

func usesAggregate(st *sql.Select) bool {
	if st.GroupBy != "" {
		return true
	}
	for _, item := range st.Items {
		if item.Aggregate != "" {
			return true
		}
	}
	return false
}

func selectColumns(st *sql.Select) []string {
	var cols []string
	for _, item := range st.Items {
		if item.Column == "*" && item.Aggregate == "" {
			// A bare SELECT * takes its columns from the first document.
			return nil
		}
		cols = append(cols, itemName(item))
	}
	return cols
}

func itemName(item sql.SelectItem) string {
	if item.Alias != "" {
		return item.Alias
	}
	if item.Aggregate == "" {
		return item.Column
	}
	if item.Column == "*" {
		return lower(item.Aggregate)
	}
	return lower(item.Aggregate) + "_" + item.Column
}

func lower(s string) string {
	out := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}
