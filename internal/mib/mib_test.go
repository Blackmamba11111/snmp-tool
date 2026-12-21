package mib

import "testing"

func loadTestStore(t *testing.T) *Store {
	t.Helper()
	s := NewStore()
	s.LoadBuiltin()
	return s
}

func TestBuiltinOIDs(t *testing.T) {
	s := loadTestStore(t)
	cases := map[string]string{
		"org":                   "1.3",
		"dod":                   "1.3.6",
		"internet":              "1.3.6.1",
		"mgmt":                  "1.3.6.1.2",
		"mib-2":                 "1.3.6.1.2.1",
		"enterprises":           "1.3.6.1.4.1",
		"snmpModules":           "1.3.6.1.6.3",
		"system":                "1.3.6.1.2.1.1",
		"sysDescr":              "1.3.6.1.2.1.1.1",
		"sysObjectID":           "1.3.6.1.2.1.1.2",
		"sysUpTime":             "1.3.6.1.2.1.1.3",
		"sysServices":           "1.3.6.1.2.1.1.7",
		"sysORIndex":            "1.3.6.1.2.1.1.9.1.1",
		"sysORUpTime":           "1.3.6.1.2.1.1.9.1.4",
		"ifNumber":              "1.3.6.1.2.1.2.1",
		"ifTable":               "1.3.6.1.2.1.2.2",
		"ifEntry":               "1.3.6.1.2.1.2.2.1",
		"ifDescr":               "1.3.6.1.2.1.2.2.1.2",
		"ifOperStatus":          "1.3.6.1.2.1.2.2.1.8",
		"ifSpecific":            "1.3.6.1.2.1.2.2.1.22",
		"ifXTable":              "1.3.6.1.2.1.31.1.1",
		"ifName":                "1.3.6.1.2.1.31.1.1.1.1",
		"ifHCInOctets":          "1.3.6.1.2.1.31.1.1.1.6",
		"ifAlias":               "1.3.6.1.2.1.31.1.1.1.18",
		"snmpMIB":               "1.3.6.1.6.3.1",
		"snmpMIBObjects":        "1.3.6.1.6.3.1.1",
		"snmpTrapOID":           "1.3.6.1.6.3.1.1.4.1",
		"coldStart":             "1.3.6.1.6.3.1.1.5.1",
		"linkUp":                "1.3.6.1.6.3.1.1.5.4",
		"authenticationFailure": "1.3.6.1.6.3.1.1.5.5",
		"snmpEnableAuthenTraps": "1.3.6.1.2.1.11.30",
	}
	for name, want := range cases {
		got, ok := s.LookupName(name)
		if !ok {
			t.Errorf("%s: not found", name)
			continue
		}
		if got != want {
			t.Errorf("%s: got %s want %s", name, got, want)
		}
	}
}

func TestResolveInstance(t *testing.T) {
	s := loadTestStore(t)
	label, n, sfx := s.Resolve("1.3.6.1.2.1.1.1.0")
	if label != "sysDescr.0" {
		t.Errorf("label = %q", label)
	}
	if n == nil || n.Name != "sysDescr" {
		t.Errorf("node = %+v", n)
	}
	if sfx != "0" {
		t.Errorf("suffix = %q", sfx)
	}
}

func TestKinds(t *testing.T) {
	s := loadTestStore(t)
	for oid, want := range map[string]string{
		"1.3.6.1.2.1.2.2":     "table",
		"1.3.6.1.2.1.2.2.1":   "entry",
		"1.3.6.1.2.1.2.2.1.2": "column",
		"1.3.6.1.2.1.1.1":     "scalar",
		"1.3.6.1.6.3.1.1.5.1": "notification",
		"1.3.6.1.2.1":         "node",
	} {
		n := s.Get(oid)
		if n == nil {
			t.Errorf("%s missing", oid)
			continue
		}
		if n.Kind != want {
			t.Errorf("%s kind = %q want %q", oid, n.Kind, want)
		}
	}
}

func TestSyntaxAndIndex(t *testing.T) {
	s := loadTestStore(t)
	n := s.Get("1.3.6.1.2.1.2.2.1.8")
	if n == nil || n.Syntax == "" {
		t.Fatalf("ifOperStatus syntax missing: %+v", n)
	}
	if n.BaseType != "INTEGER" {
		t.Errorf("baseType = %q", n.BaseType)
	}
	e := s.Get("1.3.6.1.2.1.2.2.1")
	if len(e.Index) != 1 || e.Index[0] != "ifIndex" {
		t.Errorf("index = %v", e.Index)
	}
	if n.Access != "read-only" {
		t.Errorf("access = %q", n.Access)
	}
}

func TestCustomModule(t *testing.T) {
	src := `
TEST-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;

testMIB MODULE-IDENTITY
    LAST-UPDATED "202401010000Z"
    ORGANIZATION "Test"
    DESCRIPTION  "Test module."
    ::= { enterprises 99999 }

testObjects OBJECT IDENTIFIER ::= { testMIB 1 }

testValue OBJECT-TYPE
    SYNTAX      INTEGER { off(0), on(1) }
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A test scalar."
    ::= { testObjects 1 }
END
`
	s := loadTestStore(t)
	infos := s.AddModule(src, false)
	if len(infos) != 1 || infos[0].Name != "TEST-MIB" {
		t.Fatalf("modules = %+v", infos)
	}
	got, ok := s.LookupName("testValue")
	if !ok || got != "1.3.6.1.4.1.99999.1.1" {
		t.Fatalf("testValue = %q ok=%v", got, ok)
	}
	n := s.Get(got)
	if n == nil || n.Desc != "A test scalar." {
		t.Fatalf("node = %+v", n)
	}
}

func TestForwardReference(t *testing.T) {
	src := `
FWD-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
fwdMIB OBJECT IDENTIFIER ::= { enterprises 88888 }
childA OBJECT IDENTIFIER ::= { laterParent 1 }
laterParent OBJECT IDENTIFIER ::= { fwdMIB 2 }
END
`
	s := loadTestStore(t)
	s.AddModule(src, false)
	got, ok := s.LookupName("childA")
	if !ok || got != "1.3.6.1.4.1.88888.2.1" {
		t.Fatalf("childA = %q ok=%v", got, ok)
	}
}

func TestOutOfOrderImport(t *testing.T) {
	child := `
CHILD-MIB DEFINITIONS ::= BEGIN
IMPORTS parentRoot FROM PARENT-MIB;
childLeaf OBJECT IDENTIFIER ::= { parentRoot 7 }
END
`
	parent := `
PARENT-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
parentRoot OBJECT IDENTIFIER ::= { enterprises 77777 }
END
`
	s := loadTestStore(t)
	s.AddModule(child, false)
	s.AddModule(parent, false)
	got, ok := s.LookupName("childLeaf")
	if !ok || got != "1.3.6.1.4.1.77777.7" {
		t.Fatalf("childLeaf = %q ok=%v", got, ok)
	}
}

// TestModuleForest checks that a module can be browsed on its own: roots are
// module nodes whose nearest same-module ancestor does not exist, and the
// traversal covers every node declared by the module.
func TestModuleForest(t *testing.T) {
	s := loadTestStore(t)
	roots, kids := s.ModuleForest("IF-MIB")
	if len(roots) == 0 {
		t.Fatal("IF-MIB has no forest roots")
	}
	rootOIDs := map[string]bool{}
	for _, r := range roots {
		rootOIDs[r.OID] = true
		if r.Module != "IF-MIB" {
			t.Fatalf("foreign root %s (%s)", r.OID, r.Module)
		}
	}
	// ifMIB ::= { mib-2 31 }, interfaces ::= { mib-2 2 }; their SNMPv2-SMI
	// ancestors must be skipped rather than shown as module roots.
	for _, want := range []string{"1.3.6.1.2.1.31", "1.3.6.1.2.1.2"} {
		if !rootOIDs[want] {
			t.Fatalf("missing module root %s, got %v", want, rootOIDs)
		}
	}
	if len(kids["1.3.6.1.2.1.31"]) == 0 {
		t.Fatal("ifMIB should own children in the module forest")
	}
	// Walk the forest and compare with the flat module inventory.
	seen := map[string]bool{}
	var walk func(list []*Node)
	walk = func(list []*Node) {
		for _, n := range list {
			if seen[n.OID] {
				t.Fatalf("node %s appears twice in forest", n.OID)
			}
			seen[n.OID] = true
			if n.Module != "IF-MIB" {
				t.Fatalf("forest leaked %s from %s", n.OID, n.Module)
			}
			walk(kids[n.OID])
		}
	}
	walk(roots)
	all := s.ModuleNodes("IF-MIB")
	if len(all) == 0 {
		t.Fatal("ModuleNodes returned nothing")
	}
	if len(seen) != len(all) {
		t.Fatalf("forest covers %d nodes, inventory has %d", len(seen), len(all))
	}
	for _, n := range all {
		if !seen[n.OID] {
			t.Fatalf("forest missed %s (%s)", n.OID, n.Name)
		}
		if n.Module != "IF-MIB" {
			t.Fatalf("inventory leaked %s from %s", n.OID, n.Module)
		}
	}
}

// TestModuleForestCustom checks vendor modules and case-insensitive lookup,
// plus search restricted to a module.
func TestModuleForestCustom(t *testing.T) {
	src := `
VENDOR-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;

vendorRoot OBJECT IDENTIFIER ::= { enterprises 99002 }
vendorChild OBJECT-TYPE
    SYNTAX      INTEGER
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Child scalar."
    ::= { vendorRoot 1 }
vendorSub OBJECT IDENTIFIER ::= { vendorRoot 2 }
vendorLeaf OBJECT-TYPE
    SYNTAX      OCTET STRING
    MAX-ACCESS  read-write
    STATUS      current
    DESCRIPTION "Leaf scalar."
    ::= { vendorSub 1 }
END
`
	s := loadTestStore(t)
	s.AddModule(src, false)
	roots, kids := s.ModuleForest("vendor-mib")
	if len(roots) != 1 || roots[0].OID != "1.3.6.1.4.1.99002" {
		t.Fatalf("roots = %+v", roots)
	}
	if len(kids["1.3.6.1.4.1.99002"]) != 2 {
		t.Fatalf("root children = %+v", kids["1.3.6.1.4.1.99002"])
	}
	if len(kids["1.3.6.1.4.1.99002.2"]) != 1 || kids["1.3.6.1.4.1.99002.2"][0].Name != "vendorLeaf" {
		t.Fatalf("sub children = %+v", kids["1.3.6.1.4.1.99002.2"])
	}
	if got := len(s.ModuleNodes("VENDOR-MIB")); got != 4 {
		t.Fatalf("inventory count = %d, want 4", got)
	}

	// SearchIn keeps hits inside the requested module.
	hits := s.SearchIn("vendor", "VENDOR-MIB", 50)
	if len(hits) == 0 {
		t.Fatal("SearchIn found nothing in VENDOR-MIB")
	}
	for _, n := range hits {
		if n.Module != "VENDOR-MIB" {
			t.Fatalf("SearchIn leaked %s from %s", n.OID, n.Module)
		}
	}
	if leak := s.SearchIn("sysDescr", "VENDOR-MIB", 50); len(leak) != 0 {
		t.Fatalf("SearchIn module filter ignored: %+v", leak)
	}
}
