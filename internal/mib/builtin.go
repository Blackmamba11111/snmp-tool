package mib

import (
	"embed"
	"sort"
	"strings"
)

//go:embed builtin/*.mib
var builtinFS embed.FS

// builtinOrder fixes load order so that dependencies resolve on first pass.
var builtinOrder = []string{
	"builtin/SNMPv2-SMI.mib",
	"builtin/SNMPv2-TC.mib",
	"builtin/SNMPv2-MIB.mib",
	"builtin/IF-MIB.mib",
}

// BuiltinNames lists the module files shipped with the tool.
func BuiltinNames() []string {
	out := make([]string, 0, len(builtinOrder))
	for _, p := range builtinOrder {
		base := strings.TrimPrefix(p, "builtin/")
		out = append(out, strings.TrimSuffix(base, ".mib"))
	}
	return out
}

// LoadBuiltin merges the bundled standard modules into the store.
func (s *Store) LoadBuiltin() {
	for _, p := range builtinOrder {
		b, err := builtinFS.ReadFile(p)
		if err != nil {
			continue
		}
		s.AddModule(string(b), true)
	}
}

// BuiltinSource returns the raw text of a bundled module, if present.
func BuiltinSource(name string) (string, bool) {
	name = strings.TrimSuffix(name, ".mib")
	for _, p := range builtinOrder {
		if strings.TrimSuffix(strings.TrimPrefix(p, "builtin/"), ".mib") == name {
			b, err := builtinFS.ReadFile(p)
			if err != nil {
				return "", false
			}
			return string(b), true
		}
	}
	return "", false
}

// SortedModuleNames keeps deterministic output for diagnostics.
func (s *Store) SortedModuleNames() []string {
	mods := s.Modules()
	names := make([]string, 0, len(mods))
	for _, m := range mods {
		names = append(names, m.Name)
	}
	sort.Strings(names)
	return names
}
