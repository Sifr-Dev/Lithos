package sql

import "fmt"

// Statement is any parsed statement.
type Statement interface{ stmt() }

// CreateTable is CREATE TABLE name (col type [PRIMARY KEY], ...).
type CreateTable struct {
	Name    string
	Columns []Column
}

// Column is one column definition.
type Column struct {
	Name       string
	Type       string
	PrimaryKey bool
}

// Insert is INSERT INTO name (cols) VALUES (...), (...).
type Insert struct {
	Table   string
	Columns []string
	Rows    [][]Expr
}

// Select is SELECT items FROM table [WHERE expr] [GROUP BY col] [ORDER BY col dir] [LIMIT n] [OFFSET n].
type Select struct {
	Items   []SelectItem
	Table   string
	Where   Expr
	GroupBy string
	OrderBy string
	Desc    bool
	Limit   *int64
	Offset  *int64
}

// SelectItem is a column or an aggregate call.
type SelectItem struct {
	Aggregate string // "", COUNT, SUM, AVG, MIN, MAX
	Column    string // "*" for COUNT(*)
	Alias     string
}

// Update is UPDATE table SET col = expr, ... [WHERE expr].
type Update struct {
	Table string
	Sets  []Assignment
	Where Expr
}

// Assignment is one col = expr pair.
type Assignment struct {
	Column string
	Value  Expr
}

// Delete is DELETE FROM table [WHERE expr].
type Delete struct {
	Table string
	Where Expr
}

func (*CreateTable) stmt() {}
func (*Insert) stmt()      {}
func (*Select) stmt()      {}
func (*Update) stmt()      {}
func (*Delete) stmt()      {}

// Expr is a WHERE or value expression.
type Expr interface{ expr() }

// Literal is a number, string, boolean or NULL.
type Literal struct {
	Value any
	Type  string // "int", "real", "text", "bool", "null"
}

// ColumnRef refers to a column of the current row.
type ColumnRef struct{ Name string }

// Compare is left op right.
type Compare struct {
	Op    string
	Left  Expr
	Right Expr
}

// Logic is AND or OR over two expressions.
type Logic struct {
	Op          string
	Left, Right Expr
}

// Not negates an expression.
type Not struct{ Inner Expr }

func (*Literal) expr()   {}
func (*ColumnRef) expr() {}
func (*Compare) expr()   {}
func (*Logic) expr()     {}
func (*Not) expr()       {}

type parser struct {
	toks []Token
	pos  int
}

// Parse parses one statement.
func Parse(src string) (Statement, error) {
	toks, err := Lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	st, err := p.statement()
	if err != nil {
		return nil, err
	}
	if p.peek().Kind != EOF && p.peek().Text != ";" {
		return nil, fmt.Errorf("unexpected %q at offset %d after statement", p.peek().Text, p.peek().Pos)
	}
	return st, nil
}

func (p *parser) peek() Token { return p.toks[p.pos] }

func (p *parser) next() Token {
	t := p.toks[p.pos]
	if t.Kind != EOF {
		p.pos++
	}
	return t
}

func (p *parser) acceptKeyword(kw string) bool {
	if p.peek().Kind == Keyword && p.peek().Text == kw {
		p.pos++
		return true
	}
	return false
}

func (p *parser) expectKeyword(kw string) error {
	if !p.acceptKeyword(kw) {
		return fmt.Errorf("expected %s at offset %d, found %q", kw, p.peek().Pos, p.peek().Text)
	}
	return nil
}

func (p *parser) expectSymbol(sym string) error {
	if p.peek().Text != sym {
		return fmt.Errorf("expected %q at offset %d, found %q", sym, p.peek().Pos, p.peek().Text)
	}
	p.pos++
	return nil
}

func (p *parser) ident() (string, error) {
	t := p.peek()
	if t.Kind != Ident && t.Kind != Keyword {
		return "", fmt.Errorf("expected identifier at offset %d, found %q", t.Pos, t.Text)
	}
	p.pos++
	return t.Text, nil
}

func (p *parser) statement() (Statement, error) {
	switch p.peek().Text {
	case "SELECT":
		return p.selectStmt()
	case "INSERT":
		return p.insertStmt()
	case "CREATE":
		return p.createStmt()
	case "UPDATE":
		return p.updateStmt()
	case "DELETE":
		return p.deleteStmt()
	}
	return nil, fmt.Errorf("unsupported statement %q at offset %d", p.peek().Text, p.peek().Pos)
}

func (p *parser) createStmt() (Statement, error) {
	if err := p.expectKeyword("CREATE"); err != nil {
		return nil, err
	}
	if err := p.expectKeyword("TABLE"); err != nil {
		return nil, err
	}
	name, err := p.ident()
	if err != nil {
		return nil, err
	}
	if err := p.expectSymbol("("); err != nil {
		return nil, err
	}
	var cols []Column
	for {
		col, err := p.ident()
		if err != nil {
			return nil, err
		}
		typ, err := p.ident()
		if err != nil {
			return nil, err
		}
		c := Column{Name: col, Type: typ}
		if p.acceptKeyword("PRIMARY") {
			if err := p.expectKeyword("KEY"); err != nil {
				return nil, err
			}
			c.PrimaryKey = true
		}
		cols = append(cols, c)
		if p.peek().Text == "," {
			p.pos++
			continue
		}
		break
	}
	if err := p.expectSymbol(")"); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("table %q has no columns", name)
	}
	return &CreateTable{Name: name, Columns: cols}, nil
}

func (p *parser) insertStmt() (Statement, error) {
	if err := p.expectKeyword("INSERT"); err != nil {
		return nil, err
	}
	if err := p.expectKeyword("INTO"); err != nil {
		return nil, err
	}
	table, err := p.ident()
	if err != nil {
		return nil, err
	}
	if err := p.expectSymbol("("); err != nil {
		return nil, err
	}
	var cols []string
	for {
		c, err := p.ident()
		if err != nil {
			return nil, err
		}
		cols = append(cols, c)
		if p.peek().Text == "," {
			p.pos++
			continue
		}
		break
	}
	if err := p.expectSymbol(")"); err != nil {
		return nil, err
	}
	if err := p.expectKeyword("VALUES"); err != nil {
		return nil, err
	}
	var rows [][]Expr
	for {
		if err := p.expectSymbol("("); err != nil {
			return nil, err
		}
		var row []Expr
		for {
			e, err := p.valueExpr()
			if err != nil {
				return nil, err
			}
			row = append(row, e)
			if p.peek().Text == "," {
				p.pos++
				continue
			}
			break
		}
		if err := p.expectSymbol(")"); err != nil {
			return nil, err
		}
		if len(row) != len(cols) {
			return nil, fmt.Errorf("row has %d values but %d columns are named", len(row), len(cols))
		}
		rows = append(rows, row)
		if p.peek().Text == "," {
			p.pos++
			continue
		}
		break
	}
	return &Insert{Table: table, Columns: cols, Rows: rows}, nil
}

func (p *parser) selectStmt() (Statement, error) {
	if err := p.expectKeyword("SELECT"); err != nil {
		return nil, err
	}
	var items []SelectItem
	for {
		item, err := p.selectItem()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		if p.peek().Text == "," {
			p.pos++
			continue
		}
		break
	}
	if err := p.expectKeyword("FROM"); err != nil {
		return nil, err
	}
	table, err := p.ident()
	if err != nil {
		return nil, err
	}
	sel := &Select{Items: items, Table: table}
	if p.acceptKeyword("WHERE") {
		if sel.Where, err = p.orExpr(); err != nil {
			return nil, err
		}
	}
	if p.acceptKeyword("GROUP") {
		if err := p.expectKeyword("BY"); err != nil {
			return nil, err
		}
		if sel.GroupBy, err = p.ident(); err != nil {
			return nil, err
		}
	}
	if p.acceptKeyword("ORDER") {
		if err := p.expectKeyword("BY"); err != nil {
			return nil, err
		}
		if sel.OrderBy, err = p.ident(); err != nil {
			return nil, err
		}
		if p.acceptKeyword("DESC") {
			sel.Desc = true
		} else {
			p.acceptKeyword("ASC")
		}
	}
	if p.acceptKeyword("LIMIT") {
		n, err := p.intLiteral()
		if err != nil {
			return nil, err
		}
		sel.Limit = &n
	}
	if p.acceptKeyword("OFFSET") {
		n, err := p.intLiteral()
		if err != nil {
			return nil, err
		}
		sel.Offset = &n
	}
	return sel, nil
}

func (p *parser) selectItem() (SelectItem, error) {
	t := p.peek()
	if t.Kind == Keyword && (t.Text == "COUNT" || t.Text == "SUM" || t.Text == "AVG" || t.Text == "MIN" || t.Text == "MAX") {
		p.pos++
		agg := t.Text
		if err := p.expectSymbol("("); err != nil {
			return SelectItem{}, err
		}
		col := "*"
		if p.peek().Text == "*" {
			p.pos++
		} else {
			c, err := p.ident()
			if err != nil {
				return SelectItem{}, err
			}
			col = c
		}
		if err := p.expectSymbol(")"); err != nil {
			return SelectItem{}, err
		}
		item := SelectItem{Aggregate: agg, Column: col}
		if p.acceptKeyword("AS") {
			a, err := p.ident()
			if err != nil {
				return SelectItem{}, err
			}
			item.Alias = a
		}
		return item, nil
	}
	if t.Text == "*" {
		p.pos++
		return SelectItem{Column: "*"}, nil
	}
	name, err := p.ident()
	if err != nil {
		return SelectItem{}, err
	}
	item := SelectItem{Column: name}
	if p.acceptKeyword("AS") {
		a, err := p.ident()
		if err != nil {
			return SelectItem{}, err
		}
		item.Alias = a
	}
	return item, nil
}

func (p *parser) updateStmt() (Statement, error) {
	if err := p.expectKeyword("UPDATE"); err != nil {
		return nil, err
	}
	table, err := p.ident()
	if err != nil {
		return nil, err
	}
	if err := p.expectKeyword("SET"); err != nil {
		return nil, err
	}
	var sets []Assignment
	for {
		col, err := p.ident()
		if err != nil {
			return nil, err
		}
		if p.peek().Text != "=" {
			return nil, fmt.Errorf("expected = after column %q at offset %d", col, p.peek().Pos)
		}
		p.pos++
		val, err := p.valueExpr()
		if err != nil {
			return nil, err
		}
		sets = append(sets, Assignment{Column: col, Value: val})
		if p.peek().Text == "," {
			p.pos++
			continue
		}
		break
	}
	up := &Update{Table: table, Sets: sets}
	if p.acceptKeyword("WHERE") {
		if up.Where, err = p.orExpr(); err != nil {
			return nil, err
		}
	}
	return up, nil
}

func (p *parser) deleteStmt() (Statement, error) {
	if err := p.expectKeyword("DELETE"); err != nil {
		return nil, err
	}
	if err := p.expectKeyword("FROM"); err != nil {
		return nil, err
	}
	table, err := p.ident()
	if err != nil {
		return nil, err
	}
	del := &Delete{Table: table}
	if p.acceptKeyword("WHERE") {
		if del.Where, err = p.orExpr(); err != nil {
			return nil, err
		}
	}
	return del, nil
}

func (p *parser) orExpr() (Expr, error) {
	left, err := p.andExpr()
	if err != nil {
		return nil, err
	}
	for p.acceptKeyword("OR") {
		right, err := p.andExpr()
		if err != nil {
			return nil, err
		}
		left = &Logic{Op: "OR", Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) andExpr() (Expr, error) {
	left, err := p.notExpr()
	if err != nil {
		return nil, err
	}
	for p.acceptKeyword("AND") {
		right, err := p.notExpr()
		if err != nil {
			return nil, err
		}
		left = &Logic{Op: "AND", Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) notExpr() (Expr, error) {
	if p.acceptKeyword("NOT") {
		inner, err := p.notExpr()
		if err != nil {
			return nil, err
		}
		return &Not{Inner: inner}, nil
	}
	return p.compareExpr()
}

func (p *parser) compareExpr() (Expr, error) {
	left, err := p.primary()
	if err != nil {
		return nil, err
	}
	t := p.peek()
	switch t.Text {
	case "=", "<", ">", "<=", ">=", "!=":
		p.pos++
		right, err := p.primary()
		if err != nil {
			return nil, err
		}
		return &Compare{Op: t.Text, Left: left, Right: right}, nil
	}
	return left, nil
}

func (p *parser) primary() (Expr, error) {
	t := p.peek()
	switch t.Kind {
	case Number:
		p.pos++
		if contains(t.Text, '.') {
			var f float64
			if _, err := fmt.Sscanf(t.Text, "%g", &f); err != nil {
				return nil, fmt.Errorf("bad number %q at offset %d", t.Text, t.Pos)
			}
			return &Literal{Value: f, Type: "real"}, nil
		}
		var n int64
		if _, err := fmt.Sscanf(t.Text, "%d", &n); err != nil {
			return nil, fmt.Errorf("bad integer %q at offset %d", t.Text, t.Pos)
		}
		return &Literal{Value: n, Type: "int"}, nil
	case String:
		p.pos++
		return &Literal{Value: t.Text, Type: "text"}, nil
	case Keyword:
		switch t.Text {
		case "TRUE":
			p.pos++
			return &Literal{Value: true, Type: "bool"}, nil
		case "FALSE":
			p.pos++
			return &Literal{Value: false, Type: "bool"}, nil
		case "NULL":
			p.pos++
			return &Literal{Value: nil, Type: "null"}, nil
		}
	case Ident:
		p.pos++
		return &ColumnRef{Name: t.Text}, nil
	}
	return nil, fmt.Errorf("unexpected %q at offset %d in expression", t.Text, t.Pos)
}

func (p *parser) intLiteral() (int64, error) {
	t := p.peek()
	if t.Kind != Number || contains(t.Text, '.') {
		return 0, fmt.Errorf("expected an integer at offset %d, found %q", t.Pos, t.Text)
	}
	p.pos++
	var n int64
	if _, err := fmt.Sscanf(t.Text, "%d", &n); err != nil {
		return 0, fmt.Errorf("bad integer %q at offset %d", t.Text, t.Pos)
	}
	return n, nil
}

func contains(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return true
		}
	}
	return false
}

func (p *parser) valueExpr() (Expr, error) { return p.primary() }
