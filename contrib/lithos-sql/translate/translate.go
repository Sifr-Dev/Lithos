// Package translate turns parsed SQL into the documents a Lithos server
// understands. It is the only place that knows both vocabularies, so the parser
// stays free of database details and the driver stays free of SQL.
package translate

import (
	"fmt"

	"github.com/Sifr-Dev/lithos-sql/bson"
	"github.com/Sifr-Dev/lithos-sql/sql"
)

// Filter converts a WHERE expression into a Lithos filter document.
func Filter(e sql.Expr) (bson.Doc, error) {
	if e == nil {
		return nil, nil
	}
	switch v := e.(type) {
	case *sql.Compare:
		return compare(v)
	case *sql.Logic:
		left, err := Filter(v.Left)
		if err != nil {
			return nil, err
		}
		right, err := Filter(v.Right)
		if err != nil {
			return nil, err
		}
		op := "$and"
		if v.Op == "OR" {
			op = "$or"
		}
		return bson.D(bson.F(op, bson.Array{left, right})), nil
	case *sql.Not:
		inner, err := Filter(v.Inner)
		if err != nil {
			return nil, err
		}
		return bson.D(bson.F("$nor", bson.Array{inner})), nil
	case *sql.ColumnRef:
		return bson.D(bson.F(v.Name, true)), nil
	}
	return nil, fmt.Errorf("translate: unsupported filter expression %T", e)
}

func compare(c *sql.Compare) (bson.Doc, error) {
	col, ok := c.Left.(*sql.ColumnRef)
	if !ok {
		return nil, fmt.Errorf("translate: the left side of a comparison must be a column, got %T", c.Left)
	}
	lit, ok := c.Right.(*sql.Literal)
	if !ok {
		return nil, fmt.Errorf("translate: the right side of a comparison must be a literal, got %T", c.Right)
	}
	value, err := LiteralValue(lit)
	if err != nil {
		return nil, err
	}
	switch c.Op {
	case "=":
		return bson.D(bson.F(col.Name, value)), nil
	case "!=":
		return bson.D(bson.F(col.Name, bson.D(bson.F("$ne", value)))), nil
	case "<":
		return bson.D(bson.F(col.Name, bson.D(bson.F("$lt", value)))), nil
	case "<=":
		return bson.D(bson.F(col.Name, bson.D(bson.F("$lte", value)))), nil
	case ">":
		return bson.D(bson.F(col.Name, bson.D(bson.F("$gt", value)))), nil
	case ">=":
		return bson.D(bson.F(col.Name, bson.D(bson.F("$gte", value)))), nil
	}
	return nil, fmt.Errorf("translate: unsupported comparison operator %q", c.Op)
}

// LiteralValue returns the Go value behind a SQL literal.
func LiteralValue(l *sql.Literal) (any, error) {
	switch l.Type {
	case "int":
		return l.Value.(int64), nil
	case "real":
		return l.Value.(float64), nil
	case "text":
		return l.Value.(string), nil
	case "bool":
		return l.Value.(bool), nil
	case "null":
		return nil, nil
	}
	return nil, fmt.Errorf("translate: unknown literal type %q", l.Type)
}

// Sort converts an ORDER BY clause into a sort document.
func Sort(column string, desc bool) bson.Doc {
	if column == "" {
		return nil
	}
	dir := int32(1)
	if desc {
		dir = -1
	}
	return bson.D(bson.F(column, dir))
}

// Documents converts INSERT rows into documents.
func Documents(stmt *sql.Insert) ([]bson.Doc, error) {
	docs := make([]bson.Doc, 0, len(stmt.Rows))
	for i, row := range stmt.Rows {
		doc := bson.Doc{}
		for j, expr := range row {
			lit, ok := expr.(*sql.Literal)
			if !ok {
				return nil, fmt.Errorf("translate: insert row %d value %d is %T, want a literal", i, j, expr)
			}
			value, err := LiteralValue(lit)
			if err != nil {
				return nil, err
			}
			doc = doc.Set(stmt.Columns[j], value)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

// UpdateDoc converts SET assignments into a $set document.
func UpdateDoc(sets []sql.Assignment) (bson.Doc, error) {
	set := bson.Doc{}
	for _, s := range sets {
		lit, ok := s.Value.(*sql.Literal)
		if !ok {
			return nil, fmt.Errorf("translate: update value for %q is %T, want a literal", s.Column, s.Value)
		}
		value, err := LiteralValue(lit)
		if err != nil {
			return nil, err
		}
		set = set.Set(s.Column, value)
	}
	return bson.D(bson.F("$set", set)), nil
}

// Pipeline builds an aggregation pipeline for a SELECT that uses aggregates or
// GROUP BY. A plain SELECT is answered with find, not this.
func Pipeline(stmt *sql.Select) (bson.Array, error) {
	var stages bson.Array
	if stmt.Where != nil {
		filter, err := Filter(stmt.Where)
		if err != nil {
			return nil, err
		}
		stages = append(stages, bson.D(bson.F("$match", filter)))
	}
	group := bson.Doc{}
	if stmt.GroupBy != "" {
		group = group.Set("_id", "$"+stmt.GroupBy)
	} else {
		group = group.Set("_id", nil)
	}
	for _, item := range stmt.Items {
		if item.Aggregate == "" {
			continue
		}
		name := item.Alias
		if name == "" {
			if item.Column == "*" {
				name = lower(item.Aggregate)
			} else {
				name = fmt.Sprintf("%s_%s", lower(item.Aggregate), item.Column)
			}
		}
		if item.Aggregate == "COUNT" && item.Column == "*" {
			group = group.Set(name, bson.D(bson.F("$sum", int32(1))))
			continue
		}
		group = group.Set(name, bson.D(bson.F("$"+lower(item.Aggregate), "$"+item.Column)))
	}
	if len(group) > 1 || stmt.GroupBy != "" {
		stages = append(stages, bson.D(bson.F("$group", group)))
	}
	if stmt.OrderBy != "" {
		stages = append(stages, bson.D(bson.F("$sort", Sort(stmt.OrderBy, stmt.Desc))))
	}
	if stmt.Offset != nil && *stmt.Offset > 0 {
		stages = append(stages, bson.D(bson.F("$skip", *stmt.Offset)))
	}
	if stmt.Limit != nil && *stmt.Limit > 0 {
		stages = append(stages, bson.D(bson.F("$limit", *stmt.Limit)))
	}
	return stages, nil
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
