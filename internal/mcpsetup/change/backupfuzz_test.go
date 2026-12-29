package change_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/mcpsetup/change"
)

// FuzzReadBackup: what reads is within its bound, holds the file its digest
// names under a mode that is safe to restore, and is written back to what
// reads as itself.
func FuzzReadBackup(f *testing.F) {
	for _, raw := range formatseeds.Files(f, "mcp-setup-backup") {
		f.Add(raw)
	}
	f.Add([]byte(backupDocument))
	r := newRig(f)
	r.apply(f)
	f.Add([]byte(read(f, r.backup(f))))
	f.Add([]byte(swap(f, backupDocument, "v1alpha1", "v1alpha2")))
	f.Add([]byte(swap(f, backupDocument, `"path"`, `"path": "/a", "path"`)))
	f.Add([]byte(swap(f, backupDocument, "eyJt", "!yJt")))
	f.Add([]byte(swap(f, backupDocument, "eyJt", "eyJu")))
	f.Add([]byte(backupDocument + strings.Repeat(" ", 2<<20-len(backupDocument)+1)))
	f.Fuzz(func(t *testing.T, raw []byte) {
		b, err := change.ReadBackup(raw)
		if err != nil {
			if !reflect.DeepEqual(b, change.Backup{}) {
				t.Fatalf("a backup beside the refusal %v", err)
			}
			return
		}
		if len(raw) > 2<<20 {
			t.Fatalf("read %d bytes", len(raw))
		}
		restorable(t, b)
		written, err := change.EncodeBackup(b)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := change.ReadBackup(written); err != nil || !reflect.DeepEqual(back, b) {
			t.Fatalf("reads back as %+v with %v", back, err)
		}
	})
}

func restorable(t *testing.T, b change.Backup) {
	t.Helper()
	if sum(string(b.File)) != b.Before || b.Before == b.After || b.CreatedAt.IsZero() || !strings.HasPrefix(b.Path, "/") {
		t.Fatalf("read as %+v", b)
	}
	if len(b.Mode) != 4 || b.Mode[0] != '0' || b.Mode[2] != b.Mode[3] || strings.ContainsAny(b.Mode[2:], "2367") {
		t.Fatalf("a mode of %s", b.Mode)
	}
}
