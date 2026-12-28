//go:build unix

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/runs"
)

// forgeRecord rewrites the signed record at path to name project, signed by
// mallory, whom no roster of these tests names.
func forgeRecord(t *testing.T, path, project string) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		PayloadType string              `json:"payloadType"`
		Payload     []byte              `json:"payload"`
		Signatures  []map[string]string `json:"signatures"`
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		t.Fatal(err)
	}
	mallory := runSigner("mallory")
	body["project_id"], body["keyId"] = project, mallory.KeyID
	if env.Payload, err = canon.Canonicalize(body); err != nil {
		t.Fatal(err)
	}
	sig, err := mallory.Sign(env.PayloadType, env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	env.Signatures = []map[string]string{{"keyid": mallory.KeyID, "sig": base64.StdEncoding.EncodeToString(sig)}}
	if raw, err = json.Marshal(env); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, raw)
}

// signedRunOf opens a run of project signed by alice, the rest of its identity
// the listener's, and returns it with the path of its record.
func signedRunOf(t *testing.T, tr tree, a *runs.Admin, project string) (runs.Record, string) {
	t.Helper()
	who := listenerRunIdentity(tr.load(t))
	rec, _, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: runs.Identity{
		ProjectID: project, TenantID: who.TenantID, PrincipalType: who.PrincipalType, PrincipalID: who.PrincipalID, AgentID: who.AgentID,
	}, TTL: time.Hour, Now: time.Now()}, runSigner("alice"), takesAny{})
	if err != nil {
		t.Fatal(err)
	}
	return rec, filepath.Join(tr.dir, "runs", runs.RecordsDir, rec.ID+".run.json")
}

// TestAStopOfAForgedRecordIsUnread: a stopped run's record is replaced by one
// mallory signs, naming this plane's project or another: its stop is unread
// either way, since nobody the roster names said whose run it is. A genuine
// record of another project is unheld, and unread too while the operator
// authority gives no answer.
func TestAStopOfAForgedRecordIsUnread(t *testing.T) {
	forge := func(project string) func(*testing.T, string) {
		return func(t *testing.T, path string) { t.Helper(); forgeRecord(t, path, project) }
	}
	for name, c := range map[string]struct {
		project        string
		spoil          func(t *testing.T, path string)
		silent         bool
		lookup         error
		unheld, unread int
	}{
		"genuine, of this project":    {project: "orders"},
		"genuine, of another project": {project: "elsewhere", lookup: runs.ErrOtherScope, unheld: 1},
		"forged for this project":     {project: "orders", spoil: forge("orders"), lookup: runs.ErrUnauthenticated, unread: 1},
		"forged for another project":  {project: "orders", spoil: forge("elsewhere"), lookup: runs.ErrUnauthenticated, unread: 1},
		"no record": {project: "orders", spoil: func(t *testing.T, path string) {
			t.Helper()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, lookup: runs.ErrNoRun, unheld: 1},
		"genuine, of this project, no authority":    {project: "orders", silent: true, lookup: runs.ErrAuthority, unread: 1},
		"genuine, of another project, no authority": {project: "elsewhere", silent: true, lookup: runs.ErrScopeUnproven, unread: 1},
		"forged for another project, no authority":  {project: "orders", spoil: forge("elsewhere"), silent: true, lookup: runs.ErrScopeUnproven, unread: 1},
	} {
		t.Run(name, func(t *testing.T) {
			tr, a := signedRunsTree(t)
			if own := tr.load(t).ProjectID; own != "orders" {
				t.Fatalf("the plane's project is %q, want orders", own)
			}
			rec, path := signedRunOf(t, tr, a, c.project)
			p, err := buildOneAccount(t, tr)
			if err != nil {
				t.Fatal(err)
			}
			if c.spoil != nil {
				c.spoil(t, path)
			}
			if c.silent {
				raiseFloorAbove(t, tr)
			}
			if _, err := p.runsDir.Lookup(t.Context(), rec.ID); !errors.Is(err, c.lookup) {
				t.Errorf("Lookup = %v, want %v", err, c.lookup)
			}
			stop := reaction.Entry{Line: 2, Stop: reaction.Stop{Scope: reaction.ScopeRun, Subject: rec.ID, RunID: rec.ID, TenantID: rec.Who.TenantID}}
			unheld, unread := unheldStops(p.runsDir, p.cfg, p.listenerAuth, []reaction.Entry{stop}, time.Now())
			if len(unheld) != c.unheld || len(unread) != c.unread {
				t.Errorf("%d unheld and %d unread, want %d and %d", len(unheld), len(unread), c.unheld, c.unread)
			}
		})
	}
}

// askedJudge counts the records it is asked about and answers what answer
// does.
type askedJudge struct {
	asked  int
	answer func(ctx context.Context, r runs.SignedRecord) error
}

func (j *askedJudge) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	j.asked++
	return runs.SignedBy{}, j.answer(ctx, r)
}

// stopsOver is a plane whose signed runs directory holds 64 runs, each with a
// stop, judged by j. A run whose record closed names is closed.
func stopsOver(t *testing.T, j runs.Judge, closed func(i int) bool) (*plane, []reaction.Entry) {
	t.Helper()
	tr, a := signedRunsTree(t)
	var stops []reaction.Entry
	for i := range 64 {
		rec, _ := signedRunOf(t, tr, a, "orders")
		if closed(i) {
			if _, _, err := a.CloseSigned(t.Context(), rec.ID, time.Now(), runSigner("alice"), takesAny{}); err != nil {
				t.Fatal(err)
			}
		}
		stops = append(stops, reaction.Entry{Line: int64(i) + 2,
			Stop: reaction.Stop{Scope: reaction.ScopeRun, Subject: rec.ID, RunID: rec.ID, TenantID: rec.Who.TenantID}})
	}
	p := &plane{cfg: tr.load(t)}
	dir, err := runs.OpenSignedPlane(filepath.Join(tr.dir, "runs"), runs.SignedOptions{Judge: j, PlaneOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	p.runsDir = dir
	return p, stops
}

// TestAStopListAsksASilentPortOnce: the operator ports have no answer for the
// first of 64 stops' runs, or for the third. None after it is asked about, and
// each one nobody answered for is unread, never held or unheld, one whose
// record is gone among them.
func TestAStopListAsksASilentPortOnce(t *testing.T) {
	for name, c := range map[string]struct {
		answered int
		err      error
	}{
		"no answer for the first":                              {0, runs.ErrAuthority},
		"no answer for the third":                              {2, runs.ErrAuthority},
		"no answer for the third, which names another project": {2, errors.Join(runs.ErrOtherScope, runs.ErrScopeUnproven)},
	} {
		t.Run(name, func(t *testing.T) {
			j := &askedJudge{}
			j.answer = func(context.Context, runs.SignedRecord) error {
				if j.asked > c.answered {
					return c.err
				}
				return nil
			}
			p, stops := stopsOver(t, j, func(int) bool { return false })
			if err := os.Remove(filepath.Join(p.cfg.Resolve(p.cfg.Runs.Dir), runs.RecordsDir, stops[63].RunID+".run.json")); err != nil {
				t.Fatal(err)
			}
			unheld, unread := unheldStops(p.runsDir, p.cfg, p.listenerAuth, stops, time.Now())
			if j.asked != c.answered+1 {
				t.Errorf("the ports were asked about %d runs, want %d", j.asked, c.answered+1)
			}
			if len(unheld) != 0 || len(unread) != 64-c.answered {
				t.Errorf("%d unheld and %d unread, want 0 and %d", len(unheld), len(unread), 64-c.answered)
			}
		})
	}
}

// runPauses is one pause entry for the run of each of stops, named as the run.
func runPauses(stops []reaction.Entry) []pause.Entry {
	var out []pause.Entry
	for _, e := range stops {
		out = append(out, pause.Entry{ID: e.RunID, Scope: pause.Scope{Kind: pause.ScopeRun, ID: e.RunID}})
	}
	return out
}

// requireCovered requires the first read of entries to cover some calls and
// each other to be unread.
func requireCovered(t *testing.T, got map[string]cover, entries []pause.Entry, read int) {
	t.Helper()
	for i, e := range entries {
		want := cover{coverNone, runUnreadable}
		if i < read {
			want = cover{share: coverSome}
		}
		if got[e.ID] != want {
			t.Errorf("entry %d covers %+v, want %+v", i, got[e.ID], want)
		}
	}
}

// TestAPauseFileAsksASilentPortOnce: the operator ports have no answer for the
// run of the first of 64 pause entries, or for the third. None after it is
// asked about, and each one nobody answered for is unread, one whose record is
// gone among them.
func TestAPauseFileAsksASilentPortOnce(t *testing.T) {
	for name, answered := range map[string]int{"no answer for the first": 0, "no answer for the third": 2} {
		t.Run(name, func(t *testing.T) {
			j := &askedJudge{}
			j.answer = func(context.Context, runs.SignedRecord) error {
				if j.asked > answered {
					return runs.ErrAuthority
				}
				return nil
			}
			p, stops := stopsOver(t, j, func(int) bool { return false })
			if err := os.Remove(filepath.Join(p.cfg.Resolve(p.cfg.Runs.Dir), runs.RecordsDir, stops[63].RunID+".run.json")); err != nil {
				t.Fatal(err)
			}
			entries := runPauses(stops)
			got := coverage(entries, p.cfg, p.listenerAuth, nil, p.runsDir, time.Now())
			if j.asked != answered+1 {
				t.Errorf("the ports were asked about %d runs, want %d", j.asked, answered+1)
			}
			requireCovered(t, got, entries, answered)
		})
	}
}

// TestAPauseFileIsReadWithinItsBudget: the ports answer for the run of the
// first of 64 pause entries only once the time for the file is up. That entry
// is judged, no other run is asked about, and 63 are unread.
func TestAPauseFileIsReadWithinItsBudget(t *testing.T) {
	saved := runsReadBudget
	runsReadBudget = time.Second
	t.Cleanup(func() { runsReadBudget = saved })
	j := &askedJudge{answer: func(ctx context.Context, _ runs.SignedRecord) error {
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Second):
			t.Error("the question about the first run has no end after 20s")
		}
		return nil
	}}
	p, stops := stopsOver(t, j, func(int) bool { return false })
	entries := runPauses(stops)
	got := coverage(entries, p.cfg, p.listenerAuth, nil, p.runsDir, time.Now())
	if j.asked != 1 {
		t.Errorf("the ports were asked about %d runs, want 1", j.asked)
	}
	requireCovered(t, got, entries, 1)
}

// TestAStopListIsReadWithinItsBudget: the ports answer for the first of 64
// stops' runs, whose record says open or closed, only once the time for the
// list is up. That run is held, no other is asked about, and 63 are unread.
func TestAStopListIsReadWithinItsBudget(t *testing.T) {
	saved := runsReadBudget
	runsReadBudget = time.Second
	t.Cleanup(func() { runsReadBudget = saved })
	for name, closed := range map[string]bool{"open": false, "closed": true} {
		t.Run(name, func(t *testing.T) {
			j := &askedJudge{answer: func(ctx context.Context, _ runs.SignedRecord) error {
				select {
				case <-ctx.Done():
				case <-time.After(20 * time.Second):
					t.Error("the question about the first run has no end after 20s")
				}
				return nil
			}}
			p, stops := stopsOver(t, j, func(int) bool { return closed })
			unheld, unread := unheldStops(p.runsDir, p.cfg, p.listenerAuth, stops, time.Now())
			if j.asked != 1 || len(unheld) != 0 || len(unread) != 63 {
				t.Errorf("%d asked, %d unheld and %d unread; want 1, 0 and 63", j.asked, len(unheld), len(unread))
			}
		})
	}
}
