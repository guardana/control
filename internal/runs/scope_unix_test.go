//go:build unix

package runs_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// foreigners are bob's identities in the scopes beside alice's: another
// project of her tenant, and a project of her project's name under another
// tenant.
var foreigners = map[string]runs.Identity{
	"another project":                    {ProjectID: "project-b", TenantID: "tenant-a", PrincipalType: "user", PrincipalID: "bob", AgentID: "agent-1"},
	"the same project of another tenant": {ProjectID: "project-a", TenantID: "tenant-b", PrincipalType: "user", PrincipalID: "bob", AgentID: "agent-1"},
}

func scopeOf(w runs.Identity) runs.Scope {
	return runs.Scope{TenantID: w.TenantID, ProjectID: w.ProjectID}
}

// noScopes are scopes no run can be of.
var noScopes = map[string]runs.Scope{
	"none":       {},
	"no tenant":  {ProjectID: "project-a"},
	"no project": {TenantID: "tenant-a"},
}

// TestCloseRunRefusesARunOfAnotherScope: bob, naming his own tenant and
// project, closes alice's run by its id: it is refused, open or closed, and
// her record and token stand. The same call with her scope closes it.
func TestCloseRunRefusesARunOfAnotherScope(t *testing.T) {
	for name, bob := range foreigners {
		t.Run(name, func(t *testing.T) {
			dir, a, p := setup(t)
			hers, token := openRoot(t, a)
			his, _ := openUnder(t, a, "", bob)
			record := []string{hers.ID + ".run.json"}
			before := readAll(t, dir, record)
			at := opened.Add(time.Minute)
			if err := a.CloseRun(t.Context(), hers.ID, scopeOf(bob), at); !errors.Is(err, runs.ErrOtherScope) {
				t.Errorf("bob closing alice's run: %v, want ErrOtherScope", err)
			}
			if after := readAll(t, dir, record); !mapsEqual(after, before) {
				t.Errorf("the refused close changed the record:\n%s\nwas\n%s", after[record[0]], before[record[0]])
			}
			if _, err := p.Resolve(t.Context(), token, alice, at); err != nil {
				t.Errorf("alice's token after the refused close: %v", err)
			}
			if err := a.CloseRun(t.Context(), hers.ID, ofAlice, at); err != nil {
				t.Errorf("alice closing her own run: %v", err)
			}
			if err := a.CloseRun(t.Context(), hers.ID, scopeOf(bob), at); !errors.Is(err, runs.ErrOtherScope) || errors.Is(err, runs.ErrAlreadyClosed) {
				t.Errorf("bob closing alice's closed run: %v, want ErrOtherScope alone", err)
			}
			if err := a.CloseRun(t.Context(), his.ID, scopeOf(bob), at); err != nil {
				t.Errorf("bob closing his own run: %v", err)
			}
		})
	}
}

// TestCloseRunAndPruneRefuseAScopeThatNamesNothing: an empty tenant or
// project is refused, not read as any, and nothing is written.
func TestCloseRunAndPruneRefuseAScopeThatNamesNothing(t *testing.T) {
	for name, scope := range noScopes {
		r := newPruneRig(t)
		if err := r.admin.CloseRun(t.Context(), r.alive.ID, scope, opened.Add(time.Minute)); !errors.Is(err, runs.ErrIdentity) {
			t.Errorf("a close, %s: %v, want ErrIdentity", name, err)
		}
		cut, archive := opened.Add(2*time.Hour), filepath.Join(t.TempDir(), "archive")
		if got, err := r.admin.Prune(t.Context(), runs.PruneRequest{Scope: scope, ExpiredBefore: cut, Archive: archive, Now: cut}); !errors.Is(err, runs.ErrIdentity) {
			t.Errorf("a prune, %s: %+v, %v, want ErrIdentity", name, got, err)
		}
		if _, err := os.Lstat(archive); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a prune refused, %s, made its archive: %v", name, err)
		}
		expectPresent(t, r.dir, r.treeNames())
	}
}

// pruneAs prunes for w every tree expired two hours after opened into archive.
func (r pruneRig) pruneAs(t *testing.T, w runs.Identity, archive string) runs.Pruned {
	t.Helper()
	cut := opened.Add(2 * time.Hour)
	got, err := r.admin.Prune(t.Context(), runs.PruneRequest{Scope: scopeOf(w), ExpiredBefore: cut, Archive: archive, Now: cut})
	if err != nil {
		t.Fatalf("%s's prune: %v", w.PrincipalID, err)
	}
	return got
}

// expectOneRefused holds got to the tree of root alone refused, with want.
func expectOneRefused(t *testing.T, got runs.Pruned, root string, want error) {
	t.Helper()
	if len(got.Refused) != 1 || got.Refused[0].Root != root || !errors.Is(got.Refused[0].Err, want) {
		t.Errorf("the prune refused %+v, want %s alone with %v", got.Refused, root, want)
	}
}

func expectAbsent(t *testing.T, dir string, names []string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s holds %s: %v", dir, name, err)
		}
	}
}

// besideRig are bob's trees beside alice's: one whole and one with no root
// record, both expired, and a live one.
type besideRig struct {
	root, gone string
	files      []string
}

func (r pruneRig) beside(t *testing.T, bob runs.Identity) besideRig {
	t.Helper()
	root, _ := openUnder(t, r.admin, "", bob)
	child, _ := openUnder(t, r.admin, root.ID, bob)
	gone, _ := openUnder(t, r.admin, "", bob)
	orphan, _ := openUnder(t, r.admin, gone.ID, bob)
	if err := os.Remove(filepath.Join(r.dir, gone.ID+".run.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.admin.Open(t.Context(), runs.OpenRequest{Who: bob, TTL: 3 * time.Hour, Now: opened}); err != nil {
		t.Fatal(err)
	}
	return besideRig{root: root.ID, gone: gone.ID,
		files: []string{root.ID + ".run.json", root.ID + ".state.json", root.ID + ".lock", child.ID + ".run.json", orphan.ID + ".run.json"}}
}

// TestPruneLeavesAndCountsATreeOfAnotherScope: bob's expired trees, one of
// them with no root record, stand beside alice's. Her prune takes hers alone,
// leaves his byte for byte, copies nothing of them and counts them; his live
// tree, which the cutoff does not reach, is not counted. His own prune takes
// his whole tree.
func TestPruneLeavesAndCountsATreeOfAnotherScope(t *testing.T) {
	for name, bob := range foreigners {
		t.Run(name, func(t *testing.T) {
			r := newPruneRig(t)
			his := r.beside(t, bob)
			before := readAll(t, r.dir, his.files)
			archive := filepath.Join(t.TempDir(), "archive")
			got := r.pruneAs(t, alice, archive)
			if !slices.Equal(got.Trees, []string{r.root.ID}) || got.Runs != 2 || got.Foreign != 2 || len(got.Refused) != 0 {
				t.Fatalf("alice's prune = %+v; want her tree of 2 runs, 2 foreign trees and nothing refused", got)
			}
			if after := readAll(t, r.dir, his.files); !mapsEqual(after, before) {
				t.Errorf("alice's prune changed bob's files")
			}
			expectAbsent(t, archive, his.files)
			got = r.pruneAs(t, bob, filepath.Join(t.TempDir(), "his"))
			if !slices.Equal(got.Trees, []string{his.root}) || got.Foreign != 0 {
				t.Errorf("bob's prune = %+v; want his whole tree", got)
			}
			expectOneRefused(t, got, his.gone, runs.ErrTreeBroken)
		})
	}
}

// TestPruneRefusesATreeThatMixesScopes: a tree of alice's root and bob's
// child, and one of bob's root and alice's child, which only a writer of the
// directory can make, are refused by either's prune, named with the cause,
// and nothing of them is removed or copied.
func TestPruneRefusesATreeThatMixesScopes(t *testing.T) {
	for name, bob := range foreigners {
		for _, foreign := range []string{"child", "root"} {
			t.Run(name+", the "+foreign, func(t *testing.T) {
				r := newPruneRig(t)
				id := map[string]string{"child": r.child.ID, "root": r.root.ID}[foreign]
				rewrite(t, r.dir, id+".run.json", func(m map[string]json.RawMessage) {
					m["tenant_id"], m["project_id"] = json.RawMessage(`"`+bob.TenantID+`"`), json.RawMessage(`"`+bob.ProjectID+`"`)
				})
				before := readAll(t, r.dir, r.treeNames())
				for _, w := range []runs.Identity{alice, bob} {
					archive := filepath.Join(t.TempDir(), "archive")
					got := r.pruneAs(t, w, archive)
					if len(got.Trees) != 0 || got.Runs != 0 || got.Foreign != 0 {
						t.Errorf("%s's prune = %+v; want nothing removed or counted foreign", w.PrincipalID, got)
					}
					expectOneRefused(t, got, r.root.ID, runs.ErrOtherScope)
					if names := namesIn(t, archive); !slices.Equal(names, []string{"runs.meta"}) {
						t.Errorf("%s's archive holds %v, want the marker alone", w.PrincipalID, names)
					}
				}
				if after := readAll(t, r.dir, r.treeNames()); !mapsEqual(after, before) {
					t.Errorf("a refused prune changed the mixed tree")
				}
			})
		}
	}
}

// TestPruneOfASignedLayoutHoldsToItsScope: alice's prune of a signed layout
// takes her tree and leaves bob's record.
func TestPruneOfASignedLayoutHoldsToItsScope(t *testing.T) {
	for name, bob := range foreigners {
		dir, a := newSigned(t)
		hers, _ := openSignedRoot(t, a, "alice")
		his, _, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: bob, TTL: time.Hour, Now: opened}, testSigner("bob"), takeKey("bob"))
		if err != nil {
			t.Fatal(err)
		}
		cut := opened.Add(2 * time.Hour)
		got, err := a.Prune(t.Context(), runs.PruneRequest{Scope: ofAlice, ExpiredBefore: cut, Archive: filepath.Join(t.TempDir(), "archive"), Now: cut})
		if err != nil || !slices.Equal(got.Trees, []string{hers.ID}) || got.Foreign != 1 {
			t.Errorf("%s: alice's prune = %+v, %v; want her tree and one foreign", name, got, err)
		}
		expectPresent(t, filepath.Join(dir, "records"), []string{his.ID + ".run.json"})
	}
}

// TestRestoreUnsignedClosesEveryScopesRuns: a restore closes bob's open run
// beside alice's, though the backup holds neither: with the records that said
// whose a run was lost, it cannot tell his from one relabelled.
func TestRestoreUnsignedClosesEveryScopesRuns(t *testing.T) {
	live, a, _ := setup(t)
	backup := copyTree(t, live)
	hers, _ := openRoot(t, a)
	his, _ := openUnder(t, a, "", foreigners["another project"])
	got, err := runs.RestoreUnsigned(t.Context(), live, backup, restoredAt, nil)
	if err != nil || got.Closed != 2 {
		t.Fatalf("RestoreUnsigned = %+v, %v; want both runs closed", got, err)
	}
	for _, id := range []string{hers.ID, his.ID} {
		if rec := lookup(t, live, id); !rec.ClosedAt.Equal(restoredAt) {
			t.Errorf("%s closed at %v, want %v", id, rec.ClosedAt, restoredAt)
		}
	}
}

// TestRestoreSignedClosesEveryScopesRuns: a signed restore carries the close
// of bob's open run beside alice's, though the backup holds neither, so both
// tokens a plane took before it are refused after it.
func TestRestoreSignedClosesEveryScopesRuns(t *testing.T) {
	for name, bob := range foreigners {
		t.Run(name, func(t *testing.T) {
			live, a := newSigned(t)
			backup := copyTree(t, live)
			_, hers := openSignedRoot(t, a, "alice")
			_, his, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: bob, TTL: time.Hour, Now: opened}, testSigner("bob"), takeKey("bob"))
			if err != nil {
				t.Fatal(err)
			}
			resolve := func(token string, w runs.Identity) error {
				_, err := signedPlane(t, live, takeKey("alice", "bob")).Resolve(t.Context(), token, w, opened.Add(time.Minute))
				return err
			}
			if err := errors.Join(resolve(hers, alice), resolve(his, bob)); err != nil {
				t.Fatalf("before the restore: %v", err)
			}
			got, err := runs.RestoreSigned(t.Context(), live, backup, nil)
			if err != nil || got.Carried != 2 {
				t.Fatalf("RestoreSigned = %+v, %v; want both closes carried", got, err)
			}
			if err := resolve(hers, alice); !errors.Is(err, runs.ErrReplayed) {
				t.Errorf("alice's run after the restore: %v, want ErrReplayed", err)
			}
			if err := resolve(his, bob); !errors.Is(err, runs.ErrReplayed) {
				t.Errorf("bob's run after the restore: %v, want ErrReplayed", err)
			}
		})
	}
}
