package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// reviewReaders are the files of this command that may import the reviews
// log: the review command, the history and the incident export's reading of
// its inputs. A review grants nothing, so no file of react, the stop lists,
// approvals, pause or a plane reads it.
var reviewReaders = []string{"findings_review.go", "findings_review_sign.go", "findings_history.go", "incident_inputs.go"}

// TestOnlyTheReviewCommandsImportTheReviewsLog parses every non-test file
// of this command and refuses an import of the reviews log or its format
// outside reviewReaders.
func TestOnlyTheReviewCommandsImportTheReviewsLog(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	importers := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if path != brand.ModulePath+"/internal/reviewlog" && !strings.HasPrefix(path, brand.ModulePath+"/internal/reviewlog/") {
				continue
			}
			importers++
			if !slices.Contains(reviewReaders, name) {
				t.Errorf("%s imports %s; only the review commands read reviews", name, path)
			}
		}
	}
	if importers == 0 {
		t.Fatal("no file imports the reviews log; the check examined nothing")
	}
}

// TestNoReactionApprovalOrPlaneCodeReachesTheReviewsLog: neither the
// reaction, the stop list, the approvals nor the operators' authority
// packages reach the reviews log, on this platform or on Windows.
func TestNoReactionApprovalOrPlaneCodeReachesTheReviewsLog(t *testing.T) {
	pkgs := []string{"internal/reaction/...", "internal/approvals/...", "internal/operators/...", "internal/gateway/...", "internal/pause/..."}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		args := []string{"list", "-deps", "-f", "{{.ImportPath}}"}
		for _, p := range pkgs {
			args = append(args, brand.ModulePath+"/"+p)
		}
		cmd := exec.Command("go", args...)
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("GOOS=%s go list -deps: %v", goos, err)
		}
		deps := strings.Fields(string(out))
		if !slices.Contains(deps, brand.ModulePath+"/internal/reaction/stoplist") || !slices.Contains(deps, brand.ModulePath+"/internal/approvals") {
			t.Fatalf("GOOS=%s: go list -deps reached %d package(s) and not the stop list and approvals; nothing was examined", goos, len(deps))
		}
		for _, dep := range deps {
			if dep == brand.ModulePath+"/internal/reviewlog" || strings.HasPrefix(dep, brand.ModulePath+"/internal/reviewlog/") {
				t.Errorf("GOOS=%s: %s is reached", goos, dep)
			}
		}
	}
}
