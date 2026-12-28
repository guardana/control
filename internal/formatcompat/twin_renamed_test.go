package formatcompat

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// boxReader reads a directory of boxes and one note. A file in another form
// is refused by the form its name ends in, and one that does not begin with
// "name" by none.
func boxReader(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if form := strings.TrimPrefix(filepath.Ext(e.Name()), "."); form != "box" && form != "note" {
			return fmt.Errorf("%w: a file of the form %q", errPlantedValue, form)
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // G304: a file the test staged
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(b), "name") {
			return errPlantedLine
		}
	}
	return nil
}

// boxes is the files of a read- fixture boxReader reads.
func boxes() map[string]string {
	return map[string]string{"1.box": "name a", "2.box": "name b", "own.note": "name c", "sub.note": `name "sig":"AAAA"`}
}

// Only one file renamed to the planted form, with every byte as it was, is a
// form refusal's twin by its name, and the refusal still names the form.
func TestARenamedFileIsATwinOnlyWithEveryByteKept(t *testing.T) {
	const noTwin = `is no read- fixture with only "box2" changed`
	rename := func(files map[string]string, from, to string) {
		files[to] = files[from]
		delete(files, from)
	}
	for name, c := range map[string]struct {
		// refusal and read are the fixtures' names, refuse-form-box2 and read
		// when a case gives none.
		refusal, read string
		change        func(refused map[string]string)
		reader        func(string) error
		// want is the problem the fixtures must have, "" for none.
		want string
	}{
		"one file renamed": {change: func(f map[string]string) { rename(f, "2.box", "2.box2") }},
		"text inserted in one file, none renamed": {
			change: func(f map[string]string) { f["2.box"] = "-- box2 --\nname b\n" },
			reader: func(dir string) error {
				if err := boxReader(dir); err != nil {
					return fmt.Errorf("%w: a file of the form box2", errPlantedValue)
				}
				return nil
			},
		},
		"no file renamed": {change: func(f map[string]string) { f["2.box"] = "x" }, want: noTwin},
		"two files renamed": {
			change: func(f map[string]string) { rename(f, "1.box", "1.box2"); rename(f, "2.box", "2.box2") },
			want:   noTwin,
		},
		"a renamed file with other bytes": {
			change: func(f map[string]string) { delete(f, "2.box"); f["2.box2"] = "name d" },
			want:   noTwin,
		},
		"a renamed file with another signature": {
			change: func(f map[string]string) { delete(f, "sub.note"); f["sub.box2"] = `name "sig":"BBBB"` },
			want:   noTwin,
		},
		"another file changed beside the renamed one": {
			change: func(f map[string]string) { rename(f, "2.box", "2.box2"); f["1.box"] = "name d" },
			want:   noTwin,
		},
		"a file added beside the renamed one": {
			change: func(f map[string]string) { rename(f, "2.box", "2.box2"); f["3.box"] = "name d" },
			want:   noTwin,
		},
		"a file left out beside the renamed one": {
			change: func(f map[string]string) { rename(f, "2.box", "2.box2"); delete(f, "1.box") },
			want:   noTwin,
		},
		"a name without the form":     {change: func(f map[string]string) { rename(f, "2.box", "2.box3") }, want: noTwin},
		"a name that begins the form": {change: func(f map[string]string) { rename(f, "2.box", "2.box22") }, want: noTwin},
		"a form in place of the name": {change: func(f map[string]string) { rename(f, "2.box", "box2.tin") }, want: noTwin},
		"a renamed file of another number": {
			change: func(f map[string]string) { rename(f, "2.box", "3.box2") },
			want:   noTwin,
		},
		"a file renamed for a key": {
			refusal: "refuse-key-box2",
			change:  func(f map[string]string) { rename(f, "2.box", "2.box2") },
			want:    noTwin,
		},
		"a file renamed of a format with versions": {
			read:   "read-1.0",
			change: func(f map[string]string) { rename(f, "2.box", "2.box2") },
			want:   noTwin,
		},
		"a refusal that does not name the form": {
			change: func(f map[string]string) { rename(f, "2.box", "2.box2") },
			reader: func(dir string) error {
				if boxReader(dir) != nil {
					return errPlantedValue
				}
				return nil
			},
			want: `is refused by "planted: refused", which does not name "box2"`,
		},
		"a renamed file the reader reads": {
			change: func(f map[string]string) { rename(f, "2.box", "2.box2") },
			reader: func(string) error { return nil },
			want:   "is read, and its reader must refuse it",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			read, refusal, reader := "read", "refuse-form-box2", boxReader
			if c.read != "" {
				read = c.read
			}
			if c.refusal != "" {
				refusal = c.refusal
			}
			if c.reader != nil {
				reader = c.reader
			}
			refused := boxes()
			c.change(refused)
			lay(t, filepath.Join(dir, read), boxes())
			lay(t, filepath.Join(dir, refusal), refused)
			problems, ran := Run(dir, Reader{Read: reader})
			if ran != 2 {
				t.Errorf("%d of 2 fixtures ran", ran)
			}
			if c.want == "" {
				if len(problems) != 0 {
					t.Errorf("problems %q, want none", problems)
				}
				return
			}
			if want := refusal + ": " + c.want; !slices.Contains(problems, want) {
				t.Errorf("problems %q, want one saying %q", problems, want)
			}
		})
	}
}

// lay writes files, by their names, to the new directory dir.
func lay(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
