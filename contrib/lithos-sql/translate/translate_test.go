package translate

import (
	"testing"

	"github.com/Sifr-Dev/lithos-sql/bson"
	"github.com/Sifr-Dev/lithos-sql/sql"
)

func mustParse(t *testing.T, q string) sql.Statement {
	t.Helper()
	st, err := sql.Parse(q)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	return st
}

func TestFilterEquality(t *testing.T) {
	sel := mustParse(t, "SELECT id FROM t WHERE name = 'sifr'").(*sql.Select)
	got, err := Filter(sel.Where)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if v, _ := got.Get("name"); v != "sifr" {
		t.Errorf("filter = %v", got)
	}
}

func TestFilterOperators(t *testing.T) {
	cases := map[string]string{
		">":  "$gt",
		"<":  "$lt",
		">=": "$gte",
		"<=": "$lte",
		"!=": "$ne",
	}
	for op, mongoOp := range cases {
		sel := mustParse(t, "SELECT id FROM t WHERE score "+op+" 5").(*sql.Select)
		got, err := Filter(sel.Where)
		if err != nil {
			t.Fatalf("filter %s: %v", op, err)
		}
		inner, ok := got.Get("score")
		if !ok {
			t.Fatalf("%s: filter has no score field: %v", op, got)
		}
		doc, ok := inner.(bson.Doc)
		if !ok {
			t.Fatalf("%s: score value is %T", op, inner)
		}
		if v, ok := doc.Get(mongoOp); !ok || v != int64(5) {
			t.Errorf("%s: expected %s: 5, got %v", op, mongoOp, doc)
		}
	}
}

func TestFilterAndOr(t *testing.T) {
	sel := mustParse(t, "SELECT id FROM t WHERE a = 1 AND b = 2 OR c = 3").(*sql.Select)
	got, err := Filter(sel.Where)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if _, ok := got.Get("$or"); !ok {
		t.Fatalf("top level should be $or: %v", got)
	}
}

func TestFilterNot(t *testing.T) {
	sel := mustParse(t, "SELECT id FROM t WHERE NOT a = 1").(*sql.Select)
	got, err := Filter(sel.Where)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if _, ok := got.Get("$nor"); !ok {
		t.Fatalf("expected $nor: %v", got)
	}
}

func TestFilterRejectsColumnOnTheRight(t *testing.T) {
	expr := &sql.Compare{Op: "=", Left: &sql.Literal{Value: int64(1), Type: "int"}, Right: &sql.ColumnRef{Name: "a"}}
	if _, err := Filter(expr); err == nil {
		t.Fatal("expected an error when the left side is not a column")
	}
}

func TestSortDirection(t *testing.T) {
	if v, _ := Sort("id", false).Get("id"); v != int32(1) {
		t.Errorf("ascending sort = %v, want 1", v)
	}
	if v, _ := Sort("id", true).Get("id"); v != int32(-1) {
		t.Errorf("descending sort = %v, want -1", v)
	}
	if Sort("", false) != nil {
		t.Error("empty column should produce no sort document")
	}
}

func TestDocuments(t *testing.T) {
	ins := mustParse(t, "INSERT INTO people (id, name, score) VALUES (1, 'a', 2.5), (2, 'b', 3)").(*sql.Insert)
	docs, err := Documents(ins)
	if err != nil {
		t.Fatalf("documents: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("got %d documents, want 2", len(docs))
	}
	if v, _ := docs[0].Get("id"); v != int64(1) {
		t.Errorf("id = %v (%T), want int64 1", v, v)
	}
	if v, _ := docs[0].Get("score"); v != 2.5 {
		t.Errorf("score = %v, want 2.5", v)
	}
	if v, _ := docs[1].Get("score"); v != int64(3) {
		t.Errorf("second score = %v (%T), want int64 3", v, v)
	}
}

func TestUpdateDoc(t *testing.T) {
	up := mustParse(t, "UPDATE t SET a = 1, b = 'x' WHERE id = 2").(*sql.Update)
	got, err := UpdateDoc(up.Sets)
	if err != nil {
		t.Fatalf("update doc: %v", err)
	}
	setAny, ok := got.Get("$set")
	if !ok {
		t.Fatalf("no $set in %v", got)
	}
	set, ok := setAny.(bson.Doc)
	if !ok {
		t.Fatalf("$set is %T", setAny)
	}
	if v, _ := set.Get("a"); v != int64(1) {
		t.Errorf("a = %v", v)
	}
	if v, _ := set.Get("b"); v != "x" {
		t.Errorf("b = %v", v)
	}
}

func TestPipelineGroupBy(t *testing.T) {
	sel := mustParse(t, "SELECT region, COUNT(*), SUM(amount) FROM sales WHERE amount > 5 GROUP BY region ORDER BY region DESC").(*sql.Select)
	stages, err := Pipeline(sel)
	if err != nil {
		t.Fatalf("pipeline: %v", err)
	}
	if len(stages) != 3 {
		t.Fatalf("stages = %d, want match, group, sort: %v", len(stages), stages)
	}
	first, _ := stages[0].(bson.Doc)
	if _, ok := first.Get("$match"); !ok {
		t.Errorf("first stage is not $match: %v", first)
	}
	groupStage, _ := stages[1].(bson.Doc)
	groupAny, _ := groupStage.Get("$group")
	group, ok := groupAny.(bson.Doc)
	if !ok {
		t.Fatalf("$group is %T", groupAny)
	}
	if v, _ := group.Get("_id"); v != "$region" {
		t.Errorf("group _id = %v, want $region", v)
	}
	countAny, ok := group.Get("count")
	if !ok {
		t.Fatalf("no count field in group: %v", group)
	}
	countDoc := countAny.(bson.Doc)
	if v, _ := countDoc.Get("$sum"); v != int32(1) {
		t.Errorf("count accumulator = %v, want $sum 1", countDoc)
	}
	sumAny, ok := group.Get("sum_amount")
	if !ok {
		t.Fatalf("no sum_amount field in group: %v", group)
	}
	sumDoc := sumAny.(bson.Doc)
	if v, _ := sumDoc.Get("$sum"); v != "$amount" {
		t.Errorf("sum accumulator = %v, want $sum $amount", sumDoc)
	}
	sortStage, _ := stages[2].(bson.Doc)
	sortAny, _ := sortStage.Get("$sort")
	sortDoc := sortAny.(bson.Doc)
	if v, _ := sortDoc.Get("region"); v != int32(-1) {
		t.Errorf("sort direction = %v, want -1", v)
	}
}

func TestPipelineLimitOffset(t *testing.T) {
	sel := mustParse(t, "SELECT COUNT(*) FROM t LIMIT 5 OFFSET 2").(*sql.Select)
	stages, err := Pipeline(sel)
	if err != nil {
		t.Fatalf("pipeline: %v", err)
	}
	last := stages[len(stages)-1].(bson.Doc)
	if v, _ := last.Get("$limit"); v != int64(5) {
		t.Errorf("last stage = %v, want $limit 5", last)
	}
	prev := stages[len(stages)-2].(bson.Doc)
	if v, _ := prev.Get("$skip"); v != int64(2) {
		t.Errorf("second to last = %v, want $skip 2", prev)
	}
}
