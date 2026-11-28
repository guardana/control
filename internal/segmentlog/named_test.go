package segmentlog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/recordlog"
)

// TestALogIDWritesManifestVersion02: a writer given a log id makes a log
// whose manifest is of version 0.2 holding it; one given none makes 0.1,
// and neither opens the other's.
func TestALogIDWritesManifestVersion02(t *testing.T) {
	named := config(logDir(t), 8, 64)
	named.LogID = "log-1"
	l, err := openKind(named)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Manifest().LogID; got != "log-1" {
		t.Errorf("the writer's manifest names log id %q, want log-1", got)
	}
	_ = l.Close()
	raw, err := os.ReadFile(filepath.Join(named.Dir, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"format":"` + ManifestFormat + `","version":"0.2","tenant_id":"t1","project_id":"p1","log_id":"log-1","dropped":0,"segments":[]}` + "\n"
	if string(raw) != want {
		t.Errorf("the manifest is %s, want %s", raw, want)
	}
	plain := config(logDir(t), 8, 64)
	openLog(t, plain)
	raw, err = os.ReadFile(filepath.Join(plain.Dir, ManifestName))
	if err != nil || !bytes.Contains(raw, []byte(`"version":"0.1"`)) || bytes.Contains(raw, []byte("log_id")) {
		t.Errorf("a log made with no log id: %s, %v", raw, err)
	}
}

// TestAWriterOpensALogOfItsOwnVersion: a writer given no log id refuses a
// named log and one given an id a log named by none; a named log keeps the
// id it was made with; an id that is no identifier is refused.
func TestAWriterOpensALogOfItsOwnVersion(t *testing.T) {
	named := config(logDir(t), 8, 64)
	named.LogID = "log-1"
	l, err := openKind(named)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	plain := config(logDir(t), 8, 64)
	_ = openLog(t, plain).Close()
	unnamed := named
	unnamed.LogID = ""
	if l, err := openKind(unnamed); l != nil || !errors.Is(err, ErrVersion) {
		t.Errorf("a writer with no log id of a named log: %v, %v; want ErrVersion", l, err)
	}
	other := plain
	other.LogID = "log-2"
	if l, err := openKind(other); l != nil || !errors.Is(err, ErrVersion) {
		t.Errorf("a writer with a log id of a log named by none: %v, %v; want ErrVersion", l, err)
	}
	again := named
	again.LogID = "log-3"
	l, err = openKind(again)
	if err != nil {
		t.Fatalf("a writer with a new log id of a named log: %v", err)
	}
	if got := l.Manifest().LogID; got != "log-1" {
		t.Errorf("a log opened again names log id %q, want the log-1 it was made with", got)
	}
	_ = l.Close()
	bad := config(logDir(t), 8, 64)
	bad.LogID = " log-1"
	if l, err := openKind(bad); l != nil || !errors.Is(err, ErrConfig) {
		t.Errorf("a log id that is no identifier: %v, %v; want ErrConfig", l, err)
	}
}

// TestAReaderAskingAnotherLogIDIsRefused: a reader given no log id reads a
// named log, and one asking another id is refused.
func TestAReaderAskingAnotherLogIDIsRefused(t *testing.T) {
	named := config(logDir(t), 8, 64)
	named.LogID = "log-1"
	l, err := openKind(named)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	rc := readConfig(named.Dir)
	if r, err := Inspect(rc); err != nil || r.Manifest().LogID != "log-1" {
		t.Errorf("a reader with no log id: %v", err)
	}
	rc.LogID = "log-2"
	if r, err := Inspect(rc); r != nil || !errors.Is(err, ErrBinding) {
		t.Errorf("a reader asking another log id: %v, %v; want ErrBinding", r, err)
	}
}

// TestManifest02IsReadInItsOneSpelling: a 0.2 manifest without its log id,
// a 0.1 manifest with one, an empty log id and one out of place are each
// refused; the one spelling is read.
func TestManifest02IsReadInItsOneSpelling(t *testing.T) {
	head := `{"format":"` + ManifestFormat + `",`
	good := head + `"version":"0.2","tenant_id":"t1","project_id":"p1","log_id":"log-1","dropped":0,"segments":[]}` + "\n"
	if m, err := decodeManifest([]byte(good)); err != nil || m.logID != "log-1" {
		t.Fatalf("the one spelling: %+v, %v", m, err)
	}
	for name, raw := range map[string]string{
		"0.2 without log_id":   strings.Replace(good, `"log_id":"log-1",`, "", 1),
		"0.2 with log_id \"\"": strings.Replace(good, `"log-1"`, `""`, 1),
		"0.1 with log_id":      strings.Replace(good, `"0.2"`, `"0.1"`, 1),
		"log_id out of place":  strings.Replace(strings.Replace(good, `"log_id":"log-1",`, "", 1), `"segments":[]`, `"segments":[],"log_id":"log-1"`, 1),
		"log_id not an id":     strings.Replace(good, `"log-1"`, `"log-1 "`, 1),
		"version 0.3":          strings.Replace(good, `"0.2"`, `"0.3"`, 1),
	} {
		if _, err := decodeManifest([]byte(raw)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}

// TestALogIDFoldsIntoTheSegmentKey: two logs holding the same line in their
// first segment answer for their own key alone, and a log named by none for
// the key SegmentKey makes.
func TestALogIDFoldsIntoTheSegmentKey(t *testing.T) {
	logs := map[string]recordlog.Log{}
	for _, id := range []string{"log-1", "log-2", ""} {
		cfg := config(logDir(t), 8, 64)
		cfg.LogID = id
		l, err := openKind(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		mustAppend(t, l, "aaa")
		logs[id] = l
	}
	first := sum("aaa")
	for id, l := range logs {
		for asked := range logs {
			got := l.Locate(recordlog.LogSegmentKey(asked, 1, first)).State()
			if want := map[bool]State{true: StateLive, false: StateUnknown}[asked == id]; got != want {
				t.Errorf("log %q asked for the key of log %q: %v, want %v", id, asked, got, want)
			}
		}
	}
	if recordlog.LogSegmentKey("", 1, first) != recordlog.SegmentKey(1, first) {
		t.Error("a log named by none keys its segments otherwise than SegmentKey")
	}
}

// TestPruneTakesALogOfAnyConsumer: Prune holds the log as its writer, so a
// writer holding it refuses the prune, and prunes it as the manifest names
// it, without a consumer's opener.
func TestPruneTakesALogOfAnyConsumer(t *testing.T) {
	cfg := config(logDir(t), 8, 64)
	cfg.LogID = "log-1"
	l, err := openKind(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, l, "aaa", "bbb")
	mustAppend(t, l, "ccc")
	if _, err := Prune(cfg.Dir, 1, 1<<10, clockAt(1_800_000_100)); !errors.Is(err, ErrLocked) {
		t.Errorf("a prune while the writer holds the log: %v, want ErrLocked", err)
	}
	_ = l.Close()
	p, err := Prune(cfg.Dir, 1, 1<<10, clockAt(1_800_000_100))
	if err != nil {
		t.Fatal(err)
	}
	if p.Before.Retained != 12 || p.After.Retained != 4 || p.After.LogID != "log-1" || p.After.Segments[0].State != StatePruned {
		t.Errorf("the prune left %+v from %+v", p.After, p.Before)
	}
	if _, err := Prune(cfg.Dir, 2, 1<<10, time.Now); !errors.Is(err, ErrPrune) {
		t.Errorf("a prune of the live segment: %v, want ErrPrune", err)
	}
}
