package sql

import (
	"fmt"
	"strings"
)

// Kind is the lexical class of a token.
type Kind int

const (
	EOF Kind = iota
	Ident
	Number
	String
	Keyword
	Symbol
)

// Token is one lexical unit with its byte offset in the source.
type Token struct {
	Kind Kind
	Text string
	Pos  int
}

func (t Token) String() string { return fmt.Sprintf("%d:%q@%d", t.Kind, t.Text, t.Pos) }

var keywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "INSERT": true, "INTO": true,
	"VALUES": true, "CREATE": true, "TABLE": true, "UPDATE": true, "SET": true,
	"DELETE": true, "ORDER": true, "BY": true, "LIMIT": true, "OFFSET": true,
	"ASC": true, "DESC": true, "AND": true, "OR": true, "NOT": true,
	"NULL": true, "TRUE": true, "FALSE": true, "GROUP": true, "AS": true,
	"COUNT": true, "SUM": true, "AVG": true, "MIN": true, "MAX": true,
	"INT": true, "TEXT": true, "REAL": true, "BOOL": true, "PRIMARY": true,
	"KEY": true, "IF": true, "EXISTS": true,
}

// Lex turns SQL text into tokens. It is deliberately small: identifiers,
// numbers, single-quoted strings, keywords, and the punctuation the parser
// needs. Comments and multi-statement input are not supported.
func Lex(src string) ([]Token, error) {
	var out []Token
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c >= '0' && c <= '9':
			start := i
			for i < len(src) && (src[i] >= '0' && src[i] <= '9') {
				i++
			}
			if i < len(src) && src[i] == '.' {
				i++
				for i < len(src) && src[i] >= '0' && src[i] <= '9' {
					i++
				}
			}
			out = append(out, Token{Kind: Number, Text: src[start:i], Pos: start})
		case c == '\'':
			start := i
			i++
			var sb strings.Builder
			closed := false
			for i < len(src) {
				if src[i] == '\'' {
					if i+1 < len(src) && src[i+1] == '\'' {
						sb.WriteByte('\'')
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				sb.WriteByte(src[i])
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string starting at offset %d", start)
			}
			out = append(out, Token{Kind: String, Text: sb.String(), Pos: start})
		case isIdentStart(c):
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			text := src[start:i]
			kind := Ident
			if keywords[strings.ToUpper(text)] {
				kind = Keyword
				text = strings.ToUpper(text)
			}
			out = append(out, Token{Kind: kind, Text: text, Pos: start})
		case strings.ContainsRune("(),=<>*;.!", rune(c)):
			if c == '<' && i+1 < len(src) && src[i+1] == '=' {
				out = append(out, Token{Kind: Symbol, Text: "<=", Pos: i})
				i += 2
				continue
			}
			if c == '>' && i+1 < len(src) && src[i+1] == '=' {
				out = append(out, Token{Kind: Symbol, Text: ">=", Pos: i})
				i += 2
				continue
			}
			if c == '!' && i+1 < len(src) && src[i+1] == '=' {
				out = append(out, Token{Kind: Symbol, Text: "!=", Pos: i})
				i += 2
				continue
			}
			out = append(out, Token{Kind: Symbol, Text: string(c), Pos: i})
			i++
		default:
			return nil, fmt.Errorf("unexpected character %q at offset %d", c, i)
		}
	}
	out = append(out, Token{Kind: EOF, Text: "", Pos: len(src)})
	return out, nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
