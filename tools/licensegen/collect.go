package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// stdlibName is the name of the Go distribution in approved.json and in the
// notices.
const stdlibName = "Go (runtime and standard library)"

// releaseTargets are the GOOS and GOARCH pairs of the release.
var releaseTargets = [][2]string{
	{"windows", "amd64"}, {"windows", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"darwin", "amd64"}, {"darwin", "arm64"},
}

// assetSources maps the source directories (relative to the frontend
// directory) of the assets in the bundle to the npm packages they are copied
// from. requireFont marks a directory that must provide at least one .woff2.
var assetSources = []struct {
	dir, pkg    string
	requireFont bool
}{
	{"src/assets/fonts/material-icons/", "@material-design-icons/font", true},
}

// dependency is one third-party component found in the release or in the
// tests and build.
type dependency struct {
	ecosystem string
	name      string
	// scope is dist, test (Go modules used only by tests), build (npm
	// packages that are installed but not in the bundle, and pypi packages
	// that only the development tools of a script need) or script (pypi
	// packages that a script needs to run).
	scope string
	// dir is the root directory of the module or package; for a pypi
	// package, the requirements file that pins it.
	dir string
	// version is the version that the requirements files pin (pypi).
	version string
	// files are the license files, sorted by path.
	files []licenseFile
	// declared is the license field of package.json (npm and assets).
	declared string
}

// licenseFile is one license file of a dependency.
type licenseFile struct {
	// path is relative to the root of the dependency, with "/".
	path string
	data []byte
}

// key returns the key of the entry that covers d.
func (d *dependency) key() entryKey { return entryKey{d.ecosystem, d.name} }

// isLicenseFile reports whether name is the name of a license file:
// LICENSE*, LICENCE*, COPYING*, NOTICE* or PATENTS*, in any case.
func isLicenseFile(name string) bool {
	upper := strings.ToUpper(name)
	for _, prefix := range []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// isNoticeFile reports whether p names a NOTICE file.
func isNoticeFile(p string) bool {
	return strings.HasPrefix(strings.ToUpper(path.Base(p)), "NOTICE")
}

// collectLicenseFiles returns the license files of root found in each of the
// directories subdirs (relative to root, with "/"; "" is root) and in every
// directory between them and root.
func collectLicenseFiles(root string, subdirs []string) ([]licenseFile, error) {
	found := map[string][]byte{}
	visited := map[string]bool{}
	for _, sub := range subdirs {
		sub = path.Clean("/" + sub)[1:]
		for d := sub; ; d = path.Dir(d) {
			if d == "." || d == "/" {
				d = ""
			}
			if !visited[d] {
				visited[d] = true
				if err := readLicenseFiles(root, d, found); err != nil {
					return nil, err
				}
			}
			if d == "" {
				break
			}
		}
	}
	files := make([]licenseFile, 0, len(found))
	for p, data := range found {
		files = append(files, licenseFile{path: p, data: data})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files, nil
}

// readLicenseFiles adds the license files directly in the directory dir of
// root to found.
func readLicenseFiles(root, dir string, found map[string][]byte) error {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !isLicenseFile(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), e.Name()))
		if err != nil {
			return err
		}
		found[path.Join(dir, e.Name())] = data
	}
	return nil
}

// goRunner runs the go command with the extra environment env and returns
// its standard output.
type goRunner func(env []string, args ...string) ([]byte, error)

// runGo runs the go command found in PATH in dir.
func runGo(dir string) goRunner {
	return func(env []string, args ...string) ([]byte, error) {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
}

// goPackage is the part of the go list -json output that is used.
type goPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *struct {
		Path string
		Dir  string
		Main bool
	}
	Error *struct{ Err string }
}

// goModule is a module and the directories of its packages in a listing.
type goModule struct {
	dir     string
	pkgDirs map[string]bool
}

// parseGoList adds the non-standard packages of the go list -json output out
// to modules, by module path. An error of a package of the main module about
// an embed pattern without files (a frontend that is not built yet, or a
// license text that is not generated yet) is ignored; any other package
// error is returned.
func parseGoList(out []byte, modules map[string]*goModule) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("go list output: %w", err)
		}
		if p.Error != nil {
			if p.Module != nil && p.Module.Main && strings.Contains(p.Error.Err, "no matching files found") {
				continue
			}
			return fmt.Errorf("go list: %s: %s", p.ImportPath, p.Error.Err)
		}
		if p.Standard || p.Module == nil || p.Module.Main {
			continue
		}
		m := modules[p.Module.Path]
		if m == nil {
			m = &goModule{dir: p.Module.Dir, pkgDirs: map[string]bool{}}
			modules[p.Module.Path] = m
		}
		m.pkgDirs[p.Dir] = true
	}
}

// goDependencies returns the Go standard library, the modules linked into
// the release binaries (scope dist) and the modules used only by the tests
// and the tools of go.mod (scope test).
func goDependencies(goCmd goRunner) ([]*dependency, error) {
	goroot, err := goCmd(nil, "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	stdDir := strings.TrimSpace(string(goroot))
	stdFiles, err := collectFiles(stdDir, []string{"LICENSE", "PATENTS"})
	if err != nil {
		return nil, fmt.Errorf("license files of the Go distribution: %w", err)
	}
	deps := []*dependency{{ecosystem: ecosystemGoStdlib, name: stdlibName, scope: scopeDist, dir: stdDir, files: stdFiles}}

	dist := map[string]*goModule{}
	for _, t := range releaseTargets {
		out, err := goCmd([]string{"CGO_ENABLED=0", "GOOS=" + t[0], "GOARCH=" + t[1]}, "list", "-e", "-deps", "-json", ".")
		if err != nil {
			return nil, err
		}
		if err := parseGoList(out, dist); err != nil {
			return nil, err
		}
	}

	patterns := []string{"./..."}
	modJSON, err := goCmd(nil, "mod", "edit", "-json")
	if err != nil {
		return nil, err
	}
	var mod struct{ Tool []struct{ Path string } }
	if err := json.Unmarshal(modJSON, &mod); err != nil {
		return nil, fmt.Errorf("go mod edit -json: %w", err)
	}
	if len(mod.Tool) > 0 {
		patterns = append(patterns, "tool")
	}
	test := map[string]*goModule{}
	out, err := goCmd(nil, append([]string{"list", "-e", "-deps", "-test", "-json"}, patterns...)...)
	if err != nil {
		return nil, err
	}
	if err := parseGoList(out, test); err != nil {
		return nil, err
	}

	for _, set := range []struct {
		scope   string
		modules map[string]*goModule
	}{{scopeDist, dist}, {scopeTest, test}} {
		for modPath, m := range set.modules {
			if set.scope == scopeTest && dist[modPath] != nil {
				continue
			}
			var subdirs []string
			for d := range m.pkgDirs {
				rel, err := filepath.Rel(m.dir, d)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					return nil, fmt.Errorf("%s: package directory %s is outside the module", modPath, d)
				}
				subdirs = append(subdirs, filepath.ToSlash(rel))
			}
			files, err := collectLicenseFiles(m.dir, subdirs)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", modPath, err)
			}
			deps = append(deps, &dependency{ecosystem: ecosystemGo, name: modPath, scope: set.scope, dir: m.dir, files: files})
		}
	}
	return deps, nil
}

// collectFiles reads the files names of dir that exist.
func collectFiles(dir string, names []string) ([]licenseFile, error) {
	var files []licenseFile
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, licenseFile{path: name, data: data})
	}
	return files, nil
}

// bundleReport is the report that the frontend build writes: the packages
// with modules in the bundle and the assets copied from tracked directories.
type bundleReport struct {
	Packages []struct {
		Dir        string   `json:"dir"`
		ModuleDirs []string `json:"moduleDirs"`
	} `json:"packages"`
	Assets []struct {
		File   string `json:"file"`
		Source string `json:"source"`
	} `json:"assets"`
}

// packageJSON is the part of a package.json that is used.
type packageJSON struct {
	Name     string          `json:"name"`
	License  json.RawMessage `json:"license"`
	Licenses json.RawMessage `json:"licenses"`
}

// readPackageJSON reads the package.json of the package directory dir.
func readPackageJSON(dir string) (*packageJSON, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var p packageJSON
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "package.json"), err)
	}
	return &p, nil
}

// declaredLicense returns the license that p declares: the license field
// (a string or an object with a type), or the types of the licenses array
// joined with OR. It is "" when p declares none.
func (p *packageJSON) declaredLicense() string {
	var s string
	if json.Unmarshal(p.License, &s) == nil && s != "" {
		return s
	}
	var obj struct{ Type string }
	if json.Unmarshal(p.License, &obj) == nil && obj.Type != "" {
		return obj.Type
	}
	var list []json.RawMessage
	if json.Unmarshal(p.Licenses, &list) != nil {
		return ""
	}
	var types []string
	for _, item := range list {
		if json.Unmarshal(item, &s) == nil && s != "" {
			types = append(types, s)
		} else if json.Unmarshal(item, &obj) == nil && obj.Type != "" {
			types = append(types, obj.Type)
		}
	}
	return strings.Join(types, " OR ")
}

// relativeSlashPath checks that p is a relative path with "/" that stays
// inside its base directory.
func relativeSlashPath(p string) error {
	if p == "" {
		return nil
	}
	if strings.Contains(p, "\\") || path.IsAbs(p) || path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("%q is not a relative path inside its directory", p)
	}
	return nil
}

// npmDependencies returns the npm packages in the bundle and the packages of
// alwaysInclude (scope dist), and the assets of the bundle (ecosystem asset)
// from the report at reportPath. frontendDir is the directory of
// package.json and node_modules.
func npmDependencies(frontendDir, reportPath string, alwaysInclude []string) ([]*dependency, error) {
	b, err := os.ReadFile(reportPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s is missing; build the frontend first (cd frontend && yarn build)", filepath.ToSlash(reportPath))
	}
	if err != nil {
		return nil, err
	}
	var report bundleReport
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.ToSlash(reportPath), err)
	}

	byName := map[string]*dependency{}
	subdirs := map[string][]string{}
	add := func(dir string, moduleDirs []string) error {
		if err := relativeSlashPath(dir); err != nil || !strings.HasPrefix(dir, "node_modules/") {
			return fmt.Errorf("package directory %q is not under node_modules", dir)
		}
		abs := filepath.Join(frontendDir, filepath.FromSlash(dir))
		p, err := readPackageJSON(abs)
		if err != nil {
			return err
		}
		if p.Name == "" {
			return fmt.Errorf("%s/package.json has no name", dir)
		}
		if d := byName[p.Name]; d != nil && d.dir != abs {
			return fmt.Errorf("two copies of %s are in the bundle: %s and %s", p.Name, d.dir, abs)
		}
		if byName[p.Name] == nil {
			byName[p.Name] = &dependency{ecosystem: ecosystemNpm, name: p.Name, scope: scopeDist, dir: abs, declared: p.declaredLicense()}
		}
		for _, m := range moduleDirs {
			if err := relativeSlashPath(m); err != nil {
				return fmt.Errorf("%s: module directory: %w", dir, err)
			}
		}
		subdirs[p.Name] = append(subdirs[p.Name], moduleDirs...)
		return nil
	}
	for _, p := range report.Packages {
		if err := add(p.Dir, p.ModuleDirs); err != nil {
			return nil, err
		}
	}
	for _, name := range alwaysInclude {
		if byName[name] != nil {
			subdirs[name] = append(subdirs[name], "")
			continue
		}
		if _, err := os.Stat(filepath.Join(frontendDir, "node_modules", filepath.FromSlash(name), "package.json")); err != nil {
			return nil, fmt.Errorf("always_include package %s is not installed: %w", name, err)
		}
		if err := add("node_modules/"+name, []string{""}); err != nil {
			return nil, err
		}
	}

	assets := map[string]int{}
	for _, a := range report.Assets {
		matched := false
		for _, src := range assetSources {
			if strings.HasPrefix(a.Source, src.dir) {
				matched = true
				if !src.requireFont || strings.HasSuffix(a.File, ".woff2") {
					assets[src.pkg]++
				}
			}
		}
		if !matched {
			return nil, fmt.Errorf("asset %s comes from %s, which is not a known asset directory", a.File, a.Source)
		}
	}
	var deps []*dependency
	for _, src := range assetSources {
		if src.requireFont && assets[src.pkg] == 0 {
			return nil, fmt.Errorf("the bundle has no .woff2 font from frontend/%s", src.dir)
		}
		if assets[src.pkg] == 0 {
			continue
		}
		dir := filepath.Join(frontendDir, "node_modules", filepath.FromSlash(src.pkg))
		p, err := readPackageJSON(dir)
		if err != nil {
			return nil, err
		}
		files, err := collectLicenseFiles(dir, []string{""})
		if err != nil {
			return nil, err
		}
		deps = append(deps, &dependency{ecosystem: ecosystemAsset, name: src.pkg, scope: scopeDist, dir: dir, files: files, declared: p.declaredLicense()})
	}

	for name, d := range byName {
		files, err := collectLicenseFiles(d.dir, subdirs[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		d.files = files
		deps = append(deps, d)
	}
	return deps, nil
}

// installedPackage is a package found under node_modules.
type installedPackage struct {
	name     string
	dir      string
	declared string
}

// installedPackages returns every package under the node_modules directory
// nodeModules, including scoped and nested packages.
func installedPackages(nodeModules string) ([]installedPackage, error) {
	var pkgs []installedPackage
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || !e.IsDir() {
				continue
			}
			if strings.HasPrefix(name, "@") {
				if err := walk(filepath.Join(dir, name)); err != nil {
					return err
				}
				continue
			}
			pkgDir := filepath.Join(dir, name)
			p, err := readPackageJSON(pkgDir)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			pkgs = append(pkgs, installedPackage{name: p.Name, dir: pkgDir, declared: p.declaredLicense()})
			if err := walk(filepath.Join(pkgDir, "node_modules")); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(nodeModules)
	return pkgs, err
}

// Requirements files of the Python scripts, in each directory below
// scripts/. A package of requirementsFile has scope script; a package that
// only requirementsDevFile adds has scope build.
const (
	requirementsFile    = "requirements.txt"
	requirementsDevFile = "requirements-dev.txt"
)

// pinnedRequirement matches a requirement that pins one version: a project
// name, "==" and a version.
var pinnedRequirement = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)==([0-9A-Za-z][0-9A-Za-z.+!_-]*)$`)

// pypiNameSeparators are the runs of characters that a normalized project
// name replaces with "-".
var pypiNameSeparators = regexp.MustCompile(`[-_.]+`)

// pythonDependencies returns the pypi packages that the requirements files
// of the directories below scriptsDir pin, each once, with scope script
// when a requirementsFile pins it and build otherwise. Every requirement
// must pin one version with "==", and all files must pin the same version
// of a package.
func pythonDependencies(scriptsDir string) ([]*dependency, error) {
	byName := map[string]*dependency{}
	var deps []*dependency
	for _, f := range []struct{ name, scope string }{{requirementsFile, scopeScript}, {requirementsDevFile, scopeBuild}} {
		files, err := filepath.Glob(filepath.Join(scriptsDir, "*", f.name))
		if err != nil {
			return nil, err
		}
		sort.Strings(files)
		for _, file := range files {
			pins, err := readRequirements(file)
			if err != nil {
				return nil, err
			}
			for _, pin := range pins {
				if d := byName[pin.name]; d != nil {
					if d.version != pin.version {
						return nil, fmt.Errorf("pypi %s is pinned to %s in %s and to %s in %s", pin.name, d.version, d.dir, pin.version, file)
					}
					continue
				}
				d := &dependency{ecosystem: ecosystemPypi, name: pin.name, version: pin.version, scope: f.scope, dir: file}
				byName[pin.name] = d
				deps = append(deps, d)
			}
		}
	}
	return deps, nil
}

// pypiPin is a package and the version that a requirements file pins.
type pypiPin struct{ name, version string }

// readRequirements returns the packages that the requirements file at path
// pins, with their names normalized (lower case, each run of "-", "_" and
// "." as "-"). A line ending in a backslash continues on the next one;
// comments, empty lines and option lines (such as -r and --hash) are
// skipped, and so are the options after a requirement.
func readRequirements(path string) ([]pypiPin, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\\\n", " ")
	var pins []pypiPin
	for line := range strings.SplitSeq(text, "\n") {
		if i := strings.Index(line, "#"); i >= 0 && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "-") {
			continue
		}
		m := pinnedRequirement.FindStringSubmatch(fields[0])
		if m == nil {
			return nil, fmt.Errorf("%s: %q does not pin one version with ==", path, fields[0])
		}
		pins = append(pins, pypiPin{name: strings.ToLower(pypiNameSeparators.ReplaceAllString(m[1], "-")), version: m[2]})
	}
	return pins, nil
}
