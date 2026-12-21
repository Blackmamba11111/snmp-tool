package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"snmptool/internal/desktop"
	"snmptool/internal/mib"
	"snmptool/internal/snmpcli"
)

// Server exposes the MIB store and SNMP engine over a local HTTP API.
type Server struct {
	Store   *mib.Store
	Recv    *snmpcli.TrapReceiver
	Static  fs.FS
	Version string
	OnQuit  func()
	// PickFiles opens the native file dialog; tests replace it.
	PickFiles func(title string, multiple bool) ([]string, error)
	// StatePath is the file the UI state document is persisted to. Empty keeps
	// the state in memory only.
	StatePath string
	// Liveness records UI heartbeats; nil disables liveness tracking.
	Liveness    *Liveness
	opMu        sync.Mutex
	stateMu     sync.Mutex
	stateRaw    []byte
	stateLoaded bool
}

// Handler builds the complete route table.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/snmp", s.handleSnmp)
	mux.HandleFunc("POST /api/notify", s.handleNotify)

	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("POST /api/quit", s.handleQuit)
	mux.HandleFunc("POST /api/ping", s.handlePing)
	mux.HandleFunc("GET /api/state", s.handleGetState)
	mux.HandleFunc("POST /api/state", s.handleSetState)
	mux.HandleFunc("GET /api/mib/tree", s.handleTree)
	mux.HandleFunc("GET /api/mib/node", s.handleNode)
	mux.HandleFunc("GET /api/mib/search", s.handleSearch)
	mux.HandleFunc("GET /api/mib/modules", s.handleModules)
	mux.HandleFunc("GET /api/mib/module", s.handleModule)
	mux.HandleFunc("POST /api/mib/import", s.handleImport)
	mux.HandleFunc("POST /api/mib/pick", s.handlePick)
	mux.HandleFunc("POST /api/mib/reset", s.handleReset)
	mux.HandleFunc("POST /api/mib/lookup", s.handleLookup)

	mux.HandleFunc("GET /api/trap/status", s.handleTrapStatus)
	mux.HandleFunc("POST /api/trap/start", s.handleTrapStart)
	mux.HandleFunc("POST /api/trap/stop", s.handleTrapStop)
	mux.HandleFunc("GET /api/trap/events", s.handleTrapEvents)
	mux.HandleFunc("POST /api/trap/clear", s.handleTrapClear)
	mux.HandleFunc("GET /api/trap/stream", s.handleTrapStream)

	if s.Static != nil {
		mux.Handle("/", http.FileServer(http.FS(s.Static)))
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

type snmpRequest struct {
	Config  snmpcli.Config   `json:"config"`
	Op      string           `json:"op"`
	OIDs    []string         `json:"oids"`
	SetVars []snmpcli.SetVar `json:"setVars"`
}

func (s *Server) handleSnmp(w http.ResponseWriter, r *http.Request) {
	var req snmpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		badRequest(w, "invalid request body: "+err.Error())
		return
	}
	op := strings.ToLower(strings.TrimSpace(req.Op))
	appendZero := op == "get" || op == "getnext" || op == "getbulk" || op == "set"
	oids := make([]string, 0, len(req.OIDs))
	for _, raw := range req.OIDs {
		for _, part := range splitList(raw) {
			oids = append(oids, s.resolveInput(part, appendZero))
		}
	}
	for i := range req.SetVars {
		req.SetVars[i].OID = s.resolveInput(req.SetVars[i].OID, true)
	}

	s.opMu.Lock()
	res := snmpcli.Execute(req.Config, op, oids, req.SetVars, s.Store)
	s.opMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleNotify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config snmpcli.Config   `json:"config"`
		Spec   snmpcli.TrapSpec `json:"spec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		badRequest(w, "invalid request body: "+err.Error())
		return
	}
	req.Spec.NotifyOID = s.resolveInput(req.Spec.NotifyOID, false)
	for i := range req.Spec.Vars {
		req.Spec.Vars[i].OID = s.resolveInput(req.Spec.Vars[i].OID, false)
	}
	s.opMu.Lock()
	res := snmpcli.SendNotification(req.Config, req.Spec, s.Store)
	s.opMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	if s.OnQuit != nil {
		go func() {
			time.Sleep(80 * time.Millisecond)
			s.OnQuit()
		}()
	}
}

// touch records UI liveness from request handlers or the event stream.
func (s *Server) touch() {
	if s.Liveness != nil {
		s.Liveness.Touch(time.Now())
	}
}

// handlePing receives the page heartbeat. Its main purpose is liveness: a
// process whose page stops heartbeating can shut itself down instead of
// lingering without a window.
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	s.touch()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	nodes, modules := s.Store.Stats()
	running, port, count, lastErr := s.Recv.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"app":         "SNMP Tool",
		"version":     s.Version,
		"nodes":       nodes,
		"modules":     modules,
		"trapRunning": running,
		"trapPort":    port,
		"trapCount":   count,
		"trapError":   lastErr,
		"builtin":     mib.BuiltinNames(),
	})
}

// handleTree serves the sidebar tree. With module= it walks that module's own
// forest (cross-module ancestors skipped); without it the global OID tree.
func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	oid := strings.TrimSpace(r.URL.Query().Get("oid"))
	module := strings.TrimSpace(r.URL.Query().Get("module"))
	type childNode struct {
		OID      string `json:"oid"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Syntax   string `json:"syntax,omitempty"`
		Access   string `json:"access,omitempty"`
		HasChild bool   `json:"hasChild"`
	}
	var children []*mib.Node
	hasChild := func(c *mib.Node) bool { return len(s.Store.Children(c.OID)) > 0 }
	if module != "" {
		roots, kids := s.Store.ModuleForest(module)
		if oid == "" {
			children = roots
		} else {
			children = kids[oid]
		}
		hasChild = func(c *mib.Node) bool { return len(kids[c.OID]) > 0 }
	} else if oid == "" {
		children = s.Store.Roots()
	} else {
		children = s.Store.Children(oid)
	}
	out := make([]childNode, 0, len(children))
	for _, c := range children {
		name := c.Name
		if name == "" {
			name = c.OID
		}
		out = append(out, childNode{
			OID:      c.OID,
			Name:     name,
			Kind:     c.Kind,
			Syntax:   c.Syntax,
			Access:   c.Access,
			HasChild: hasChild(c),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"oid": oid, "module": module, "children": out})
}

func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	oid := strings.TrimSpace(strings.TrimPrefix(r.URL.Query().Get("oid"), "."))
	n := s.Store.Get(oid)
	if n == nil {
		label, resolved, sfx := s.Store.Resolve(oid)
		if resolved == nil {
			writeJSON(w, http.StatusOK, map[string]any{"oid": oid, "name": label, "unknown": true})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"oid": oid, "name": label, "baseName": resolved.Name, "suffix": sfx,
			"node": resolved,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"oid": oid, "name": n.Name, "node": n})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	module := strings.TrimSpace(r.URL.Query().Get("module"))
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	nodes := s.Store.SearchIn(q, module, limit)
	type item struct {
		OID    string `json:"oid"`
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		Syntax string `json:"syntax"`
		Module string `json:"module"`
		Access string `json:"access"`
	}
	out := make([]item, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, item{OID: n.OID, Name: n.Name, Kind: n.Kind, Syntax: n.Syntax, Module: n.Module, Access: n.Access})
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q, "results": out})
}

func (s *Server) handleModules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"modules": s.Store.Modules()})
}

// handleModule lists every node of one MIB library with all fields, used by
// the module export action and by callers that want a flat inventory.
func (s *Server) handleModule(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		badRequest(w, "module name is required")
		return
	}
	nodes := s.Store.ModuleNodes(name)
	if len(nodes) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"module": name, "count": 0, "nodes": []*mib.Node{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"module": name, "count": len(nodes), "nodes": nodes})
}

type fileResult struct {
	File    string           `json:"file"`
	Modules []mib.ModuleInfo `json:"modules"`
	Error   string           `json:"error,omitempty"`
}

// importFile is one module source supplied by the browser or the file dialog.
type importFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// importNamed parses every supplied module and returns the per-file outcome.
func (s *Server) importNamed(files []importFile) []fileResult {
	results := make([]fileResult, 0, len(files))
	for _, f := range files {
		if strings.TrimSpace(f.Content) == "" {
			results = append(results, fileResult{File: f.Name, Error: "empty file"})
			continue
		}
		infos := s.Store.AddModule(f.Content, false)
		fr := fileResult{File: f.Name, Modules: infos}
		if len(infos) == 0 {
			fr.Error = "no MIB module recognised (file must contain a DEFINITIONS ::= BEGIN block)"
		}
		results = append(results, fr)
	}
	return results
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Files []importFile `json:"files"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		badRequest(w, "cannot read body")
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		badRequest(w, "invalid request body: "+err.Error())
		return
	}
	if len(req.Files) == 0 {
		badRequest(w, "no files supplied")
		return
	}
	results := s.importNamed(req.Files)
	nodes, modules := s.Store.Stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"nodes":   nodes,
		"modules": modules,
	})
}

// handlePick opens a native file dialog, reads the chosen MIB files and imports
// them in one step. WKWebView never presents a panel for <input type="file">,
// so macOS drives the dialog from here instead.
func (s *Server) handlePick(w http.ResponseWriter, r *http.Request) {
	pick := s.PickFiles
	if pick == nil {
		pick = desktop.PickFiles
	}
	paths, err := pick("导入 MIB 文件", true)
	switch {
	case errors.Is(err, desktop.ErrUnsupported):
		writeJSON(w, http.StatusOK, map[string]any{"fallback": true})
		return
	case errors.Is(err, desktop.ErrCancelled):
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	case err != nil:
		badRequest(w, err.Error())
		return
	}
	if len(paths) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}

	files, accepted := collectMibFiles(paths)
	if len(files) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}
	results := s.importNamed(files)
	nodes, modules := s.Store.Stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"results": results,
		"nodes":   nodes,
		"modules": modules,
		"picked":  accepted,
	})
}

// collectMibFiles expands the selected paths into readable module sources.
// Directories are expanded to the MIB files they contain.
func collectMibFiles(paths []string) ([]importFile, []string) {
	files := make([]importFile, 0, len(paths))
	accepted := make([]string, 0, len(paths))
	for _, p := range paths {
		info, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		if info.IsDir() {
			entries, _ := os.ReadDir(p)
			for _, e := range entries {
				if e.IsDir() || !mibFileExt(e.Name()) {
					continue
				}
				full := filepath.Join(p, e.Name())
				if content, ok := readMibFile(full); ok {
					files = append(files, importFile{Name: full, Content: content})
					accepted = append(accepted, full)
				}
			}
			continue
		}
		if content, ok := readMibFile(p); ok {
			files = append(files, importFile{Name: p, Content: content})
			accepted = append(accepted, p)
		}
	}
	return files, accepted
}

func mibFileExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mib", ".txt", ".my", ".asn", ".asn1", ".asn2":
		return true
	}
	return false
}

// readMibFile reads a module file, skipping binary or oversized content.
func readMibFile(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() > 8<<20 {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return "", false
	}
	return string(data), true
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	s.Store.Reset()
	s.Store.LoadBuiltin()
	nodes, modules := s.Store.Stats()
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "modules": modules})
}

func (s *Server) handleLookup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OIDs []string `json:"oids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		badRequest(w, "invalid request body")
		return
	}
	type item struct {
		OID      string `json:"oid"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		BaseType string `json:"baseType"`
		Syntax   string `json:"syntax"`
		Found    bool   `json:"found"`
	}
	out := make([]item, 0, len(req.OIDs))
	for _, raw := range req.OIDs {
		oid := s.resolveInput(raw, false)
		label, _, _ := s.Store.Resolve(oid)
		n := s.Store.Get(oid)
		it := item{OID: oid, Name: label}
		if n != nil {
			it.Kind = n.Kind
			it.BaseType = n.BaseType
			it.Syntax = n.Syntax
			it.Found = true
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleTrapStatus(w http.ResponseWriter, r *http.Request) {
	running, port, count, lastErr := s.Recv.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"running": running, "port": port, "count": count, "error": lastErr,
	})
}

func (s *Server) handleTrapStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port  int              `json:"port"`
		TCP   bool             `json:"tcp"`
		Users []snmpcli.V3User `json:"users"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		badRequest(w, "invalid request body")
		return
	}
	if err := s.Recv.Start(req.Port, req.Users, req.TCP); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	running, port, count, _ := s.Recv.Status()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": running, "port": port, "count": count})
}

func (s *Server) handleTrapStop(w http.ResponseWriter, r *http.Request) {
	s.Recv.Stop()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": false})
}

func (s *Server) handleTrapClear(w http.ResponseWriter, r *http.Request) {
	s.Recv.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTrapEvents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"events": s.Recv.Events()})
}

func (s *Server) handleTrapStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		badRequest(w, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()
	// An open event stream means the page is still alive; it also keeps a
	// minimized window considered alive when its JS timers get throttled.
	s.touch()

	ch, unsub := s.Recv.Subscribe()
	defer unsub()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		select {
		case ev, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
			s.touch()
		case <-ping.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
			s.touch()
		case <-r.Context().Done():
			return
		}
	}
}

// resolveInput converts a symbolic name into an OID and optionally appends the
// ".0" instance suffix for scalar objects.
func (s *Server) resolveInput(in string, appendZero bool) string {
	in = strings.TrimSpace(in)
	if in == "" {
		return ""
	}
	if isDigitsDots(in) {
		return in
	}
	oid, ok := s.Store.LookupName(in)
	suffixed := false
	if !ok {
		oid, ok = s.resolveInstanceName(in)
		suffixed = ok
	}
	if !ok {
		return in
	}
	if appendZero && oid != "" && !suffixed {
		if n := s.Store.Get(oid); n != nil && n.Kind == "scalar" && !strings.HasSuffix(oid, ".0") {
			return oid + ".0"
		}
	}
	return oid
}

// resolveInstanceName resolves symbolic instance OIDs such as sysDescr.0 or
// ifDescr.10101 by stripping trailing numeric sub-identifiers until the symbol
// matches, then re-attaching them to the resolved OID.
func (s *Server) resolveInstanceName(in string) (string, bool) {
	name := in
	var suffix []string
	for {
		if oid, ok := s.Store.LookupName(name); ok {
			if len(suffix) == 0 {
				return oid, true
			}
			return oid + "." + strings.Join(suffix, "."), true
		}
		idx := strings.LastIndex(name, ".")
		if idx <= 0 || !isDigits(name[idx+1:]) {
			return "", false
		}
		suffix = append([]string{name[idx+1:]}, suffix...)
		name = name[:idx]
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func isDigitsDots(s string) bool {
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' {
			return false
		}
	}
	return true
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == '\t' || r == ' '
	})
}
