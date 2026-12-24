// Writes the checkpoint log the upgrade test reads. Run inside an export of
// v0.23.0: copy this file into internal/checkpointlog there and run
// `CHECKPOINT_LOG_GOLDEN=<dir> go test -run TestWriteCheckpointLogGolden -count=1 ./internal/checkpointlog`.
package checkpointlog

import (
	"bytes"
	"os"
	"testing"
)

func TestWriteCheckpointLogGolden(t *testing.T) {
	out := os.Getenv("CHECKPOINT_LOG_GOLDEN")
	if out == "" {
		t.Skip("CHECKPOINT_LOG_GOLDEN names the directory the log is made in")
	}
	segmentBytes = 1
	lines := chain(t, planeA, 2)
	lone := bytes.Replace(lines[1], []byte(`"keyid":"`), []byte(`"keyid":"\ud800`), 1)
	l := openAt(t, out, Binding{Tenant: planeA.Tenant, Project: planeA.Project})
	for i, line := range [][]byte{lines[0], lone, lines[1]} {
		if wrote, err := l.Append(t.Context(), line); err != nil || !wrote {
			t.Fatalf("line %d: %v, %v", i+1, wrote, err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}
