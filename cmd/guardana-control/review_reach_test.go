package main

import (
	"fmt"
	"go/ast"
	goimporter "go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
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
// log: the review command and the history. A review grants nothing, so no
// file of react, the stop lists, approvals, pause or a plane reads it.
var reviewReaders = []string{"findings_review.go", "findings_review_sign.go", "findings_history.go"}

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

// reachRoots are the prefixes of the files of this command whose code may
// not reach a review: react, the stop lists, approvals, and the plane's
// pause, routes, runs and supervise.
var reachRoots = []string{"react", "stops", "approvals", "pause", "route", "runs", "supervise"}

func isReachRoot(name string) bool {
	return slices.ContainsFunc(reachRoots, func(p string) bool { return strings.HasPrefix(name, p) })
}

func isReviewsLog(path string) bool {
	return path == brand.ModulePath+"/internal/reviewlog" || strings.HasPrefix(path, brand.ModulePath+"/internal/reviewlog/")
}

// exportData maps every package this command imports, directly or not, to
// the export data the go command built for it.
func exportData(t *testing.T) map[string]string {
	t.Helper()
	out, err := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", ".").Output()
	if err != nil {
		t.Fatalf("go list -export: %v", err)
	}
	export := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if path, file, ok := strings.Cut(line, "\t"); ok && file != "" {
			export[path] = file
		}
	}
	if export[brand.ModulePath+"/internal/reviewlog"] == "" {
		t.Fatal("go list named no export data for the reviews log, so nothing would be checked")
	}
	return export
}

// checkMain type-checks srcs, file names to sources, as package main.
func checkMain(export map[string]string, srcs map[string]string) (*token.FileSet, map[string]*ast.File, *types.Info, *types.Package, error) {
	fset := token.NewFileSet()
	imp := goimporter.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := export[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file) //nolint:gosec // G304: a file the go command named
	})
	files := map[string]*ast.File{}
	var list []*ast.File
	for _, name := range slices.Sorted(maps.Keys(srcs)) {
		f, err := parser.ParseFile(fset, name, srcs[name], parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		files[name], list = f, append(list, f)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
	pkg, err := (&types.Config{Importer: imp}).Check("main", fset, list, info)
	return fset, files, info, pkg, err
}

// declaration is one top-level declaration of a file.
type declaration struct {
	file     string
	pos, end token.Pos
	node     ast.Decl
}

// reviewReach follows, from every top-level declaration of a reach root's
// file, the package's own objects each declaration uses, and returns each
// path that ends in a declaration of a review file or in a use of the
// reviews log. A call through an interface or a function value is followed
// only to where the value is made.
func reviewReach(fset *token.FileSet, files map[string]*ast.File, info *types.Info, pkg *types.Package) []string {
	decls := topDeclarations(files)
	edges, logUse := useGraph(decls, info, pkg)
	from := make([]int, len(decls))
	var queue []int
	for i, d := range decls {
		from[i] = -2
		if isReachRoot(d.file) {
			from[i], queue = -1, append(queue, i)
		}
	}
	var found []string
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		if slices.Contains(reviewReaders, decls[i].file) || logUse[i] != "" {
			found = append(found, reachPath(fset, decls, from, i, logUse[i]))
			continue
		}
		for _, j := range edges[i] {
			if from[j] == -2 {
				from[j], queue = i, append(queue, j)
			}
		}
	}
	slices.Sort(found)
	return found
}

// topDeclarations is every top-level declaration of files, in order of
// position.
func topDeclarations(files map[string]*ast.File) []declaration {
	var decls []declaration
	for name, f := range files {
		for _, d := range f.Decls {
			decls = append(decls, declaration{file: name, pos: d.Pos(), end: d.End(), node: d})
		}
	}
	slices.SortFunc(decls, func(a, b declaration) int { return int(a.pos - b.pos) })
	return decls
}

// useGraph is, for each of decls, the other declarations of pkg whose
// objects it uses, and an object of the reviews log it uses, if any.
func useGraph(decls []declaration, info *types.Info, pkg *types.Package) ([][]int, []string) {
	declOf := func(pos token.Pos) int {
		return slices.IndexFunc(decls, func(d declaration) bool { return d.pos <= pos && pos < d.end })
	}
	edges := make([][]int, len(decls))
	logUse := make([]string, len(decls))
	for i, d := range decls {
		ast.Inspect(d.node, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || info.Uses[id] == nil || info.Uses[id].Pkg() == nil {
				return true
			}
			obj := info.Uses[id]
			switch {
			case isReviewsLog(obj.Pkg().Path()):
				logUse[i] = obj.Pkg().Path() + "." + obj.Name()
			case obj.Pkg() == pkg:
				if j := declOf(obj.Pos()); j >= 0 && j != i {
					edges[i] = append(edges[i], j)
				}
			}
			return true
		})
	}
	return edges, logUse
}

func reachPath(fset *token.FileSet, decls []declaration, from []int, i int, use string) string {
	var hops []string
	for ; i >= 0; i = from[i] {
		hops = append([]string{fset.Position(decls[i].pos).String()}, hops...)
	}
	if use != "" {
		hops = append(hops, use)
	}
	return strings.Join(hops, " -> ")
}

// TestNoReachRootUsesTheReviewCode type-checks this command as this
// platform builds it and refuses any code of react, the stop lists,
// approvals, pause, routes, runs or supervise that uses, through any chain
// of the command's own declarations, a declaration of a review file or the
// reviews log.
func TestNoReachRootUsesTheReviewCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", "{{join .GoFiles \"\\n\"}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	srcs := map[string]string{}
	roots := 0
	for _, name := range strings.Fields(string(out)) {
		raw, err := os.ReadFile(name) //nolint:gosec // G304: a file of this package the go command named
		if err != nil {
			t.Fatal(err)
		}
		srcs[name] = string(raw)
		if isReachRoot(name) {
			roots++
		}
	}
	for _, name := range reviewReaders {
		if _, ok := srcs[name]; !ok {
			t.Fatalf("%s is not a file of this command; the review files named are stale", name)
		}
	}
	if roots < len(reachRoots) {
		t.Fatalf("%d file(s) of this command are reach roots, fewer than the %d prefixes; nothing would be examined", roots, len(reachRoots))
	}
	fset, files, info, pkg, err := checkMain(exportData(t), srcs)
	if err != nil {
		t.Fatalf("type-checking this command: %v", err)
	}
	for _, path := range reviewReach(fset, files, info, pkg) {
		t.Errorf("a reach root reaches the review code: %s", path)
	}
}

// TestTheReachCheckFollowsUsesNotImports plants a react file that imports
// nothing of the reviews log and calls a helper that calls into the history
// file, one helper of which uses the reviews log and one nothing; the check
// finds either path, and none once the chain is cut.
func TestTheReachCheckFollowsUsesNotImports(t *testing.T) {
	export := exportData(t)
	history := "package main\n\nimport \"" + brand.ModulePath + "/internal/reviewlog\"\n\nfunc historyKind() string { return reviewlog.LogKind }\n" +
		"\nfunc historyLabel() string { return \"history\" }\n"
	for name, c := range map[string]struct {
		shared string
		want   bool
	}{
		"a chain through a shared helper": {"package main\n\nfunc shared() string { return historyKind() }\n", true},
		"a helper of a review file":       {"package main\n\nfunc shared() string { return historyLabel() }\n", true},
		"no chain":                        {"package main\n\nfunc shared() string { return \"shared\" }\n", false},
	} {
		srcs := map[string]string{
			"findings_history.go": history,
			"util.go":             c.shared,
			"react.go":            "package main\n\nfunc reactLabel() string { return shared() }\n",
			"main.go":             "package main\n\nfunc main() { _, _ = historyKind(), historyLabel() }\n",
		}
		fset, files, info, pkg, err := checkMain(export, srcs)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found := reviewReach(fset, files, info, pkg)
		if c.want && (len(found) != 1 || !strings.HasPrefix(found[0], "react.go:3:1 -> util.go:3:1 -> findings_history.go:")) {
			t.Errorf("%s: found %q, want the path from react.go through util.go into findings_history.go", name, found)
		}
		if !c.want && len(found) != 0 {
			t.Errorf("%s: found %q, want none", name, found)
		}
	}
}
