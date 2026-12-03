package proclog_test

import (
	"testing"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1alpha1"
)

// An optional value that is malformed is dropped and counted, and its line
// kept; an unset one is nothing to drop. Each case sits where the result
// changes.
func TestKept(t *testing.T) {
	cases := []struct {
		name, member, raw string
		want              proc
		dropped           uint64
	}{
		{"a pid as a string", "pid", `"4211"`, proc{pid: 4211, ppid: 4100, user: "agent"}, 0},
		{"the largest pid", "pid", `4294967295`, proc{pid: 4294967295, ppid: 4100, user: "agent"}, 0},
		{"a pid past 32 bits", "pid", `4294967296`, proc{ppid: 4100, user: "agent"}, 1},
		{"a negative pid", "pid", `-1`, proc{ppid: 4100, user: "agent"}, 1},
		{"a negative pid as a string", "pid", `"-1"`, proc{ppid: 4100, user: "agent"}, 1},
		{"a fractional pid", "pid", `1.5`, proc{ppid: 4100, user: "agent"}, 1},
		{"a pid with an exponent", "pid", `1e3`, proc{ppid: 4100, user: "agent"}, 1},
		{"a pid that is true", "pid", `true`, proc{ppid: 4100, user: "agent"}, 1},
		{"a pid that is an object", "pid", `{"n":1}`, proc{ppid: 4100, user: "agent"}, 1},
		{"a null pid", "pid", `null`, proc{ppid: 4100, user: "agent"}, 0},
		{"a dash pid", "pid", `"-"`, proc{ppid: 4100, user: "agent"}, 0},
		{"no pid", "pid", ``, proc{ppid: 4100, user: "agent"}, 0},
		{"a ppid of zero", "ppid", `0`, proc{pid: 4211, user: "agent"}, 0},
		{"a ppid past 32 bits", "ppid", `"4294967296"`, proc{pid: 4211, user: "agent"}, 1},
		{"a ppid that is an array", "ppid", `[1]`, proc{pid: 4211, user: "agent"}, 1},
		{"no ppid", "ppid", ``, proc{pid: 4211, user: "agent"}, 0},
		{"a numeric user", "user", `1000`, proc{pid: 4211, ppid: 4100, user: "1000"}, 0},
		{"a user with a control character", "user", `"agent\u0007"`, proc{pid: 4211, ppid: 4100}, 1},
		{"a user only spaces", "user", `"   "`, proc{pid: 4211, ppid: 4100}, 1},
		{"a user that is true", "user", `true`, proc{pid: 4211, ppid: 4100}, 1},
		{"a user that is an array", "user", `["agent"]`, proc{pid: 4211, ppid: 4100}, 1},
		{"a null user", "user", `null`, proc{pid: 4211, ppid: 4100}, 0},
		{"no user", "user", ``, proc{pid: 4211, ppid: 4100}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := one(t, procLine(tc.member, tc.raw))
			got := only(t, b)
			tc.want.exe, tc.want.at = "/usr/bin/git", "2026-10-04T10:00:00.25Z"
			if got != tc.want {
				t.Fatalf("process %+v, want %+v", got, tc.want)
			}
			if d := b.Report.GetCounts().GetStringsDropped(); d != tc.dropped {
				t.Fatalf("strings_dropped %d, want %d", d, tc.dropped)
			}
		})
	}
}

func TestTimeFormats(t *testing.T) {
	cases := []struct {
		format observev1.TimeFormat
		raw    string
		want   string
	}{
		{observev1.TimeFormat_TIME_FORMAT_RFC3339, `"2026-10-04T12:00:00.25+02:00"`, "2026-10-04T10:00:00.25Z"},
		{observev1.TimeFormat_TIME_FORMAT_UNIX_SECONDS, `1791108000.25`, "2026-10-04T10:00:00.25Z"},
		{observev1.TimeFormat_TIME_FORMAT_UNIX_SECONDS, `"1791108000"`, "2026-10-04T10:00:00Z"},
		{observev1.TimeFormat_TIME_FORMAT_UNIX_MILLISECONDS, `1791108000250`, "2026-10-04T10:00:00.25Z"},
	}
	for _, tc := range cases {
		d := host(t)
		d.HostProcessEvents.Fields.TimeFormat = tc.format
		b := importBytes(t, []byte(procLine("time", tc.raw)), d)
		if got := only(t, b).at; got != tc.want {
			t.Fatalf("%v %s: %s, want %s", tc.format, tc.raw, got, tc.want)
		}
	}
}
