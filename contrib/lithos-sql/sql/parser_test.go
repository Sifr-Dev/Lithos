package sql

import (
	"reflect"
	"testing"
)

func TestLexBasic(t *testing.T) {
	toks, err := Lex("SELECT id, name FROM people WHERE id >= 10")
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	want := []string{"SELECT", "id", ",", "name", "FROM", "people", "WHERE", "id", ">=", "10"}
	if len(toks) != len(want)+1 { // +1 for EOF
		t.Fatalf("got %d tokens, want %d: %v", len(toks), len(want)+1, toks)
	}
	for i, w := range want {
		if toks[i].Text != w {
			t.Errorf("token %d = %q, want %q", i, toks[i].Text, w)
		}
	}
	if toks[len(toks)-1].Kind != EOF {
		t.Errorf("last token is not EOF")
	}
}

func TestLexStringEscapes(t *testing.T) {
	toks, err := Lex("INSERT INTO t (a) VALUES ('it''s fine')")
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	var got string
	for _, tk := range toks {
		if tk.Kind == String {
			got = tk.Text
		}
	}
	if got != "it's fine" {
		t.Errorf("string = %q, want %q", got, "it's fine")
	}
}

func TestLexUnterminatedString(t *testing.T) {
	if _, err := Lex("SELECT 'oops"); err == nil {
		t.Fatal("expected an error for an unterminated string")
	}
}

func TestLexComment(t *testing.T) {
	toks, err := Lex("SELECT id -- the id\nFROM t")
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	for _, tk := range toks {
		if tk.Text == "--" {
			t.Fatalf("comment leaked into tokens: %v", toks)
		}
	}
}

func TestParseCreateTable(t *testing.T) {
	st, err := Parse("CREATE TABLE people (id INT PRIMARY KEY, name TEXT, score REAL)")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ct, ok := st.(*CreateTable)
	if !ok {
		t.Fatalf("got %T, want *CreateTable", st)
	}
	if ct.Name != "people" || len(ct.Columns) != 3 {
		t.Fatalf("unexpected table: %+v", ct)
	}
	if !ct.Columns[0].PrimaryKey {
		t.Errorf("first column should be the primary key")
	}
	if ct.Columns[2].Type != "REAL" {
		t.Errorf("third column type = %q, want REAL", ct.Columns[2].Type)
	}
}

func TestParseInsertMultiRow(t *testing.T) {
	st, err := Parse("INSERT INTO people (id, name) VALUES (1, 'a'), (2, 'b')")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	ins := st.(*Insert)
	if len(ins.Rows) != 2 || len(ins.Columns) != 2 {
		t.Fatalf("unexpected insert: %+v", ins)
	}
	if lit := ins.Rows[1][1].(*Literal); lit.Value != "b" {
		t.Errorf("second row name = %v, want b", lit.Value)
	}
}

func TestParseInsertArityMismatch(t *testing.T) {
	if _, err := Parse("INSERT INTO t (a, b) VALUES (1)"); err == nil {
		t.Fatal("expected an arity error")
	}
}

func TestParseSelectClauses(t *testing.T) {
	st, err := Parse("SELECT id, name FROM people WHERE score > 2.5 AND name = 'x' ORDER BY id DESC LIMIT 5 OFFSET 2")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sel := st.(*Select)
	if sel.Table != "people" || len(sel.Items) != 2 {
		t.Fatalf("unexpected select: %+v", sel)
	}
	if !sel.Desc || sel.OrderBy != "id" {
		t.Errorf("order clause = %q desc=%v", sel.OrderBy, sel.Desc)
	}
	if sel.Limit == nil || *sel.Limit != 5 || sel.Offset == nil || *sel.Offset != 2 {
		t.Errorf("limit/offset wrong: %+v %+v", sel.Limit, sel.Offset)
	}
	logic, ok := sel.Where.(*Logic)
	if !ok || logic.Op != "AND" {
		t.Fatalf("where should be an AND, got %T", sel.Where)
	}
	if cmp, ok := logic.Left.(*Compare); !ok || cmp.Op != ">" {
		t.Errorf("left side should be a > compare, got %T", logic.Left)
	}
	if lit := logic.Left.(*Compare).Right.(*Literal); lit.Type != "real" || lit.Value != 2.5 {
		t.Errorf("literal = %+v, want real 2.5", lit)
	}
}

func TestParseSelectAggregate(t *testing.T) {
	st, err := Parse("SELECT COUNT(*), AVG(score) AS avg_score FROM people GROUP BY name")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sel := st.(*Select)
	if len(sel.Items) != 2 {
		t.Fatalf("unexpected items: %+v", sel.Items)
	}
	if sel.Items[0].Aggregate != "COUNT" || sel.Items[0].Column != "*" {
		t.Errorf("first item = %+v", sel.Items[0])
	}
	if sel.Items[1].Aggregate != "AVG" || sel.Items[1].Alias != "avg_score" {
		t.Errorf("second item = %+v", sel.Items[1])
	}
	if sel.GroupBy != "name" {
		t.Errorf("group by = %q", sel.GroupBy)
	}
}

func TestParseUpdateAndDelete(t *testing.T) {
	st, err := Parse("UPDATE people SET name = 'z', score = 1 WHERE id = 3")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	up := st.(*Update)
	if len(up.Sets) != 2 || up.Sets[0].Column != "name" {
		t.Fatalf("unexpected update: %+v", up)
	}
	if up.Where == nil {
		t.Errorf("expected a WHERE clause")
	}

	st, err = Parse("DELETE FROM people WHERE id = 3")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if del := st.(*Delete); del.Table != "people" || del.Where == nil {
		t.Fatalf("unexpected delete: %+v", del)
	}
}

func TestParseRejectsUnknownStatement(t *testing.T) {
	if _, err := Parse("DROP TABLE people"); err == nil {
		t.Fatal("expected an error for an unsupported statement")
	}
}

func TestParseNotPrecedence(t *testing.T) {
	st, err := Parse("SELECT id FROM t WHERE NOT a = 1 OR b = 2")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sel := st.(*Select)
	logic, ok := sel.Where.(*Logic)
	if !ok || logic.Op != "OR" {
		t.Fatalf("top level should be OR, got %T", sel.Where)
	}
	if _, ok := logic.Left.(*Not); !ok {
		t.Errorf("left of OR should be NOT, got %T", logic.Left)
	}
}

func TestParseNullAndBooleans(t *testing.T) {
	st, err := Parse("SELECT id FROM t WHERE a = NULL AND b = TRUE AND c = FALSE")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_ = st
	toks, err := Lex("NULL TRUE FALSE")
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	if !reflect.DeepEqual([]string{toks[0].Text, toks[1].Text, toks[2].Text}, []string{"NULL", "TRUE", "FALSE"}) {
		t.Errorf("keywords = %v", toks)
	}
}
