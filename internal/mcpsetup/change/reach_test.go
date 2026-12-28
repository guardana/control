package change_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestAnEntryThatMayReachThePlaneIsRefused: a client's URL parser reads each
// of these as the plane's address, or as one that may be, in an entry that is
// not the plan's and in the plan's own.
func TestAnEntryThatMayReachThePlaneIsRefused(t *testing.T) {
	const told = "so it could not be told"
	for address, may := range map[string]bool{
		"http://127.1:8080/mcp":                    true,
		"http://127.0.1:8080/mcp":                  true,
		"http://2130706433:8080/mcp":               true,
		"http://0x7f.1:8080/mcp":                   true,
		"http://0x7f000001:8080/mcp":               true,
		"http://0X7F.0.0.0x1:8080/mcp":             true,
		"http://0177.0.0.1:8080/mcp":               true,
		"http://017700000001:8080/mcp":             true,
		"http://127.0.0.01:8080/mcp":               true,
		"http://0127.0.0.1:8080/mcp":               true,
		"http://127.0.0.1.:8080/mcp":               true,
		"http://0.0.0.0:8080/mcp":                  true,
		"http://0:8080/mcp":                        true,
		"http://[::]:8080/mcp":                     true,
		"http://%6cocalhost:8080/mcp":              true,
		"http://foo.%6cocalhost:8080/mcp":          true,
		"http:foo.localhost:8080/mcp":              true,
		"http://127.0.0.1:73616/mcp":               true,
		"http://127.0.0.1:+8080/mcp":               true,
		"http://%31%32%37.0.0.1:8080/mcp":          true,
		"http://\uff11\uff12\uff17.0.0.1:8080/mcp": true,
		"http://127\u30020\u30020\u30021:8080/mcp": true,
		"http:127.0.0.1:8080/mcp":                  true,
		"http:/127.0.0.1:8080/mcp":                 true,
		"http:///127.0.0.1:8080/mcp":               true,
		`http:\\127.0.0.1:8080/mcp`:                true,
		`http://127.0.0.1:8080\x`:                  true,
		`http://127.0.0.1:8080\@h.example/`:        true,
		" http://127.0.0.1:8080/mcp":               true,
		"\thttp://127.0.0.1:8080/mcp":              true,
		"http://127.0.0.1:8080 ":                   true,
		"\x01http://127.0.0.1:8080/mcp\n":          true,
		"ht\ntp://127.0.0.1:8080/mcp":              true,
		"http://127.0.\t0.1:8080/mcp":              true,
		"http://127.0.0.1:${P:-8080}/mcp":          true,
		"http://${H:-127.0.0.1}:8080/mcp":          true,
		"http://${H}/mcp":                          true,
		"http://h.example:${P}/mcp":                true,
		"${B:-http://127.0.0.1:8080}/mcp":          true,
		"${S}://127.0.0.1:8080/mcp":                true,
		"http://u:p@127.1:8080/mcp":                true,

		"https://example.com":                    false,
		"http://127.0.0.2.example.com:8080":      false,
		"http://example.com:8080/mcp":            false,
		"http:example.com:8080":                  false,
		" http://example.com:8080/mcp":           false,
		"http://127.0.0.1.example.com:8080":      false,
		"http://localhost.example.com:8080":      false,
		"http://0x7f.example:8080":               false,
		"http://127.1:8081/mcp":                  false,
		"http://127.1/mcp":                       false,
		"http://10.1:8080/mcp":                   false,
		"http://192.0.2.7:8080/mcp":              false,
		"https://127.1:8080/mcp":                 false,
		"https://${H}:8080/mcp":                  false,
		"http://example.com:8080/${H}?h=${B}":    false,
		"http://example.com:8080/http://127.1":   false,
		"http://127.1:8080@example.com:8080/mcp": false,
	} {
		t.Run(address, func(t *testing.T) {
			spelled, err := json.Marshal(address)
			if err != nil {
				t.Fatal(err)
			}
			entry := `{"type":"http","url":` + string(spelled) + `}`
			for which, body := range map[string]string{
				"another entry":   `{"mcpServers":{"files":` + filesEntry + `,"b":` + entry + `}}`,
				"the plan's own":  `{"mcpServers":{"files":` + entry + `}}`,
				"one with a path": `{"mcpServers":{"files":` + filesEntry + `,"b":` + strings.Replace(entry, "mcp", marker+"?k="+marker, 1) + `}}`,
			} {
				o := newSetup(t, body).options(t, plane(t))
				o.AnotherServer = true
				p, err := change.Build(o)
				if !may {
					if err != nil || !p.Applicable {
						t.Errorf("%s: applicable %t with %v", which, p.Applicable, err)
					}
					continue
				}
				if err == nil || !strings.Contains(err.Error(), told) || !reflect.DeepEqual(p, change.Plan{}) {
					t.Errorf("%s: applicable %t with %v, want it refused", which, p.Applicable, err)
					continue
				}
				if errors.Is(err, change.ErrRouted) || errors.Is(err, change.ErrRoutedTwice) {
					t.Errorf("%s: %v says more than is known", which, err)
				}
				refuseMarker(t, err.Error())
			}
		})
	}
}

// TestANameUnderLocalhostIsThisMachine on
// the plane's port, and no other name is.
func TestANameUnderLocalhostIsThisMachine(t *testing.T) {
	for _, listener := range []string{"127.0.0.1:8080", "[::1]:8080"} {
		for address, want := range map[string]error{
			"http://localhost:8080/mcp":              change.ErrRoutedTwice,
			"http://localhost.:8080/mcp":             change.ErrRoutedTwice,
			"http://LOCALHOST.:8080/mcp":             change.ErrRoutedTwice,
			"http://foo.localhost:8080/mcp":          change.ErrRoutedTwice,
			"http://FOO.LocalHost.:8080/mcp":         change.ErrRoutedTwice,
			"http://a.b.localhost:8080/mcp":          change.ErrRoutedTwice,
			"http:FOO.LocalHost.:8080/mcp":           change.ErrMayBeRoutedTwice,
			"http://foo.localhost:8081/mcp":          nil,
			"http://FOO.LocalHost.:8081/mcp":         nil,
			"http://localhost.:8081/mcp":             nil,
			"http://localhost./mcp":                  nil,
			"http://notlocalhost:8080/mcp":           nil,
			"http://localhost.example:8080/mcp":      nil,
			"http://foo.notlocalhost:8080/mcp":       nil,
			"http://foo.localhost.example.:8080/mcp": nil,
		} {
			t.Run(listener+" "+address, func(t *testing.T) {
				_, err := change.Build(besideFiles(t, listener, address))
				if !errors.Is(err, want) {
					t.Errorf("%v, want %v", err, want)
				}
			})
		}
	}
}

// besideFiles is what a plan is made from of a file with another entry for the
// address, and a plane that listens there.
func besideFiles(t *testing.T, listener, address string) change.Options {
	t.Helper()
	spelled, err := json.Marshal(address)
	if err != nil {
		t.Fatal(err)
	}
	s := newSetup(t, `{"mcpServers":{"files":`+filesEntry+`,"other":{"type":"http","url":`+string(spelled)+`}}}`)
	return s.options(t, plane(t, "address: 127.0.0.1:8080", `address: "`+listener+`"`))
}

// TestAZoneDoesNotSetALoopbackAddressApart: a client's parser refuses a zone
// or drops it.
func TestAZoneDoesNotSetALoopbackAddressApart(t *testing.T) {
	for address, want := range map[string]error{
		"http://[::1%25lo0]:8080/mcp": change.ErrMayBeRoutedTwice,
		"http://[::1%25lo0]:8081/mcp": nil,
		"http://[::2%25lo0]:8080/mcp": nil,
	} {
		if _, err := change.Build(besideFiles(t, "[::1]:8080", address)); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", address, err, want)
		}
	}
}

// TestAnEntryThatCouldNotBeToldIsNamed by its key, and by nothing of its URL.
func TestAnEntryThatCouldNotBeToldIsNamed(t *testing.T) {
	const known = `"files":` + filesEntry
	unread := func(rest string) string {
		return `{"type":"http","url":"${API_BASE_URL:-https://` + marker + `.example.com}` + rest + `"}`
	}
	for name, c := range map[string]struct {
		file, want string
		is         error
	}{
		"another entry":           {`{"mcpServers":{` + known + `,"fine":{"url":"https://h.example"},"other":` + unread("/mcp") + `}}`, "; the entry is other", change.ErrMayBeRoutedTwice},
		"the first of two":        {`{"mcpServers":{"second":` + unread("") + `,` + known + `,"other":` + unread("/mcp") + `}}`, "; the entry is second", change.ErrMayBeRoutedTwice},
		"a host and more in it":   {`{"mcpServers":{` + known + `,"other":{"url":"http://${` + marker + `}@h.example:${P}/"}}}`, "; the entry is other", change.ErrMayBeRoutedTwice},
		"the plan's own":          {`{"mcpServers":{"files":` + unread("/mcp") + `}}`, "; the entry is files", change.ErrMayBeRouted},
		"a name that is withheld": {`{"mcpServers":{` + known + `,"key=` + marker + `":` + unread("/mcp") + `}}`, "; the entry is one whose name is withheld", change.ErrMayBeRoutedTwice},
		"an entry that is none":   {`{"mcpServers":{` + known + `,"other":{"command":7,"url":"http://${H}/"}}}`, "; the entry is other", change.ErrMayBeRoutedTwice},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := change.Build(newSetup(t, c.file).options(t, plane(t)))
			if !errors.Is(err, c.is) || !strings.HasSuffix(err.Error(), c.want) {
				t.Fatalf("%v, want %q", err, c.want)
			}
			refuseMarker(t, err.Error())
		})
	}
}
