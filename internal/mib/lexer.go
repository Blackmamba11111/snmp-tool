package mib

import "strings"

type tokKind int

const (
	tIdent tokKind = iota
	tNumber
	tString
	tPunct
)

type token struct {
	kind tokKind
	val  string
	line int
}

func isIdentStart(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func isIdentChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func isDigit(c rune) bool { return c >= '0' && c <= '9' }

// lex converts MIB source text into a flat token stream.
// It strips "--" comments (outside strings) and keeps string literals intact
// so that DESCRIPTION bodies containing structural characters are not parsed
// as syntax.
func lex(src string) []token {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	rs := []rune(src)
	var out []token
	line := 1
	i := 0
	for i < len(rs) {
		c := rs[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\f' || c == '\v':
			i++
		case c == '-' && i+1 < len(rs) && rs[i+1] == '-':
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
		case c == '"':
			i++
			var sb strings.Builder
			for i < len(rs) {
				if rs[i] == '"' {
					i++
					break
				}
				if rs[i] == '\n' {
					line++
					sb.WriteByte(' ')
				} else {
					sb.WriteRune(rs[i])
				}
				i++
			}
			out = append(out, token{tString, strings.Join(strings.Fields(sb.String()), " "), line})
		case c == '\'':
			// Binary / hex literal such as '00000000'H
			i++
			var sb strings.Builder
			for i < len(rs) && rs[i] != '\'' {
				sb.WriteRune(rs[i])
				i++
			}
			if i < len(rs) {
				i++
			}
			val := "'" + sb.String() + "'"
			if i < len(rs) && (rs[i] == 'H' || rs[i] == 'h' || rs[i] == 'B' || rs[i] == 'b') {
				val += string(rs[i])
				i++
			}
			out = append(out, token{tString, val, line})
		case isDigit(c):
			start := i
			for i < len(rs) && isDigit(rs[i]) {
				i++
			}
			out = append(out, token{tNumber, string(rs[start:i]), line})
		case isIdentStart(c):
			start := i
			for i < len(rs) && isIdentChar(rs[i]) {
				i++
			}
			out = append(out, token{tIdent, string(rs[start:i]), line})
		case c == ':' && i+2 < len(rs) && rs[i+1] == ':' && rs[i+2] == '=':
			out = append(out, token{tPunct, "::=", line})
			i += 3
		case c == '.' && i+1 < len(rs) && rs[i+1] == '.':
			out = append(out, token{tPunct, "..", line})
			i += 2
		case c == '{' || c == '}' || c == '(' || c == ')' || c == ',' || c == ';' || c == '|' || c == '[' || c == ']' || c == '.' || c == ':':
			out = append(out, token{tPunct, string(c), line})
			i++
		default:
			// Unknown character: skip it rather than failing the whole module.
			i++
		}
	}
	return out
}
