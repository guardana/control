package noticepost

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testCredential is a credential no refusal may quote.
const testCredential = "Bearer test-credential-not-real-0042"

func mustDo(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// ownerDir is a fresh directory only this account may enter.
func ownerDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "d")
	mustDo(t, os.Mkdir(dir, 0o700))
	return dir
}

// TestACredentialFileIsJudgedBeforeItIsRead: an owner-only file is read
// with one line ending off; a link to it, a file the group or others may
// read, an empty one and one past the bound are refused without their content.
func TestACredentialFileIsJudgedBeforeItIsRead(t *testing.T) {
	dir := ownerDir(t)
	write := func(name, body string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		mustDo(t, os.WriteFile(path, []byte(body), 0o600))
		mustDo(t, os.Chmod(path, mode))
		return path
	}
	good := write("good", testCredential+"\r\n", 0o600)
	if got, err := ReadCredential(good); err != nil || string(got) != testCredential {
		t.Fatalf("ReadCredential(owner-only) = %q, %v", got, err)
	}
	link := filepath.Join(dir, "link")
	mustDo(t, os.Symlink(good, link))
	if _, err := ReadCredential(link); !errors.Is(err, ErrCredential) || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("a link to the credential: %v, want it refused as a link", err)
	}
	atBound := write("at-bound", strings.Repeat("c", 4096), 0o600)
	if _, err := ReadCredential(atBound); err != nil {
		t.Errorf("a credential of 4096 bytes: %v", err)
	}
	for name, path := range map[string]string{
		"a link":                  link,
		"group-readable":          write("group", testCredential, 0o640),
		"readable by others":      write("others", testCredential, 0o604),
		"empty":                   write("empty", "\n", 0o600),
		"one byte past the bound": write("past", strings.Repeat("c", 4097), 0o600),
		"missing":                 filepath.Join(dir, "none"),
	} {
		_, err := ReadCredential(path)
		if !errors.Is(err, ErrCredential) || strings.Contains(err.Error(), "test-credential") {
			t.Errorf("%s: ReadCredential = %v, want ErrCredential without the content", name, err)
		}
	}
}

// TestACredentialOf4096BytesIsReadAnd4097Refused spells the bound apart from
// the constant.
func TestACredentialOf4096BytesIsReadAnd4097Refused(t *testing.T) {
	path := filepath.Join(ownerDir(t), "credential")
	mustDo(t, os.WriteFile(path, []byte(strings.Repeat("c", 4096)), 0o600))
	if got, err := ReadCredential(path); err != nil || len(got) != 4096 {
		t.Errorf("a file of 4096 bytes is read as %d bytes, %v", len(got), err)
	}
	mustDo(t, os.WriteFile(path, []byte(strings.Repeat("c", 4097)), 0o600))
	if _, err := ReadCredential(path); !errors.Is(err, ErrCredential) {
		t.Errorf("a file of 4097 bytes: %v, want ErrCredential", err)
	}
}
