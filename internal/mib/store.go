package mib

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Node is one OID tree node enriched with the metadata declared by its MIB.
type Node struct {
	OID      string   `json:"oid"`
	Name     string   `json:"name"`
	Module   string   `json:"module"`
	Macro    string   `json:"macro"`
	Syntax   string   `json:"syntax"`
	BaseType string   `json:"baseType"`
	Access   string   `json:"access"`
	Status   string   `json:"status"`
	Units    string   `json:"units"`
	DefVal   string   `json:"defVal"`
	Index    []string `json:"index"`
	Augments []string `json:"augments"`
	Desc     string   `json:"desc"`
	Refs     []string `json:"refs"`
	Kind     string   `json:"kind"`
	Children []*Node  `json:"-"`
	HasChild bool     `json:"hasChild"`

	placeholder bool
	dirty       bool
}

// ModuleInfo summarizes one loaded module.
type ModuleInfo struct {
	Name     string   `json:"name"`
	Nodes    int      `json:"nodes"`
	Missing  []string `json:"missing"`
	Imported []string `json:"imported"`
	Builtin  bool     `json:"builtin"`
}

// Store holds every loaded MIB node plus the name index.
type Store struct {
	mu      sync.RWMutex
	nodes   map[string]*Node
	byName  map[string]*Node
	modules map[string]*ModuleInfo
	types   map[string]string
	pending []*rawDef
	version int
}

var baseOIDs = map[string]string{
	"ccitt":            "0",
	"iso":              "1",
	"joint-iso-ccitt":  "2",
	"zeroDotZero":      "0.0",
	"itu-t":            "0",
	"org":              "1.3",
	"dod":              "1.3.6",
	"internet":         "1.3.6.1",
	"directory":        "1.3.6.1.1",
	"mgmt":             "1.3.6.1.2",
	"mib-2":            "1.3.6.1.2.1",
	"transmission":     "1.3.6.1.2.1.10",
	"experimental":     "1.3.6.1.3",
	"private":          "1.3.6.1.4",
	"enterprises":      "1.3.6.1.4.1",
	"security":         "1.3.6.1.5",
	"snmpV2":           "1.3.6.1.6",
	"snmpDomains":      "1.3.6.1.6.1",
	"snmpProxys":       "1.3.6.1.6.2",
	"snmpModules":      "1.3.6.1.6.3",
	"mib-2.system":     "1.3.6.1.2.1.1",
	"mib-2.interfaces": "1.3.6.1.2.1.2",
}

// NewStore returns a store pre-populated with the ISO root nodes.
func NewStore() *Store {
	s := &Store{
		nodes:   map[string]*Node{},
		byName:  map[string]*Node{},
		modules: map[string]*ModuleInfo{},
		types:   map[string]string{},
	}
	for _, root := range []struct{ oid, name string }{
		{"0", "ccitt"}, {"1", "iso"}, {"2", "joint-iso-ccitt"},
	} {
		n := &Node{OID: root.oid, Name: root.name, Module: "SNMPv2-SMI", Kind: "node"}
		s.nodes[n.OID] = n
		s.byName[n.Name] = n
	}
	return s
}

// Version increments on every mutation so callers can cache safely.
func (s *Store) Version() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

// AddModule parses and merges one MIB source text. It returns one ModuleInfo
// per module found in the text.
func (s *Store) AddModule(src string, builtin bool) []ModuleInfo {
	mods := ParseModules(src)
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []ModuleInfo
	for _, m := range mods {
		info := s.addParsed(m, builtin)
		out = append(out, info)
	}
	s.retryPending()
	s.version++
	return out
}

func (s *Store) addParsed(m *moduleResult, builtin bool) ModuleInfo {
	// Merge imported textual conventions first so SYNTAX values can be resolved.
	for name, def := range m.Types {
		if _, ok := s.types[name]; !ok {
			s.types[name] = def
		}
	}

	batch := map[string]string{}
	for _, d := range m.Defs {
		if d.Abs && len(d.Subs) > 0 {
			d.OID = strings.Join(d.Subs, ".")
			if d.Name != "" {
				batch[d.Name] = d.OID
			}
		}
	}
	for progress := true; progress; {
		progress = false
		for _, d := range m.Defs {
			if d.OID != "" {
				continue
			}
			if oid, ok := s.resolveDef(d, batch); ok {
				d.OID = oid
				if d.Name != "" {
					batch[d.Name] = oid
				}
				progress = true
			}
		}
	}
	for _, d := range m.Defs {
		if d.OID == "" {
			s.pending = append(s.pending, d)
		}
	}

	missingSet := map[string]bool{}
	info := ModuleInfo{Name: m.Name, Builtin: builtin}
	for _, imp := range m.Imports {
		if _, ok := s.byName[imp.Symbol]; !ok {
			if _, ok := baseOIDs[imp.Symbol]; !ok {
				missingSet[imp.Module] = true
			}
		}
	}
	for mod := range missingSet {
		info.Missing = append(info.Missing, mod)
	}
	sort.Strings(info.Missing)

	var created []*Node
	for _, d := range m.Defs {
		if d.OID == "" {
			continue
		}
		n := s.upsert(d)
		if n != nil {
			created = append(created, n)
		}
	}

	// Classify after the whole module is merged so parent/child relations exist.
	s.classify(created)

	info.Nodes = len(created)
	prev, existed := s.modules[m.Name]
	if existed {
		info.Nodes += prev.Nodes
	}
	s.modules[m.Name] = &info
	return info
}

func (s *Store) upsert(d *rawDef) *Node {
	n, ok := s.nodes[d.OID]
	if !ok {
		n = &Node{OID: d.OID}
		s.nodes[d.OID] = n
		if d.OID != "" && !isRootOID(d.OID) {
			s.attach(n)
		}
	}
	if d.Name != "" && n.Name == "" {
		n.Name = d.Name
	}
	if d.Name != "" {
		if _, exists := s.byName[d.Name]; !exists {
			s.byName[d.Name] = n
		}
	}
	if n.Module == "" {
		n.Module = d.Module
	}
	n.Macro = d.Macro
	n.Syntax = d.Syntax
	n.BaseType = s.baseType(d.Syntax)
	n.Access = d.Access
	n.Status = d.Status
	n.Units = d.Units
	n.DefVal = d.DefVal
	n.Index = d.Index
	n.Augments = d.Augments
	n.Refs = d.Refs
	if d.Desc != "" {
		n.Desc = d.Desc
	}
	if n.placeholder {
		n.placeholder = d.Name == ""
	}
	return n
}

func (s *Store) attach(n *Node) {
	po := parentOf(n.OID)
	if po == "" {
		return
	}
	p := s.ensureNode(po)
	p.Children = append(p.Children, n)
	p.dirty = true
	p.HasChild = true
}

func (s *Store) ensureNode(oid string) *Node {
	if n, ok := s.nodes[oid]; ok {
		return n
	}
	n := &Node{OID: oid, placeholder: true}
	s.nodes[oid] = n
	if oid != "0" && oid != "1" && oid != "2" {
		s.attach(n)
	}
	return n
}

func (s *Store) classify(nodes []*Node) {
	// Pass 1: entries (declared INDEX / AUGMENTS) and notifications.
	for _, n := range nodes {
		switch {
		case n.Macro == "NOTIFICATION-TYPE" || n.Macro == "TRAP-TYPE":
			n.Kind = "notification"
		case len(n.Index) > 0 || len(n.Augments) > 0:
			n.Kind = "entry"
		case n.Macro == "OBJECT-TYPE" && strings.HasPrefix(n.Syntax, "SEQUENCE") &&
			!strings.HasPrefix(n.Syntax, "SEQUENCE OF"):
			n.Kind = "entry"
		}
	}
	// Pass 2: tables own an entry child.
	for _, n := range nodes {
		if n.Kind != "" {
			continue
		}
		for _, c := range n.Children {
			if c.Kind == "entry" {
				n.Kind = "table"
				break
			}
		}
	}
	// Pass 3: columns, scalars and plain nodes.
	for _, n := range nodes {
		if n.Kind != "" {
			continue
		}
		p := s.nodes[parentOf(n.OID)]
		if p != nil && p.Kind == "entry" {
			n.Kind = "column"
			continue
		}
		if n.Macro == "MODULE-IDENTITY" || n.Macro == "OBJECT-IDENTITY" ||
			n.Macro == "OBJECT IDENTIFIER" || n.Macro == "OBJECT-GROUP" ||
			n.Macro == "NOTIFICATION-GROUP" || n.Macro == "MODULE-COMPLIANCE" ||
			n.Macro == "AGENT-CAPABILITIES" {
			if !n.HasChild {
				n.Kind = "node"
			} else {
				n.Kind = "node"
			}
			continue
		}
		switch n.Access {
		case "read-only", "read-write", "read-create", "notify", "read-only ":
			n.Kind = "scalar"
		default:
			n.Kind = "node"
		}
	}
	// Tables created before their entry arrived need fixing up.
	for _, n := range nodes {
		if n.Kind == "node" || n.Kind == "" {
			for _, c := range n.Children {
				if c.Kind == "entry" {
					n.Kind = "table"
					break
				}
			}
		}
	}
}

func (s *Store) baseType(syntax string) string {
	if syntax == "" {
		return ""
	}
	fields := strings.Fields(syntax)
	if len(fields) == 0 {
		return ""
	}
	first := fields[0]
	if first == "SEQUENCE" && len(fields) > 2 {
		return "SEQUENCE OF"
	}
	if first == "OCTET" && len(fields) > 1 && fields[1] == "STRING" {
		return "OCTET STRING"
	}
	if first == "OBJECT" && len(fields) > 1 && fields[1] == "IDENTIFIER" {
		return "OBJECT IDENTIFIER"
	}
	// Resolve one level of textual convention indirection.
	if def, ok := s.types[first]; ok && def != "" && !strings.EqualFold(def, first) {
		return s.baseType(def)
	}
	return first
}

// Children returns the direct children of oid sorted numerically.
func (s *Store) Children(oid string) []*Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.nodes[oid]
	if n == nil {
		return nil
	}
	if n.dirty {
		sort.Slice(n.Children, func(i, j int) bool {
			return oidLess(n.Children[i].OID, n.Children[j].OID)
		})
		n.dirty = false
	}
	return n.Children
}

// Roots returns the top-level nodes (ccitt, iso, joint-iso-ccitt).
func (s *Store) Roots() []*Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Node, 0, 3)
	for _, oid := range []string{"0", "1", "2"} {
		if n, ok := s.nodes[oid]; ok {
			out = append(out, n)
		}
	}
	return out
}

// Get returns the node at the exact OID, if any.
func (s *Store) Get(oid string) *Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.nodes[normalizeOID(oid)]
}

// Resolve maps an instance OID to its defining node plus the instance suffix.
func (s *Store) Resolve(oid string) (label string, n *Node, suffix string) {
	oid = normalizeOID(oid)
	if oid == "" {
		return "", nil, ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	cur := oid
	for {
		if n, ok := s.nodes[cur]; ok && n.Name != "" {
			name := n.Name
			sfx := strings.TrimPrefix(oid, cur)
			sfx = strings.TrimPrefix(sfx, ".")
			if sfx != "" {
				name = name + "." + sfx
			}
			return name, n, sfx
		}
		idx := strings.LastIndex(cur, ".")
		if idx < 0 {
			break
		}
		cur = cur[:idx]
	}
	// Fall back to symbolic sub-identifier names when available.
	return oid, nil, ""
}

// LookupName resolves a symbolic name (optionally MODULE::name) to an OID.
func (s *Store) LookupName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if i := strings.Index(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	name = strings.TrimPrefix(name, ".")
	s.mu.RLock()
	defer s.mu.RUnlock()
	if n, ok := s.byName[name]; ok {
		return n.OID, true
	}
	if o, ok := baseOIDs[name]; ok {
		return o, true
	}
	return "", false
}

// Search performs a substring match over name, OID and description.
func (s *Store) Search(q string, limit int) []*Node {
	return s.SearchIn(q, "", limit)
}

// SearchIn matches like Search but can restrict hits to one module, which is
// what the sidebar uses while a library is selected.
func (s *Store) SearchIn(q, module string, limit int) []*Node {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	mod := strings.ToLower(strings.TrimSpace(module))
	if limit <= 0 {
		limit = 100
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Node
	for _, n := range s.nodes {
		if n.Name == "" && !n.HasChild {
			continue
		}
		if mod != "" && strings.ToLower(n.Module) != mod {
			continue
		}
		if strings.Contains(strings.ToLower(n.Name), q) ||
			strings.Contains(n.OID, q) ||
			strings.Contains(strings.ToLower(n.Module), q) ||
			strings.Contains(strings.ToLower(n.Desc), q) {
			out = append(out, n)
			if len(out) >= limit*4 {
				break
			}
		}
	}
	sortNodes(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ModuleForest returns the roots of one module's own OID forest together with
// its direct children. Ancestors declared by other modules (mib-2, enterprises…)
// are skipped, so a single library can be browsed on its own.
func (s *Store) ModuleForest(module string) ([]*Node, map[string][]*Node) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	want := strings.ToLower(strings.TrimSpace(module))
	kids := map[string][]*Node{}
	if want == "" {
		return nil, kids
	}
	members := make([]*Node, 0, 64)
	in := map[string]bool{}
	// Iterating the map is unordered, so collect first and sort afterwards to
	// keep the traversal deterministic.
	for _, n := range s.nodes {
		if n.Name == "" || strings.ToLower(n.Module) != want {
			continue
		}
		members = append(members, n)
		in[n.OID] = true
	}
	roots := make([]*Node, 0, len(members))
	for _, n := range members {
		p := parentOf(n.OID)
		for p != "" && !in[p] {
			p = parentOf(p)
		}
		if p == "" {
			roots = append(roots, n)
		} else {
			kids[p] = append(kids[p], n)
		}
	}
	sortNodes(roots)
	for _, list := range kids {
		sortNodes(list)
	}
	return roots, kids
}

// ModuleNodes lists every named node declared by module in OID order.
func (s *Store) ModuleNodes(module string) []*Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	want := strings.ToLower(strings.TrimSpace(module))
	out := make([]*Node, 0, 32)
	for _, n := range s.nodes {
		if n.Name != "" && strings.ToLower(n.Module) == want {
			out = append(out, n)
		}
	}
	sortNodes(out)
	return out
}

func sortNodes(list []*Node) {
	sort.Slice(list, func(i, j int) bool { return oidLess(list[i].OID, list[j].OID) })
}

// Modules lists loaded modules sorted by name.
func (s *Store) Modules() []ModuleInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ModuleInfo, 0, len(s.modules))
	for _, m := range s.modules {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Stats reports total nodes and modules.
func (s *Store) Stats() (nodes, modules int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.nodes), len(s.modules)
}

// resolveDef computes the OID of one definition using already-known symbols.
func (s *Store) resolveDef(d *rawDef, batch map[string]string) (string, bool) {
	parent := d.Parent
	if parent == "" {
		return "", false
	}
	if isNumericOID(parent) {
		return joinOID(parent, d.Subs), true
	}
	if v, ok := batch[parent]; ok && v != "" {
		return joinOID(v, d.Subs), true
	}
	if n, ok := s.byName[parent]; ok && n.OID != "" {
		return joinOID(n.OID, d.Subs), true
	}
	if v, ok := baseOIDs[parent]; ok {
		return joinOID(v, d.Subs), true
	}
	return "", false
}

// retryPending re-attempts definitions that referenced symbols loaded later.
func (s *Store) retryPending() {
	for progress := true; progress; {
		progress = false
		still := make([]*rawDef, 0, len(s.pending))
		var created []*Node
		for _, d := range s.pending {
			oid, ok := s.resolveDef(d, nil)
			if !ok {
				still = append(still, d)
				continue
			}
			d.OID = oid
			if n := s.upsert(d); n != nil {
				created = append(created, n)
			}
			progress = true
		}
		s.pending = still
		s.classify(created)
	}
}

// Reset clears every loaded module and restores the ISO roots.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = map[string]*Node{}
	s.byName = map[string]*Node{}
	s.modules = map[string]*ModuleInfo{}
	s.types = map[string]string{}
	s.pending = nil
	for _, root := range []struct{ oid, name string }{
		{"0", "ccitt"}, {"1", "iso"}, {"2", "joint-iso-ccitt"},
	} {
		n := &Node{OID: root.oid, Name: root.name, Module: "SNMPv2-SMI", Kind: "node"}
		s.nodes[n.OID] = n
		s.byName[n.Name] = n
	}
	s.version++
}

func normalizeOID(oid string) string {
	oid = strings.TrimSpace(oid)
	oid = strings.TrimPrefix(oid, ".")
	oid = strings.TrimSuffix(oid, ".")
	return oid
}

func joinOID(parent string, subs []string) string {
	parts := make([]string, 0, len(subs)+1)
	if parent != "" {
		parts = append(parts, parent)
	}
	for _, s := range subs {
		if s == "" {
			continue
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ".")
}

func parentOf(oid string) string {
	i := strings.LastIndex(oid, ".")
	if i < 0 {
		return ""
	}
	return oid[:i]
}

func isRootOID(oid string) bool {
	return oid == "0" || oid == "1" || oid == "2"
}

func isNumericOID(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if part == "" {
			return false
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func oidLess(a, b string) bool {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		ai, _ := strconv.Atoi(as[i])
		bi, _ := strconv.Atoi(bs[i])
		if ai != bi {
			return ai < bi
		}
	}
	return len(as) < len(bs)
}

// Ensure fmt stays referenced for future diagnostics.
var _ = fmt.Sprintf
