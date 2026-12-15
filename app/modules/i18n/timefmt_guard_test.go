package i18n

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// timeFormatFiles are the only files, relative to the repository root, that
// may call the Format and AppendFormat methods of time.Time: the shared
// date-time formatting and the log output.
var timeFormatFiles = []string{
	"app/modules/i18n/timefmt.go",
	"app/modules/output.go",
}

// guardGOOS are the systems whose build constraints select the files to check.
var guardGOOS = []string{"linux", "windows", "darwin"}

// TestTimeFormatOnlyInTimefmt type-checks main.go and every non-test Go file
// under app/ and fails for each call of time.Time's Format or AppendFormat
// outside timeFormatFiles. The files of each package are checked once per
// system in guardGOOS whose build constraints select files not checked yet;
// type errors fail the test on the host system only, since the importer
// resolves imports for the host.
func TestTimeFormatOnlyInTimefmt(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	pkgs := sourcePackages(t, root)
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "source", nil)
	parsed := map[string]*ast.File{}
	checked := map[string]bool{}
	found := map[string]bool{}

	systems := append([]string{runtime.GOOS}, guardGOOS...)
	for i, goos := range systems {
		if i > 0 && goos == runtime.GOOS {
			continue
		}
		ctx := build.Default
		ctx.GOOS = goos
		for _, dir := range sortedKeys(pkgs) {
			var files []*ast.File
			var paths []string
			fresh := false
			for _, path := range pkgs[dir] {
				if ok, err := ctx.MatchFile(dir, filepath.Base(path)); err != nil {
					t.Fatal(err)
				} else if !ok {
					continue
				}
				f, ok := parsed[path]
				if !ok {
					if f, err = parser.ParseFile(fset, path, nil, parser.SkipObjectResolution); err != nil {
						t.Fatal(err)
					}
					parsed[path] = f
				}
				fresh = fresh || !checked[path]
				files = append(files, f)
				paths = append(paths, path)
			}
			if !fresh {
				continue
			}
			info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
			var typeErrs []error
			conf := types.Config{Importer: imp, Error: func(err error) { typeErrs = append(typeErrs, err) }}
			_, _ = conf.Check(dir, fset, files, info)
			if goos == runtime.GOOS && len(typeErrs) > 0 {
				t.Fatalf("type-checking %s failed, so calls could be missed: %v", dir, typeErrs)
			}
			for expr, sel := range info.Selections {
				if !isTimeFormat(sel) {
					continue
				}
				pos := fset.Position(expr.Sel.Pos())
				rel, err := filepath.Rel(root, pos.Filename)
				if err != nil {
					t.Fatal(err)
				}
				if rel = filepath.ToSlash(rel); !slices.Contains(timeFormatFiles, rel) {
					found[rel+":"+strconv.Itoa(pos.Line)+": "+sel.Obj().Name()] = true
				}
			}
			for _, p := range paths {
				checked[p] = true
			}
		}
	}
	for _, f := range sortedKeys(found) {
		t.Errorf("%s of time.Time outside %s; use app/modules/i18n/timefmt.go", f, strings.Join(timeFormatFiles, " and "))
	}
}

// sourcePackages returns the non-test Go files of the package at root (main.go
// and its siblings) and of every package under root/app, by directory.
// Directories named testdata or starting with "." or "_" are skipped, as the
// go command does.
func sourcePackages(t *testing.T, root string) map[string][]string {
	t.Helper()
	pkgs := map[string][]string{}
	add := func(path string) {
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			pkgs[filepath.Dir(path)] = append(pkgs[filepath.Dir(path)], path)
		}
	}
	entries, err := filepath.Glob(filepath.Join(root, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		add(e)
	}
	err = filepath.WalkDir(filepath.Join(root, "app"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			return nil
		}
		add(path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs[root]) == 0 {
		t.Fatalf("no Go files in %s", root)
	}
	return pkgs
}

// isTimeFormat reports whether sel selects the Format or AppendFormat method
// of time.Time, directly, through a pointer or through an embedded field.
func isTimeFormat(sel *types.Selection) bool {
	fn, ok := sel.Obj().(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "time" || (fn.Name() != "Format" && fn.Name() != "AppendFormat") {
		return false
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return false
	}
	typ := recv.Type()
	if p, ok := typ.(*types.Pointer); ok {
		typ = p.Elem()
	}
	named, ok := typ.(*types.Named)
	return ok && named.Obj().Name() == "Time"
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
