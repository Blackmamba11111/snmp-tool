package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"snmptool/internal/desktop"
	"snmptool/internal/mib"
	"snmptool/internal/snmpcli"
)

const testModule = `TEST-VENDOR-MIB DEFINITIONS ::= BEGIN

IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, enterprises FROM SNMPv2-SMI
    DisplayString FROM SNMPv2-TC;

testVendor MODULE-IDENTITY
    LAST-UPDATED "202601010000Z"
    ORGANIZATION "Test"
    CONTACT-INFO "test@example.com"
    DESCRIPTION  "Test module."
    ::= { enterprises 99001 }

testVendorName OBJECT-TYPE
    SYNTAX      DisplayString
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Device name."
    ::= { testVendor 1 }

testVendorTable OBJECT-TYPE
    SYNTAX      SEQUENCE OF TestVendorEntry
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "Table."
    ::= { testVendor 2 }

testVendorEntry OBJECT-TYPE
    SYNTAX      TestVendorEntry
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "Entry."
    INDEX       { testVendorIndex }
    ::= { testVendorTable 1 }

TestVendorEntry ::= SEQUENCE {
    testVendorIndex  INTEGER,
    testVendorStatus INTEGER
}

testVendorIndex OBJECT-TYPE
    SYNTAX      INTEGER (1..2147483647)
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "Index."
    ::= { testVendorEntry 1 }

testVendorStatus OBJECT-TYPE
    SYNTAX      INTEGER { up(1), down(2) }
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Status."
    ::= { testVendorEntry 2 }

END
`

func newTestServer(t *testing.T) *Server {
	t.Helper()
	store := mib.NewStore()
	store.LoadBuiltin()
	return &Server{Store: store, Recv: snmpcli.NewTrapReceiver(store), Version: "test"}
}

// TestCollectMibFiles covers the directory expansion and filtering that the
// native file dialog relies on, without opening any UI.
func TestCollectMibFiles(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "TEST-VENDOR-MIB.mib")
	if err := os.WriteFile(modPath, []byte(testModule), 0o644); err != nil {
		t.Fatalf("write module: %v", err)
	}
	ignored := filepath.Join(dir, "readme.pdf")
	if err := os.WriteFile(ignored, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatalf("write ignored: %v", err)
	}
	binary := filepath.Join(dir, "binary.mib")
	if err := os.WriteFile(binary, []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	// Explicitly picked files are accepted on content (any extension may carry a
	// MIB); directory contents are filtered by extension; binary and missing
	// paths are skipped.
	files, accepted := collectMibFiles([]string{modPath, ignored, binary, dir, filepath.Join(dir, "missing.mib")})
	if len(accepted) != 3 {
		t.Fatalf("expected 3 accepted paths, got %v", accepted)
	}
	if files[0].Name != modPath {
		t.Fatalf("first entry should be the picked module, got %q", files[0].Name)
	}
	for _, p := range accepted {
		if p == binary {
			t.Fatalf("binary file must be rejected: %s", p)
		}
		if filepath.Base(p) == "missing.mib" {
			t.Fatalf("missing file must be skipped")
		}
	}
	for _, f := range files {
		if f.Content == "" {
			t.Fatalf("empty content for %s", f.Name)
		}
	}
}

// TestImportNamed checks that a picked module is registered with its OID tree.
func TestImportNamed(t *testing.T) {
	srv := newTestServer(t)
	results := srv.importNamed([]importFile{{Name: "TEST-VENDOR-MIB.mib", Content: testModule}})
	if len(results) != 1 || results[0].Error != "" {
		t.Fatalf("import failed: %+v", results)
	}
	if len(results[0].Modules) != 1 || results[0].Modules[0].Name != "TEST-VENDOR-MIB" {
		t.Fatalf("module not registered: %+v", results[0].Modules)
	}

	oid, ok := srv.Store.LookupName("testVendorStatus")
	if !ok || oid != "1.3.6.1.4.1.99001.2.1.2" {
		t.Fatalf("unexpected node oid: %q (found=%v)", oid, ok)
	}

	bad := srv.importNamed([]importFile{{Name: "broken.mib", Content: "not a module"}})
	if len(bad) != 1 || bad[0].Error == "" {
		t.Fatalf("expected a parse error, got %+v", bad)
	}
}

// TestHandlePick exercises the whole dialog handler with a stubbed picker.
func TestHandlePick(t *testing.T) {
	dir := t.TempDir()
	modPath := filepath.Join(dir, "TEST-VENDOR-MIB.mib")
	if err := os.WriteFile(modPath, []byte(testModule), 0o644); err != nil {
		t.Fatalf("write module: %v", err)
	}

	srv := newTestServer(t)
	srv.PickFiles = func(title string, multiple bool) ([]string, error) {
		if !multiple {
			t.Errorf("picker must allow multiple selection")
		}
		return []string{modPath}, nil
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/mib/pick", strings.NewReader("{}"))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Results []fileResult `json:"results"`
		Picked  []string     `json:"picked"`
		Nodes   int          `json:"nodes"`
		Modules int          `json:"modules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if len(out.Picked) != 1 || out.Picked[0] != modPath {
		t.Fatalf("unexpected picked list: %v", out.Picked)
	}
	if len(out.Results) != 1 || out.Results[0].Error != "" {
		t.Fatalf("import failed: %+v", out.Results)
	}
	if out.Modules != 5 {
		t.Fatalf("expected 4 builtin + 1 imported module, got %d", out.Modules)
	}
	if _, ok := srv.Store.LookupName("testVendorStatus"); !ok {
		t.Fatalf("picked module was not registered")
	}
}

func TestHandlePickCancelledAndFallback(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string, bool) ([]string, error)
		want string
	}{
		{"cancel", func(string, bool) ([]string, error) { return nil, desktop.ErrCancelled }, "cancelled"},
		{"unsupported", func(string, bool) ([]string, error) { return nil, desktop.ErrUnsupported }, "fallback"},
	}
	for _, tc := range cases {
		srv := newTestServer(t)
		srv.PickFiles = tc.fn
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/mib/pick", strings.NewReader("{}"))
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", tc.name, rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
		if out[tc.want] != true {
			t.Fatalf("%s: expected %s=true, got %s", tc.name, tc.want, rec.Body.String())
		}
	}
}

// TestHandleTreeByModule verifies the sidebar's per-module tree: roots skip
// foreign ancestors and children are scoped to the selected library.
func TestHandleTreeByModule(t *testing.T) {
	srv := newTestServer(t)
	type treeResp struct {
		OID      string `json:"oid"`
		Module   string `json:"module"`
		Children []struct {
			OID      string `json:"oid"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			HasChild bool   `json:"hasChild"`
		} `json:"children"`
	}
	get := func(url string) treeResp {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", url, rec.Code)
		}
		var out treeResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: decode: %v", url, err)
		}
		return out
	}

	roots := get("/api/mib/tree?module=IF-MIB")
	if roots.Module != "IF-MIB" {
		t.Fatalf("module echo = %q", roots.Module)
	}
	found := map[string]bool{}
	for _, c := range roots.Children {
		found[c.OID] = true
	}
	if !found["1.3.6.1.2.1.31"] || !found["1.3.6.1.2.1.2"] {
		t.Fatalf("IF-MIB roots = %+v", roots.Children)
	}
	// All top-level children must have module-scoped children (no false leaves
	// and no children from SNMPv2-SMI).
	for _, c := range roots.Children {
		child := get("/api/mib/tree?module=IF-MIB&oid=" + c.OID)
		if c.HasChild && len(child.Children) == 0 {
			t.Fatalf("%s reported hasChild but tree returned nothing", c.OID)
		}
		for _, cc := range child.Children {
			if !strings.HasPrefix(cc.OID, c.OID+".") {
				t.Fatalf("child %s is not under %s", cc.OID, c.OID)
			}
		}
	}
	// Global view still starts at the ISO roots.
	global := get("/api/mib/tree")
	if len(global.Children) != 3 || global.Children[1].Name != "iso" {
		t.Fatalf("global roots = %+v", global.Children)
	}
	if empty := get("/api/mib/tree?module=NO-SUCH-MODULE"); len(empty.Children) != 0 {
		t.Fatalf("unknown module returned %+v", empty.Children)
	}
}

// TestHandleModuleInventory covers the flat per-module listing used for
// reading every field and for CSV export, plus module-scoped search.
func TestHandleModuleInventory(t *testing.T) {
	srv := newTestServer(t)
	srv.importNamed([]importFile{{Name: "TEST-VENDOR-MIB.mib", Content: testModule}})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/mib/module?name=TEST-VENDOR-MIB", nil)
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Module string     `json:"module"`
		Count  int        `json:"count"`
		Nodes  []mib.Node `json:"nodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Count != 6 || len(out.Nodes) != 6 {
		t.Fatalf("count=%d len=%d nodes=%+v", out.Count, len(out.Nodes), out.Nodes)
	}
	var status *mib.Node
	for i := range out.Nodes {
		if out.Nodes[i].Name == "testVendorStatus" {
			status = &out.Nodes[i]
		}
	}
	if status == nil {
		t.Fatal("testVendorStatus missing from inventory")
	}
	if status.OID != "1.3.6.1.4.1.99001.2.1.2" || status.Module != "TEST-VENDOR-MIB" ||
		!strings.HasPrefix(status.Syntax, "INTEGER") || status.Access != "read-only" ||
		status.Status != "current" || status.Desc != "Status." || status.Kind != "column" {
		t.Fatalf("node details = %+v", status)
	}
	// Missing name is rejected.
	bad := httptest.NewRecorder()
	srv.Handler().ServeHTTP(bad, httptest.NewRequest(http.MethodGet, "/api/mib/module", nil))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("missing name status = %d", bad.Code)
	}

	// Module-scoped search.
	srec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(srec, httptest.NewRequest(http.MethodGet, "/api/mib/search?q=testVendor&module=TEST-VENDOR-MIB&limit=50", nil))
	var sres struct {
		Results []struct {
			Name   string `json:"name"`
			Module string `json:"module"`
		} `json:"results"`
	}
	if err := json.Unmarshal(srec.Body.Bytes(), &sres); err != nil {
		t.Fatalf("search decode: %v", err)
	}
	if len(sres.Results) == 0 {
		t.Fatal("module search returned nothing")
	}
	for _, r := range sres.Results {
		if r.Module != "TEST-VENDOR-MIB" {
			t.Fatalf("search leaked %s from %s", r.Name, r.Module)
		}
	}
	// Same query restricted to another module yields nothing.
	orec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(orec, httptest.NewRequest(http.MethodGet, "/api/mib/search?q=testVendor&module=IF-MIB", nil))
	var ores struct {
		Results []struct {
			Name string `json:"name"`
		} `json:"results"`
	}
	if err := json.Unmarshal(orec.Body.Bytes(), &ores); err != nil {
		t.Fatalf("search decode: %v", err)
	}
	if len(ores.Results) != 0 {
		t.Fatalf("module filter ignored: %+v", ores.Results)
	}
}

// TestResolveInput covers numeric OIDs, bare names (scalars get .0 on read
// operations) and symbolic instance names such as sysDescr.0.
func TestResolveInput(t *testing.T) {
	srv := newTestServer(t)
	cases := []struct {
		in     string
		append bool
		want   string
	}{
		{"1.3.6.1.2.1.1.1.0", true, "1.3.6.1.2.1.1.1.0"},
		{"sysDescr", true, "1.3.6.1.2.1.1.1.0"},
		{"sysDescr", false, "1.3.6.1.2.1.1.1"},
		{"sysDescr.0", true, "1.3.6.1.2.1.1.1.0"},
		{"ifDescr.10101", true, "1.3.6.1.2.1.2.2.1.2.10101"},
		{"ifDescr.1.2", false, "1.3.6.1.2.1.2.2.1.2.1.2"},
		{"unknownName.5", false, "unknownName.5"},
	}
	for _, tc := range cases {
		if got := srv.resolveInput(tc.in, tc.append); got != tc.want {
			t.Errorf("resolveInput(%q, %v) = %q, want %q", tc.in, tc.append, got, tc.want)
		}
	}
}
