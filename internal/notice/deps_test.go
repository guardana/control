package notice

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// TestTheReaderReachesNoApprovalStore: a program that reads a notice and
// posts it, through this package and the two beside it, links no code that files, signs or judges an approval's answer.
// Each platform's files are listed: an import only a file for another
// platform carries would escape a listing of this one.
func TestTheReaderReachesNoApprovalStore(t *testing.T) {
	for dir, uses := range map[string]string{
		".":             brand.ModulePath + "/internal/policy/strictjson",
		"../approvalid": "fmt",
		"../noticepost": brand.ModulePath + "/internal/files",
	} {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", dir) //nolint:gosec // G204: the directories spelled above
			cmd.Env = append(os.Environ(), "GOOS="+goos)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("GOOS=%s go list -deps %s: %v", goos, dir, err)
			}
			deps := strings.Fields(string(out))
			if !slices.Contains(deps, uses) {
				t.Fatalf("GOOS=%s: go list -deps %s reached %d package(s) and not %s; nothing was examined", goos, dir, len(deps), uses)
			}
			for _, dep := range deps {
				if answersAnApproval(dep) {
					t.Errorf("GOOS=%s: %s reaches %s", goos, dir, dep)
				}
			}
		}
	}
}

func answersAnApproval(dep string) bool {
	for _, tree := range []string{"/internal/approvals", "/internal/operators", "/internal/policykey", "/internal/trust", "/internal/pause", "/internal/reaction", "/internal/gateway"} {
		if dep == brand.ModulePath+tree || strings.HasPrefix(dep, brand.ModulePath+tree+"/") {
			return true
		}
	}
	return false
}
