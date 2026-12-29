//go:build unix

package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/healthanswer"
)

// TestTheHealthReaderAndThePlaneAgreeOnTheSchema: the reader takes what planes
// of each kind write, counted and whole, over a fresh read of their files and
// over a stale one, and names no member none of them writes but the two a
// sound and idle plane has nothing to put in. The runner refuses one of those
// answers under another schema, under none, and with a member the schema does
// not have.
func TestTheHealthReaderAndThePlaneAgreeOnTheSchema(t *testing.T) {
	stopped, _, _ := stoppedRuns(t, "", "")
	unwritten := unwrittenBy(t, stopped)
	for _, p := range []*plane{enforcePlane(t), signedPlane(t, signedStopsTree(t)), signedPlane(t, signedPauseTree(t))} {
		unwritten = inBoth(unwritten, unwrittenBy(t, p))
	}
	if want := []string{"pipeline.blocks", "exporter.stopped"}; !slices.Equal(unwritten, want) {
		t.Errorf("no plane wrote %q, want %q", unwritten, want)
	}
	runnerReadsOneSchema(t, healthBody(answersAt(stopped, freshAt(stopped))[0]))
}

func enforcePlane(t *testing.T) *plane {
	t.Helper()
	p, err := build(loadEnforce(t, newEnforceTree(t, "30s", "unix://"+exportSocket(t))), slog.New(slog.DiscardHandler), time.Now(), roleInspect, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.close() })
	return p
}

func signedPlane(t *testing.T, tr tree) *plane {
	t.Helper()
	signCheckpointsInFile(t, tr, testCheckpointKey)
	p, err := buildOneAccount(t, tr)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func healthBody(serve http.HandlerFunc) string {
	rec := httptest.NewRecorder()
	serve(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	return rec.Body.String()
}

// freshAt is when p last read its pause file, or its stop list where it reads
// no pause file. Nothing polls these planes, so by the test's own clock a read
// is past its bound or not as the machine is slow or fast.
func freshAt(p *plane) time.Time {
	if at := p.pauseSource().Current().ReadAt(); !at.IsZero() {
		return at
	}
	if at := p.stopSource().Current().ReadAt(); !at.IsZero() {
		return at
	}
	return p.started
}

// answersAt is p's two answers as a plane whose clock reads now writes them,
// the counted one first.
func answersAt(p *plane, now time.Time) []http.HandlerFunc {
	answer, _ := p.health(p.pauseSource(), func() time.Time { return now })
	return []http.HandlerFunc{
		func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, p.logger, http.StatusOK, answer.counted()) },
		func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, p.logger, http.StatusOK, answer) },
	}
}

// unwrittenBy reads what p serves now, and its answers over a fresh read and
// an hour later over a stale one, and names the members neither of those
// writes whole.
func unwrittenBy(t *testing.T, p *plane) []string {
	t.Helper()
	readAnswer(t, p.serveHealth)
	readAnswer(t, p.serveWholeHealth)
	var unwritten [][]string
	for _, now := range []time.Time{freshAt(p), freshAt(p).Add(time.Hour)} {
		answers := answersAt(p, now)
		readAnswer(t, answers[0])
		unwritten = append(unwritten, nilMembers(reflect.ValueOf(readAnswer(t, answers[1])), ""))
	}
	return inBoth(unwritten[0], unwritten[1])
}

func readAnswer(t *testing.T, serve http.HandlerFunc) healthanswer.Answer {
	t.Helper()
	a, err := healthanswer.Read(strings.NewReader(healthBody(serve)))
	if err != nil {
		t.Fatalf("the plane's own answer: %v", err)
	}
	return a
}

func inBoth(a, b []string) []string {
	return slices.DeleteFunc(a, func(m string) bool { return !slices.Contains(b, m) })
}

func nilMembers(v reflect.Value, at string) []string {
	var out []string
	for i := range v.NumField() {
		name := at + v.Type().Field(i).Tag.Get("json")
		switch f := v.Field(i); f.Kind() {
		case reflect.Struct:
			out = append(out, nilMembers(f, name+".")...)
		case reflect.Pointer, reflect.Map, reflect.Slice:
			if f.IsNil() {
				out = append(out, name)
			}
		}
	}
	return out
}

func runnerReadsOneSchema(t *testing.T, written string) {
	t.Helper()
	const schema = `{"schema":"3",`
	if !strings.HasPrefix(written, schema) {
		t.Fatalf("the plane wrote %.40q, want it to open with %s", written, schema)
	}
	for _, c := range []struct{ name, opens, says string }{
		{"as written", schema, ""},
		{"another schema", `{"schema":"4",`, `schema "4"`},
		{"no schema", `{`, "names no schema"},
		{"a member the schema lacks", schema + `"nickname":1,`, `"nickname"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(c.opens + strings.TrimPrefix(written, schema)))
			}))
			defer ts.Close()
			r := &runner{plane: planeTarget{healthURL: ts.URL}, timeout: 10 * time.Second, http: ts.Client()}
			s, err := r.health(context.Background())
			switch {
			case c.says == "" && (err != nil || s.entries != 2 || s.pauseState != "paused"):
				t.Errorf("the runner read %+v, %v; want 2 entries, paused", s, err)
			case c.says != "" && (err == nil || !strings.Contains(err.Error(), c.says)):
				t.Errorf("the runner answered %+v, %v; want a refusal saying %s", s, err, c.says)
			}
		})
	}
}
