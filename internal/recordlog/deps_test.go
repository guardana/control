package recordlog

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

// kindTree is the kind a port package must not reach.
const kindTree = "/internal/segmentlog"

// refusedImports are the packages that would hand a consumer files: the port
// names no file-system type.
var refusedImports = []string{"os", "io/fs", "io/ioutil", "path/filepath", "syscall", "golang.org/x/sys/unix"}

// TestThePortImportsNoFileSystemTypes: no Go file of the package, whatever
// its build constraints, imports a package of file-system types or the kind.
func TestThePortImportsNoFileSystemTypes(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		read++
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if refusedImport(path) {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	// A glob that found only tests examined nothing, and would pass.
	if read < 3 {
		t.Fatalf("read the imports of %d production file(s); the package has more", read)
	}
}

func refusedImport(path string) bool {
	return slices.Contains(refusedImports, path) || path == brand.ModulePath+kindTree ||
		strings.HasPrefix(path, brand.ModulePath+kindTree+"/")
}

// TestThePortReachesNoKind: no package the port depends on, on this platform
// or on windows, is the kind.
func TestThePortReachesNoKind(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("GOOS=%s go list -deps: %v", goos, err)
		}
		deps := strings.Fields(string(out))
		// A listing that does not reach the package itself examined some
		// other package, and would pass whatever it found.
		if !slices.Contains(deps, brand.ModulePath+"/internal/recordlog") {
			t.Fatalf("GOOS=%s: go list -deps reached %d package(s), not this one; nothing was examined", goos, len(deps))
		}
		for _, dep := range deps {
			if dep == brand.ModulePath+kindTree || strings.HasPrefix(dep, brand.ModulePath+kindTree+"/") {
				t.Errorf("GOOS=%s: the port reaches %s", goos, dep)
			}
		}
	}
}

// TestTheImportCheckRefusesEachPackage: each refused package and the kind are
// refused, and the packages the port does import are not, so the check above
// can fail.
func TestTheImportCheckRefusesEachPackage(t *testing.T) {
	for _, path := range append(slices.Clone(refusedImports), brand.ModulePath+kindTree, brand.ModulePath+kindTree+"/x") {
		if !refusedImport(path) {
			t.Errorf("%s is not refused", path)
		}
	}
	for _, path := range []string{"io", "context", "time", "crypto/sha256", brand.ModulePath + "/internal/brand", "osx"} {
		if refusedImport(path) {
			t.Errorf("%s is refused", path)
		}
	}
}
