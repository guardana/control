package recovery_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/guardana/control/internal/policy/strictjson"
	"github.com/guardana/control/internal/recovery"
)

// TestAnotherMajorIsNamedWhateverItHolds: another major may add, drop and
// retype members, and name a kind or an authority this build does not know.
// Its version is still what the refusal names.
func TestAnotherMajorIsNamedWhateverItHolds(t *testing.T) {
	for _, raw := range []string{
		manifestWith("1.0", goodEntry),
		strings.Replace(manifestWith("1.0", goodEntry), `"kind"`, `"added":{"in":1},"kind"`, 1),
		`{"added":1,"schema_version":"1.0"}`,
		`{"schema_version":"1.0","kind":7,"entries":{}}`,
		strings.Replace(manifestWith("1.0", goodEntry), `"state-backup"`, `"plane-backup"`, 1),
		strings.Replace(manifestWith("1.0", goodEntry), `"authority":"directory"`, `"authority":"quorum"`, 1),
	} {
		_, err := recovery.ParseManifest([]byte(raw))
		if !errors.Is(err, recovery.ErrVersion) || errors.Is(err, recovery.ErrManifest) || !strings.HasSuffix(err.Error(), `: "1.0", this build reads 0.x`) {
			t.Errorf("%s = %v, want ErrVersion naming 1.0", raw, err)
		}
	}
}

// TestOnlyAnotherMajorIsRefusedBeforeItsMembers: a member the format does not
// have is refused as one in every manifest that names no other major, and a
// manifest that names its version twice, or as no string, names none.
func TestOnlyAnotherMajorIsRefusedBeforeItsMembers(t *testing.T) {
	added := func(version string) string { return `{"added":1,` + manifestWith(version, goodEntry)[1:] }
	replaced := func(raw, version string) string {
		return strings.Replace(raw, `"schema_version":"0.1"`, version, 1)
	}
	const unknown = `recovery: the manifest is malformed: strictjson: a member the format does not have: "added"`
	good := manifestWith("0.1", goodEntry)
	for _, c := range []struct {
		name, raw string
		want      error
		text      string
	}{
		{"an unknown member at 0.1", added("0.1"), recovery.ErrManifest, unknown},
		{"an unknown member at 0.2", added("0.2"), recovery.ErrManifest, unknown},
		{"an unknown member at a later minor", added("0.9"), recovery.ErrManifest, unknown},
		{"an unknown member beside no version", added("one"), recovery.ErrManifest, unknown},
		{"an unknown member beside a major alone", added("1"), recovery.ErrManifest, unknown},
		{"an unknown member beside a leading zero", added("01.0"), recovery.ErrManifest, unknown},
		{"a version of no such form", manifestWith("one", goodEntry), recovery.ErrVersion, `"one"`},
		{"no version", strings.Replace(good, `"schema_version":"0.1",`, "", 1), recovery.ErrManifest, strictjson.ErrMissing.Error() + ": schema_version"},
		{"a version as a number", replaced(good, `"schema_version":1.0`), recovery.ErrManifest, "schema_version is not a string"},
		{"a version null", replaced(good, `"schema_version":null`), recovery.ErrManifest, "schema_version is not a string"},
		{"two versions, the last another major", replaced(good, `"schema_version":"0.1","schema_version":"1.0"`), recovery.ErrManifest, strictjson.ErrRepeated.Error()},
		{"two versions of another major", replaced(good, `"schema_version":"1.0","schema_version":"1.0"`), recovery.ErrManifest, strictjson.ErrRepeated.Error()},
	} {
		_, err := recovery.ParseManifest([]byte(c.raw))
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s = %v, want %v holding %q", c.name, err, c.want, c.text)
		}
	}
}

// TestTheManifestBoundIsJudgedBeforeTheVersion: one byte past 4 MiB is
// refused for its size even where the manifest names another major, which at
// the bound is refused for its version.
func TestTheManifestBoundIsJudgedBeforeTheVersion(t *testing.T) {
	raw := manifestWith("1.0", goodEntry)
	at := raw + strings.Repeat(" ", 4<<20-len(raw))
	if _, err := recovery.ParseManifest([]byte(at)); !errors.Is(err, recovery.ErrVersion) {
		t.Errorf("at the bound: %v, want ErrVersion", err)
	}
	if _, err := recovery.ParseManifest([]byte(at + " ")); !errors.Is(err, recovery.ErrManifest) || !strings.Contains(err.Error(), "4194305 bytes") {
		t.Errorf("past the bound: %v, want ErrManifest naming the size", err)
	}
}

// TestAnUnknownMemberIsNamed: the refusal names the first unknown member in
// the order of their names, in the manifest and in an entry, cut and escaped.
func TestAnUnknownMemberIsNamed(t *testing.T) {
	head := func(members string) string { return "{" + members + "," + manifestWith("0.9", goodEntry)[1:] }
	for raw, want := range map[string]string{
		head(`"zone":1,"added":2`):                        `: "added"`,
		head(`"Kind":"state-backup"`):                     `: "Kind"`,
		head(`"a\u001b[2J":1`):                            `: "a\x1b[2J"`,
		head(`"` + strings.Repeat("a", 1<<20) + `":1`):    `: "` + strings.Repeat("a", 80) + `..."`,
		manifestWith("0.9", `{"mode":420,`+goodEntry[1:]): `entry 0: recovery: the manifest is malformed: strictjson: a member the format does not have: "mode"`,
	} {
		_, err := recovery.ParseManifest([]byte(raw))
		if !errors.Is(err, recovery.ErrManifest) || !errors.Is(err, strictjson.ErrUnknown) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%.60s = %.300v, want ErrManifest ending in %q", raw, err, want)
		}
	}
}

// TestALongVersionIsQuotedShort: a minor may have any number of leading zeros,
// so another major is cut as text that is no version is.
func TestALongVersionIsQuotedShort(t *testing.T) {
	for _, c := range []struct{ name, raw, quoted string }{
		{"another major", `{"added":1,` + manifestWith("1."+strings.Repeat("0", 1<<20), goodEntry)[1:], `"1.` + strings.Repeat("0", 78) + `...", this`},
		{"no version", manifestWith(strings.Repeat("9", 1<<20)+".0", goodEntry), `"` + strings.Repeat("9", 80) + `...", this`},
	} {
		_, err := recovery.ParseManifest([]byte(c.raw))
		if !errors.Is(err, recovery.ErrVersion) || !strings.Contains(err.Error(), c.quoted) {
			t.Errorf("%s of 1 MiB: %.300v, want ErrVersion quoting %s", c.name, err, c.quoted)
		}
	}
}
