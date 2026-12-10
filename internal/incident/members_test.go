package incident

import (
	"reflect"
	"strings"
	"testing"
)

// TestEveryMemberIsALowerName: the reader refuses any member name lowerName
// does not accept, so every name the types it decodes spell must pass it, and
// names a decoder would match to a field ignoring case must not.
func TestEveryMemberIsALowerName(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(rt reflect.Type) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for f := range rt.Fields() {
			if !f.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" || !lowerName(name) {
				t.Errorf("%s.%s is spelled %q, which the reader refuses", rt.Name(), f.Name, name)
			}
			walk(f.Type)
		}
	}
	// A Package is no JSON object; each of its lists holds one record type.
	for f := range reflect.TypeFor[Package]().Fields() {
		walk(f.Type)
	}
	walk(reflect.TypeFor[Trailer]())
	walk(reflect.TypeFor[presetDoc]())
	if len(seen) < 10 {
		t.Fatalf("walked %d types; the walk reached too little to judge", len(seen))
	}
	for _, name := range []string{"Verdict", "VERDICT", "Kind", "ſcope", "", "rule-id", "a b"} {
		if lowerName(name) {
			t.Errorf("lowerName(%q) = true", name)
		}
	}
}
