//go:build unix

package spool_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/spool"
)

// TestASegmentOfAnotherFormIsRefusedByName: a file named as a segment in a
// form this build does not read is refused by Open, Inspect and Drain with its
// form and the form they read, and nothing under the directory changes: not
// the torn tail of the segment beside it, which a start would cut, nor bytes
// no record of this form holds, which a start would remove as a torn segment.
func TestASegmentOfAnotherFormIsRefusedByName(t *testing.T) {
	const (
		first  = "00000000000000000001"
		second = "00000000000000000002"
		reads  = ", and this build reads \"seg\" alone"
		says   = "spool: a file under the directory is not the spool's: segment "
	)
	for name, tc := range map[string]struct {
		// alone leaves no segment of this build's form beside the other.
		alone bool
		file  string
		want  string
	}{
		"beside the same segment":  {false, first + ".seg2", says + first + ` is of the form "seg2"` + reads},
		"as the last segment":      {false, second + ".seg2", says + second + ` is of the form "seg2"` + reads},
		"alone":                    {true, first + ".seg2", says + first + ` is of the form "seg2"` + reads},
		"a form of two parts":      {false, first + ".seg.v2", says + first + ` is of the form "seg.v2"` + reads},
		"a line break in the form": {false, first + ".seg\n2", says + first + ` is of the form "seg\n2"` + reads},
		"a form of 32 bytes":       {false, first + "." + strings.Repeat("f", 32), says + first + ` is of the form "` + strings.Repeat("f", 32) + `"` + reads},
		"a form of 33 bytes":       {false, first + "." + strings.Repeat("f", 33), says + first + ` is of the form "` + strings.Repeat("f", 32) + `" (truncated)` + reads},
	} {
		t.Run(name, func(t *testing.T) {
			opts := spool.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
			if !tc.alone {
				s := open(t, opts)
				mustAppend(t, s, event(controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED, "req-1", 1))
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				appendTo(t, filepath.Join(opts.Dir, first+".seg"), "torn!")
			}
			writeFile(t, opts.Dir, tc.file, "a record of another layout")
			out := filepath.Join(t.TempDir(), "drained.jsonl")
			for call, run := range map[string]func() error{
				"Open": func() error {
					s, err := spool.Open(opts)
					if err == nil {
						_ = s.Close()
					}
					return err
				},
				"Inspect": func() error { _, err := spool.Inspect(opts); return err },
				"Drain":   func() error { _, err := spool.Drain(opts.Dir, out); return err },
			} {
				pinTimes(t, opts.Dir)
				before := stateOf(t, opts.Dir)
				err := run()
				if !errors.Is(err, spool.ErrForeignFile) || err.Error() != tc.want {
					t.Errorf("%s = %v\nwant ErrForeignFile, saying %s", call, err, tc.want)
				}
				if moved := changes(before, stateOf(t, opts.Dir)); len(moved) > 0 {
					t.Errorf("%s changed the directory it refused:\n%s", call, joinLines(moved))
				}
			}
			if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused drain left %s: %v", out, err)
			}
		})
	}
}

// TestANameThatIsNoSegmentsIsNotCalledAForm: a name that only resembles a
// segment's is refused whole, as any file that is not the spool's.
func TestANameThatIsNoSegmentsIsNotCalledAForm(t *testing.T) {
	for _, file := range []string{
		"0000000000000000001.seg2",
		"000000000000000000001.seg2",
		"00000000000000000001",
		"00000000000000000001.",
		"x00000000000000000001.seg2",
	} {
		t.Run(file, func(t *testing.T) {
			opts := spool.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
			writeFile(t, opts.Dir, file, "x")
			want := `spool: a file under the directory is not the spool's: "` + file + `"`
			if _, err := inspectUnchanged(t, opts); !errors.Is(err, spool.ErrForeignFile) || err.Error() != want {
				t.Errorf("Inspect = %v\nwant ErrForeignFile, saying %s", err, want)
			}
		})
	}
}
