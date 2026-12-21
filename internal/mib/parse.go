package mib

import (
	"strings"
)

// rawDef is a single parsed definition before OID resolution.
type rawDef struct {
	Name     string
	Module   string
	Macro    string
	Parent   string
	Subs     []string
	Abs      bool
	Syntax   string
	Access   string
	Status   string
	Units    string
	Desc     string
	DefVal   string
	Index    []string
	Augments []string
	Refs     []string
	Ref      string
	OID      string

	enterprise    string
	enterpriseOID string
}

// ImportRef records a symbol imported from another module.
type ImportRef struct {
	Symbol string
	Module string
}

// moduleResult is the output of parsing one MIB module.
type moduleResult struct {
	Name    string
	Imports []ImportRef
	Defs    []*rawDef
	Types   map[string]string
}

var macroKinds = map[string]bool{
	"OBJECT-TYPE":        true,
	"MODULE-IDENTITY":    true,
	"OBJECT-IDENTITY":    true,
	"NOTIFICATION-TYPE":  true,
	"TRAP-TYPE":          true,
	"OBJECT-GROUP":       true,
	"NOTIFICATION-GROUP": true,
	"MODULE-COMPLIANCE":  true,
	"AGENT-CAPABILITIES": true,
	"MACRO":              true,
}

var sectionKeywords = map[string]bool{
	"SYNTAX": true, "UNITS": true, "MAX-ACCESS": true, "ACCESS": true,
	"STATUS": true, "DESCRIPTION": true, "REFERENCE": true, "INDEX": true,
	"AUGMENTS": true, "DEFVAL": true, "OBJECTS": true, "ENTERPRISE": true,
	"DISPLAY-HINT": true, "NOTIFICATIONS": true, "MODULE": true,
	"SUPPORTS": true, "INCLUDES": true, "VARIATION": true,
	"CREATION-REQUIRES": true, "WRITE-SYNTAX": true, "PRODUCT-RELEASE": true,
	"LAST-UPDATED": true, "ORGANIZATION": true, "CONTACT-INFO": true,
	"REVISION": true, "IDENTITY": true, "VALUE": true, "GROUP": true,
	"NOTIFICATION": true, "OBJECT": true, "MANDATORY-GROUPS": true,
	"NUM-ENTRIES": true, "SIZE": true,
}

// ParseModules parses one or more concatenated MIB modules.
func ParseModules(src string) []*moduleResult {
	toks := lex(src)
	var out []*moduleResult
	i := 0
	for i < len(toks) {
		if toks[i].kind == tIdent && toks[i].val == "DEFINITIONS" {
			name := ""
			if i > 0 && toks[i-1].kind == tIdent {
				name = toks[i-1].val
			}
			// Find BEGIN
			b := i + 1
			for b < len(toks) && !(toks[b].kind == tIdent && toks[b].val == "BEGIN") {
				b++
			}
			if b >= len(toks) {
				break
			}
			end := findModuleEnd(toks, b+1)
			m := &moduleResult{Name: name, Types: map[string]string{}}
			if m.Name == "" {
				m.Name = "MIB"
			}
			parseBody(toks, b+1, end, m)
			out = append(out, m)
			i = end + 1
			continue
		}
		i++
	}
	return out
}

// findModuleEnd returns the index of the END token that closes the module body.
func findModuleEnd(toks []token, start int) int {
	for i := start; i < len(toks); i++ {
		if toks[i].kind == tIdent && toks[i].val == "END" {
			// "END" is only a terminator when followed by a new module or EOF.
			if i+1 >= len(toks) {
				return i
			}
			if toks[i+1].kind == tIdent && toks[i+1].val == "DEFINITIONS" {
				return i
			}
			if i+2 < len(toks) && toks[i+2].kind == tIdent && toks[i+2].val == "DEFINITIONS" {
				return i
			}
			if i+1 < len(toks) && toks[i+1].kind == tIdent {
				return i
			}
			return i
		}
	}
	return len(toks) - 1
}

func parseBody(toks []token, start, end int, m *moduleResult) {
	if end > len(toks) {
		end = len(toks)
	}
	i := start
	for i < end {
		t := toks[i]
		if t.kind != tIdent {
			i++
			continue
		}
		switch t.val {
		case "IMPORTS":
			j := i + 1
			var cur []string
			for j < end && toks[j].val != ";" {
				if toks[j].kind == tIdent && toks[j].val == "FROM" {
					if j+1 < end && toks[j+1].kind == tIdent {
						mod := toks[j+1].val
						for _, s := range cur {
							m.Imports = append(m.Imports, ImportRef{Symbol: s, Module: mod})
						}
						cur = nil
						j++ // skip module name
					}
				} else if toks[j].kind == tIdent {
					cur = append(cur, toks[j].val)
				}
				j++
			}
			i = j + 1
			continue
		case "EXPORTS", "MACRO":
			for i < end && toks[i].val != ";" {
				i++
			}
			i++
			continue
		}

		// name ::= { oid } or name ::= TYPE
		if i+1 < end && toks[i+1].val == "::=" {
			j := i + 2
			if j < end && toks[j].val == "{" {
				d := &rawDef{Name: t.val, Module: m.Name, Macro: "OBJECT IDENTIFIER"}
				parent, subs, abs, next := parseOIDExpr(toks, j, end)
				d.Parent, d.Subs, d.Abs = parent, subs, abs
				m.Defs = append(m.Defs, d)
				i = next
				continue
			}
			// Type definition: record its textual form for SYNTAX display.
			k := j
			depth := 0
			for k < end {
				if toks[k].val == "{" || toks[k].val == "(" {
					depth++
				}
				if toks[k].val == "}" || toks[k].val == ")" {
					depth--
					if depth <= 0 && toks[k].val == "}" {
						k++
						break
					}
				}
				if depth == 0 && k > j && toks[k].kind == tIdent && k+1 < end &&
					toks[k+1].val == "::=" && isUpperStart(toks[k].val) {
					break
				}
				k++
			}
			if k > j {
				m.Types[t.val] = joinToks(toks[j:min(k, end)])
			}
			i = k
			continue
		}

		// name MACRO ...
		if i+1 < end && toks[i+1].kind == tIdent && macroKinds[toks[i+1].val] {
			d, next := parseMacroDef(toks, i, end, m.Name)
			if d != nil {
				m.Defs = append(m.Defs, d)
			}
			i = next
			continue
		}
		if i+1 < end && toks[i+1].kind == tIdent && toks[i+1].val == "OBJECT" &&
			i+2 < end && toks[i+2].kind == tIdent && toks[i+2].val == "IDENTIFIER" {
			j := i + 3
			for j < end && toks[j].val != "::=" {
				j++
			}
			if j < end {
				d := &rawDef{Name: t.val, Module: m.Name, Macro: "OBJECT IDENTIFIER"}
				parent, subs, abs, next := parseOIDExpr(toks, j+1, end)
				d.Parent, d.Subs, d.Abs = parent, subs, abs
				m.Defs = append(m.Defs, d)
				i = next
				continue
			}
		}
		i++
	}
}

func isUpperStart(s string) bool {
	return len(s) > 0 && s[0] >= 'A' && s[0] <= 'Z'
}

func parseMacroDef(toks []token, i, end int, module string) (*rawDef, int) {
	d := &rawDef{Name: toks[i].val, Module: module, Macro: toks[i+1].val}
	j := i + 2
	depth := 0
	for j < end {
		v := toks[j].val
		if depth == 0 && v == "::=" {
			break
		}
		if v == "{" || v == "(" {
			depth++
			j++
			continue
		}
		if v == "}" || v == ")" {
			depth--
			j++
			continue
		}
		if depth == 0 && toks[j].kind == tIdent && sectionKeywords[v] {
			j = readSection(toks, j, end, d)
			continue
		}
		j++
	}
	if j >= end {
		return d, end
	}
	// Value after ::=
	j++
	if j < end && toks[j].val == "{" {
		parent, subs, abs, next := parseOIDExpr(toks, j, end)
		d.Parent, d.Subs, d.Abs = parent, subs, abs
		return d, next
	}
	if j < end && toks[j].kind == tNumber {
		// SMIv1 TRAP-TYPE: OID is enterprise.0.<n>
		d.Parent = d.Refs2Enterprise()
		d.Subs = []string{"0", toks[j].val}
		return d, j + 1
	}
	return d, j
}

// Refs2Enterprise returns the enterprise reference captured for TRAP-TYPE.
func (d *rawDef) Refs2Enterprise() string { return d.enterprise }

// readSection consumes one "KEYWORD value" pair and stores it on d.
func readSection(toks []token, j, end int, d *rawDef) int {
	kw := toks[j].val
	j++
	switch kw {
	case "SYNTAX":
		start := j
		depth := 0
		for j < end {
			v := toks[j].val
			if depth == 0 && v == "::=" {
				break
			}
			if v == "{" || v == "(" {
				depth++
			}
			if v == "}" || v == ")" {
				depth--
				if depth < 0 {
					break
				}
			}
			if depth == 0 && toks[j].kind == tIdent && sectionKeywords[v] && j > start {
				break
			}
			j++
		}
		d.Syntax = joinToks(toks[start:j])
	case "DESCRIPTION", "REFERENCE", "UNITS", "DISPLAY-HINT", "ORGANIZATION",
		"CONTACT-INFO", "LAST-UPDATED", "PRODUCT-RELEASE", "REVISION":
		if j < end && toks[j].kind == tString {
			val := toks[j].val
			switch kw {
			case "DESCRIPTION":
				// MODULE-IDENTITY blocks contain one DESCRIPTION per revision;
				// keep the module's primary description.
				if d.Desc == "" {
					d.Desc = val
				}
			case "REFERENCE":
				if d.Ref == "" {
					d.Ref = val
				}
			case "UNITS":
				d.Units = val
			}
			j++
		}
	case "MAX-ACCESS", "ACCESS":
		if j < end && toks[j].kind == tIdent {
			d.Access = toks[j].val
			j++
		}
	case "STATUS":
		if j < end && toks[j].kind == tIdent {
			d.Status = toks[j].val
			j++
		}
	case "INDEX", "AUGMENTS":
		if j < end && toks[j].val == "{" {
			var names []string
			j++
			for j < end && toks[j].val != "}" {
				if toks[j].kind == tIdent && !sectionKeywords[toks[j].val] {
					names = append(names, toks[j].val)
				}
				j++
			}
			if j < end {
				j++
			}
			if kw == "INDEX" {
				d.Index = names
			} else {
				d.Augments = names
			}
		}
	case "DEFVAL":
		if j < end && toks[j].val == "{" {
			start := j
			for j < end && toks[j].val != "}" {
				j++
			}
			if j < end {
				j++
			}
			d.DefVal = joinToks(toks[start:j])
		}
	case "OBJECTS", "NOTIFICATIONS":
		if j < end && toks[j].val == "{" {
			j++
			for j < end && toks[j].val != "}" {
				if toks[j].kind == tIdent {
					d.Refs = append(d.Refs, toks[j].val)
				}
				j++
			}
			if j < end {
				j++
			}
		}
	case "ENTERPRISE":
		if j < end && toks[j].kind == tIdent {
			d.enterprise = toks[j].val
			j++
		} else if j < end && toks[j].val == "{" {
			parent, subs, _, next := parseOIDExpr(toks, j, end)
			d.enterprise = parent
			if len(subs) > 0 {
				d.enterpriseOID = strings.Join(subs, ".")
			}
			j = next
		}
	}
	return j
}

// parseOIDExpr parses "{ a 1 }" style OID values starting at the '{' token.
func parseOIDExpr(toks []token, k, end int) (parent string, subs []string, abs bool, next int) {
	if k >= end || toks[k].val != "{" {
		return "", nil, false, k
	}
	j := k + 1
	type item struct{ name, num string }
	var items []item
	for j < end && toks[j].val != "}" {
		switch {
		case toks[j].kind == tIdent:
			it := item{name: toks[j].val}
			if j+3 < end && toks[j+1].val == "(" && toks[j+2].kind == tNumber && toks[j+3].val == ")" {
				it.num = toks[j+2].val
				j += 4
			} else {
				j++
			}
			items = append(items, it)
		case toks[j].kind == tNumber:
			items = append(items, item{num: toks[j].val})
			j++
		default:
			j++
		}
	}
	next = j + 1
	if len(items) == 0 {
		return "", nil, false, next
	}
	if items[0].name != "" {
		parent = items[0].name
		for _, it := range items[1:] {
			if it.num != "" {
				subs = append(subs, it.num)
			} else if it.name != "" {
				subs = append(subs, it.name) // unresolved symbolic sub-identifier
			}
		}
		return parent, subs, false, next
	}
	abs = true
	for _, it := range items {
		if it.num != "" {
			subs = append(subs, it.num)
		}
	}
	return "", subs, abs, next
}

func joinToks(ts []token) string {
	var sb strings.Builder
	for i, t := range ts {
		v := t.val
		if t.kind == tString {
			v = `"` + v + `"`
		}
		if i > 0 {
			prev := ts[i-1].val
			space := true
			switch v {
			case ",", ")", "]", "}", "..":
				space = false
			case "(":
				space = false
			}
			if ts[i-1].kind == tString {
				space = true
			}
			switch prev {
			case "(", "{", "[", "..", "|":
				space = false
			}
			if space {
				sb.WriteString(" ")
			}
		}
		sb.WriteString(v)
	}
	return sb.String()
}
