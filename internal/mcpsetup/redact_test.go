package mcpsetup_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/mcpsetup"
)

// marker stands for a credential wherever a file may hold one.
const marker = "MARKER"

// refuseMarker fails when any of the texts holds the marker, in any case.
func refuseMarker(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(strings.ToLower(s), strings.ToLower(marker)) {
			t.Errorf("printed the marker: %s", s)
		}
	}
}

func TestNoCredentialIsPrinted(t *testing.T) {
	type entry = mcpsetup.Redacted
	const stdio, http = mcpsetup.TransportStdio, mcpsetup.TransportHTTP
	startOfBody := "MC4CAQAwBQYDK2VwBCIEI" + "AAAA"
	if !keytext.Holds(startOfBody) {
		t.Fatal("the key text here is none")
	}
	for name, c := range map[string]struct {
		server, raw string
		want        entry
		text        string
	}{
		"an argument": {"files", `{"command":"npx","args":["-y","--token=MARKER"]}`,
			entry{Name: "files", Transport: stdio, Command: "npx", Arguments: 2}, "files: stdio, command npx, 2 arguments"},
		"a variable's value": {"files", `{"type":"stdio","command":"/opt/node@20/bin/node","env":{"API_KEY":"MARKER","PORT":8080}}`,
			entry{Name: "files", Transport: stdio, Command: "node", Variables: []string{"API_KEY", "PORT"}},
			"files: stdio, command node, 0 arguments, variables API_KEY PORT"},
		"a variable's name": {"files", `{"command":"x","env":{"API_KEY=MARKER":"","MARKER KEY":"","OK":"","9MARKER":"","":""}}`,
			entry{Name: "files", Transport: stdio, Command: "x", Variables: []string{"OK"}, NamesWithheld: 4},
			"files: stdio, command x, 0 arguments, variables OK, 4 names withheld"},
		"a header's value": {"web", `{"type":"http","url":"https://h.example/mcp","headers":{"Authorization":"Bearer MARKER"}}`,
			entry{Name: "web", Transport: http, Endpoint: "https://h.example", Headers: []string{"Authorization"}},
			"web: http, endpoint https://h.example, headers Authorization"},
		"a header's name": {"web", `{"type":"http","url":"https://h.example","headers":{"X-Key: MARKER":"","X-Key":""}}`,
			entry{Name: "web", Transport: http, Endpoint: "https://h.example", Headers: []string{"X-Key"}, NamesWithheld: 1},
			"web: http, endpoint https://h.example, headers X-Key, 1 name withheld"},
		"every other part of a URL": {"web", `{"type":"sse","url":"https://MARKER:MARKER@h.example:8443/MARKER?key=MARKER#MARKER"}`,
			entry{Name: "web", Transport: mcpsetup.TransportSSE, Endpoint: "https://h.example:8443"},
			"web: sse, endpoint https://h.example:8443"},
		"an IPv6 host": {"web", `{"type":"http","url":"http://[::1]:80/MARKER"}`,
			entry{Name: "web", Transport: http, Endpoint: "http://[::1]:80"}, "web: http, endpoint http://[::1]:80"},
		"a URL with no host": {"web", `{"type":"http","url":"https:MARKER"}`,
			entry{Name: "web", Transport: http, EndpointWithheld: true}, "web: http, endpoint withheld"},
		"a URL with an odd host": {"web", `{"type":"http","url":"https://h.example%20MARKER/"}`,
			entry{Name: "web", Transport: http, EndpointWithheld: true}, "web: http, endpoint withheld"},
		"a URL of another scheme": {"web", `{"type":"http","url":"MARKER://h.example/"}`,
			entry{Name: "web", Transport: http, EndpointWithheld: true}, "web: http, endpoint withheld"},
		"a URL that does not parse": {"web", `{"type":"http","url":"https://h.example/%zzMARKER"}`,
			entry{Name: "web", Transport: http, EndpointWithheld: true}, "web: http, endpoint withheld"},
		"a command with spaces": {"files", `{"command":"npx server --token MARKER"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a command whose last word is a path": {"files", `{"command":"sh -c /run/MARKER"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a command that sets a variable": {"files", `{"command":"KEY=/run/MARKER"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a command that is a URL": {"files", `{"command":"https://h.example/MARKER"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a command in a directory": {"files", `{"command":"C:\\MARKER\\npx.cmd"}`,
			entry{Name: "files", Transport: stdio, Command: "npx.cmd"}, "files: stdio, command npx.cmd, 0 arguments"},
		"a command of 65 bytes": {"files", `{"command":"` + strings.Repeat("x", 65) + `"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a command of 64 bytes": {"files", `{"command":"` + strings.Repeat("x", 64) + `"}`,
			entry{Name: "files", Transport: stdio, Command: strings.Repeat("x", 64)}, "files: stdio, command " + strings.Repeat("x", 64) + ", 0 arguments"},
		"a type": {"files", `{"type":"MARKER","command":"x"}`,
			entry{Name: "files", Transport: mcpsetup.TransportUnknown, Command: "x"}, "files: unknown, command x, 0 arguments"},
		"a member nobody knows": {"files", `{"command":"x","MARKER":"MARKER","Args":["MARKER"]}`,
			entry{Name: "files", Transport: stdio, Command: "x", OtherMembers: 2}, "files: stdio, command x, 0 arguments, 2 other members"},
		"a server's name": {"key=MARKER", `{"command":"x"}`,
			entry{Transport: stdio, Command: "x", NamesWithheld: 1}, "(name withheld): stdio, command x, 0 arguments, 1 name withheld"},
		"a server's name with an escape": {"a\x1b[2JMARKER", `{"command":"x"}`,
			entry{Transport: stdio, Command: "x", NamesWithheld: 1}, "(name withheld): stdio, command x, 0 arguments, 1 name withheld"},
		"a server's name that is key text": {startOfBody, `{"command":"x"}`,
			entry{Transport: stdio, Command: "x", NamesWithheld: 1}, "(name withheld): stdio, command x, 0 arguments, 1 name withheld"},
		"names of 128 and 129 bytes": {"files", `{"command":"x","env":{"` + strings.Repeat("V", 128) + `":"","` + strings.Repeat("W", 129) + `":""}}`,
			entry{Name: "files", Transport: stdio, Command: "x", Variables: []string{strings.Repeat("V", 128)}, NamesWithheld: 1},
			"files: stdio, command x, 0 arguments, variables " + strings.Repeat("V", 128) + ", 1 name withheld"},
		"a server's name that ends in a space": {"files ", `{"command":"x"}`,
			entry{Transport: stdio, Command: "x", NamesWithheld: 1}, "(name withheld): stdio, command x, 0 arguments, 1 name withheld"},
		"a command whose last element is an address": {"files", `{"command":"/run/MARKER@h"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
		"a host that is key text": {"web", `{"type":"http","url":"https://` + startOfBody + `/"}`,
			entry{Name: "web", Transport: http, EndpointWithheld: true}, "web: http, endpoint withheld"},
		"a command that is key text": {"files", `{"command":"` + startOfBody + `"}`,
			entry{Name: "files", Transport: stdio, CommandWithheld: true}, "files: stdio, command withheld, 0 arguments"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := mcpsetup.Redact(mcpsetup.Server{Name: c.server, Value: []byte(c.raw)})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
			if got.String() != c.text {
				t.Errorf("printed %q\nwant    %q", got, c.text)
			}
			asJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			refuseMarker(t, got.String(), fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got), string(asJSON))
		})
	}
}

// The transport is what the entry states, never a guess: an address with no
// type is one some clients skip.
func TestATransportIsStatedNotGuessed(t *testing.T) {
	for raw, want := range map[string]mcpsetup.Transport{
		`{"command":"x"}`:                          mcpsetup.TransportStdio,
		`{"type":"stdio","command":"x"}`:           mcpsetup.TransportStdio,
		`{"type":"http","url":"u"}`:                mcpsetup.TransportHTTP,
		`{"type":"streamable-http","url":"u"}`:     mcpsetup.TransportStreamable,
		`{"type":"sse","url":"u"}`:                 mcpsetup.TransportSSE,
		`{"url":"u"}`:                              mcpsetup.TransportUnstated,
		`{}`:                                       mcpsetup.TransportUnknown,
		`{"command":"x","url":"u"}`:                mcpsetup.TransportUnknown,
		`{"type":"http","command":"x"}`:            mcpsetup.TransportUnknown,
		`{"type":"stdio","url":"u"}`:               mcpsetup.TransportUnknown,
		`{"type":"http","command":"x","url":"u"}`:  mcpsetup.TransportUnknown,
		`{"type":"HTTP","url":"u"}`:                mcpsetup.TransportUnknown,
		`{"type":"","command":"x"}`:                mcpsetup.TransportUnknown,
		`{"type":"stdio","command":"x","url":"u"}`: mcpsetup.TransportUnknown,
	} {
		got, err := mcpsetup.Redact(mcpsetup.Server{Name: "s", Value: []byte(raw)})
		if err != nil || got.Transport != want {
			t.Errorf("%s: %q with %v, want %q", raw, got.Transport, err, want)
		}
	}
}

func TestNoRefusalPrintsACredential(t *testing.T) {
	for _, raw := range []string{
		`{"mcpServers":{"a":{"env":{"KEY":"MARKER" "MARKER"}}}}`,
		`{"mcpServers":{"a":{"env":{"KEY":MARKER}}}}`,
		`{"mcpServers":{"a":{"env":{"KEY":"MARKER`,
		`{"mcpServers":{"a":{"env":{"KEY":"\xMARKER"}}}}`,
		`{"KEY":"MARKER"} MARKER`,
		`{"MARKER":1,"MARKER":2}`,
		`{"mcpServers":{"a":{"args":["MARKER"]}}} // MARKER`,
		"{\"KEY\":\"MARKER\xff\"}",
		`{"KEY":"MARKER\ud800MARKER"}`,
		`{"mcpServers":["MARKER"]}`,
		`["MARKER"]`,
		`{"mcpServers":{"` + strings.Repeat(marker, 30) + `":{}}}`,
		`{"mcpServers":{"a":` + strings.Repeat(`{"MARKER":`, 70) + `1` + strings.Repeat("}", 72),
		"\xef\xbb\xbf{\"KEY\":\"MARKER\"}",
	} {
		_, err := read(raw)
		if err == nil {
			t.Errorf("%s: no refusal", raw)
			continue
		}
		refuseMarker(t, err.Error(), fmt.Sprintf("%+v", err))
	}

	for _, raw := range []string{
		``, `"MARKER"`, `["MARKER"]`, `{"command":["MARKER"]}`, `{"command":null}`, `{"url":{"MARKER":1}}`, `{"type":7}`,
		`{"args":"MARKER"}`, `{"args":null}`, `{"env":["KEY=MARKER"]}`, `{"env":null}`, `{"headers":"KEY: MARKER"}`,
		`{"env":{"MARKER":1,"MARKER":2}}`, `{"command":"x"}MARKER`,
	} {
		got, err := mcpsetup.Redact(mcpsetup.Server{Name: marker, Value: []byte(raw)})
		if !errors.Is(err, mcpsetup.ErrEntry) || !reflect.DeepEqual(got, mcpsetup.Redacted{}) {
			t.Errorf("%s: %+v with %v, want ErrEntry and nothing", raw, got, err)
			continue
		}
		refuseMarker(t, err.Error())
	}

	doc, err := mcpsetup.ParseDocument([]byte(`{"mcpServers":{"a":{"command":"MARKER"}}}`), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{marker, `{}`}, {"a", `{"KEY":MARKER}`}, {"a", `"MARKER"`}, {"a", `{"KEY":"` + strings.Repeat(marker, 1<<9) + `"}`}} {
		_, err := doc.Replace(servers, c[0], []byte(c[1]))
		if err == nil {
			t.Errorf("%.40s: no refusal", c)
			continue
		}
		refuseMarker(t, err.Error())
	}
}
