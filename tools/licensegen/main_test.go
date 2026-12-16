package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// writeTree creates the files of tree (slash paths to contents) under dir.
func writeTree(t *testing.T, dir string, tree map[string]string) {
	t.Helper()
	for p, content := range tree {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// paths returns the paths of files.
func paths(files []licenseFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.path)
	}
	return out
}

func TestParseExpression(t *testing.T) {
	allowed := []string{"MIT", "BSD-3-Clause", "LicenseRef-Public-Domain"}
	for _, c := range []struct {
		expr      string
		ids       []string
		satisfied bool
	}{
		{"MIT", []string{"MIT"}, true},
		{"mit", []string{"mit"}, true},
		{"MPL-2.0", []string{"MPL-2.0"}, false},
		{"MIT AND BSD-3-Clause", []string{"MIT", "BSD-3-Clause"}, true},
		{"MIT AND MPL-2.0", []string{"MIT", "MPL-2.0"}, false},
		{"MPL-2.0 OR MIT", []string{"MPL-2.0", "MIT"}, true},
		{"MPL-2.0 OR MIT AND Unlicense", []string{"MPL-2.0", "MIT", "Unlicense"}, false},
		{"(MPL-2.0 OR MIT) AND LicenseRef-Public-Domain", []string{"MPL-2.0", "MIT", "LicenseRef-Public-Domain"}, true},
	} {
		e, err := parseExpression(c.expr)
		if err != nil {
			t.Errorf("parseExpression(%q): %v", c.expr, err)
			continue
		}
		if got := e.ids(); !reflect.DeepEqual(got, c.ids) {
			t.Errorf("%q ids = %v, want %v", c.expr, got, c.ids)
		}
		if got := e.satisfiedBy(allowed); got != c.satisfied {
			t.Errorf("%q satisfied = %v, want %v", c.expr, got, c.satisfied)
		}
	}
	for _, bad := range []string{"", "MIT AND", "AND MIT", "(MIT", "MIT)", "MIT OR (BSD-3-Clause", "Apache-2.0 WITH LLVM-exception", "MIT/X11", "MIT BSD-3-Clause"} {
		if _, err := parseExpression(bad); err == nil {
			t.Errorf("parseExpression(%q) succeeded", bad)
		}
	}
}

func TestDeniedIDs(t *testing.T) {
	deny := []string{"GPL-*", "LGPL-*", "CC-BY-NC-*", "JSON"}
	got := deniedIDs([]string{"MIT", "GPL-2.0-only", "gpl-3.0", "LGPL-2.1", "CC-BY-4.0", "CC-BY-NC-4.0", "JSON", "json", "JSON-x", "GPL"}, deny)
	want := []string{"GPL-2.0-only", "gpl-3.0", "LGPL-2.1", "CC-BY-NC-4.0", "JSON", "json"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deniedIDs = %v, want %v", got, want)
	}
	if got := looseIDs("(MIT OR GPL-3.0) and Apache-2.0 WITH LLVM-exception"); !reflect.DeepEqual(got, []string{"MIT", "GPL-3.0", "Apache-2.0", "LLVM-exception"}) {
		t.Errorf("looseIDs = %v", got)
	}
}

// validApproved returns an approved.json content with the given entries.
func validApproved(entries ...entry) *approved {
	return &approved{
		DistLicenses: []string{"MIT", "BSD-3-Clause", "Apache-2.0"},
		DenyLicenses: []string{"GPL-*", "JSON"},
		Entries:      entries,
	}
}

const hashA = "0000000000000000000000000000000000000000000000000000000000000000"

func TestApprovedValidate(t *testing.T) {
	ok := entry{Ecosystem: ecosystemGo, Name: "example.com/m", License: "MIT", Scope: scopeDist, Files: []fileHash{{"LICENSE", hashA}}, Reviewed: "2026-12-15"}
	if err := validApproved(ok).validate(); err != nil {
		t.Fatal(err)
	}
	build := entry{Ecosystem: ecosystemNpm, Name: "tool", License: "MPL-2.0", Scope: scopeBuild, Reviewed: "2026-12-15"}
	if err := validApproved(ok, build).validate(); err != nil {
		t.Fatal(err)
	}
	py := entry{Ecosystem: ecosystemPypi, Name: "lib", Version: "1.2.3", License: "MIT", Scope: scopeScript, Reviewed: "2026-12-15"}
	if err := validApproved(ok, py).validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(e *entry){
		"no version":  func(e *entry) { e.Version = "" },
		"bad version": func(e *entry) { e.Version = "1 2" },
		"files":       func(e *entry) { e.Files = []fileHash{{"LICENSE", hashA}} },
		"dist scope":  func(e *entry) { e.Scope = scopeDist },
	} {
		e := py
		change(&e)
		if err := validApproved(e).validate(); err == nil {
			t.Errorf("pypi %s: validate succeeded", name)
		}
	}
	for name, change := range map[string]func(e *entry){
		"ecosystem":       func(e *entry) { e.Ecosystem = "pip" },
		"empty name":      func(e *entry) { e.Name = "" },
		"scope":           func(e *entry) { e.Scope = scopeBuild },
		"license":         func(e *entry) { e.License = "MIT WITH x" },
		"reviewed":        func(e *entry) { e.Reviewed = "15.12.2026" },
		"no files":        func(e *entry) { e.Files = nil },
		"absolute path":   func(e *entry) { e.Files = []fileHash{{"/LICENSE", hashA}} },
		"backslash path":  func(e *entry) { e.Files = []fileHash{{`sub\LICENSE`, hashA}} },
		"duplicate file":  func(e *entry) { e.Files = []fileHash{{"LICENSE", hashA}, {"LICENSE", hashA}} },
		"uppercase hash":  func(e *entry) { e.Files = []fileHash{{"LICENSE", strings.ToUpper("ab" + hashA[2:])}} },
		"short hash":      func(e *entry) { e.Files = []fileHash{{"LICENSE", "abc"}} },
		"npm build files": func(e *entry) { e.Ecosystem, e.Scope = ecosystemNpm, scopeBuild },
		"go version":      func(e *entry) { e.Version = "1.0.0" },
		"supplied outside": func(e *entry) {
			e.Supplied = &supplied{Path: "../LICENSE", Source: fileHash{"dist/a.js", hashA}}
		},
		"supplied unrecorded": func(e *entry) {
			e.Supplied = &supplied{Path: "texts/m/COPYING", Source: fileHash{"dist/a.js", hashA}}
		},
		"supplied source hash": func(e *entry) {
			e.Supplied = &supplied{Path: "texts/m/LICENSE", Source: fileHash{"dist/a.js", "abc"}}
		},
		"supplied test scope": func(e *entry) {
			e.Scope = scopeTest
			e.Supplied = &supplied{Path: "texts/m/LICENSE", Source: fileHash{"dist/a.js", hashA}}
		},
	} {
		e := ok
		change(&e)
		if err := validApproved(e).validate(); err == nil {
			t.Errorf("%s: validate succeeded", name)
		}
	}
	withText := ok
	withText.Supplied = &supplied{Path: "texts/m/LICENSE", Source: fileHash{"dist/a.js", hashA}}
	if err := validApproved(withText).validate(); err != nil {
		t.Errorf("supplied text: %v", err)
	}
	if err := validApproved(ok, ok).validate(); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("duplicate entry: %v", err)
	}
	if err := (&approved{}).validate(); err == nil {
		t.Error("empty dist_licenses was accepted")
	}
	a := validApproved(ok)
	a.DenyLicenses = []string{"G*PL"}
	if err := a.validate(); err == nil {
		t.Error("a deny pattern with * in the middle was accepted")
	}

	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"approved.json": `{"dist_licenses": ["MIT"], "unknown": 1}`})
	if _, err := loadApproved(filepath.Join(dir, "approved.json")); err == nil {
		t.Error("an unknown field was accepted")
	}
}

func TestCollectLicenseFiles(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"LICENSE":               "root",
		"notice.txt":            "notice",
		"README.md":             "readme",
		"a/b/COPYING":           "nested",
		"a/b/code.go":           "package b",
		"a/Licence.md":          "middle",
		"sibling/LICENSE":       "not linked",
		"a/b/PATENTS":           "patents",
		"a/b/LICENSES/MIT.txt":  "directory, not a file",
		"other/x/LICENSE-extra": "not linked either",
	})
	files, err := collectLicenseFiles(root, []string{"a/b", ""})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paths(files), []string{"LICENSE", "a/Licence.md", "a/b/COPYING", "a/b/PATENTS", "notice.txt"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if !isNoticeFile("a/NOTICE.txt") || !isNoticeFile("notice") || isNoticeFile("NOTICES/LICENSE") {
		t.Error("isNoticeFile")
	}
}

func TestParseGoList(t *testing.T) {
	out := `{"ImportPath": "fmt", "Standard": true}
{"ImportPath": "example.com/m/sub", "Dir": "/mod/m/sub", "Module": {"Path": "example.com/m", "Dir": "/mod/m"}}
{"ImportPath": "example.com/m", "Dir": "/mod/m", "Module": {"Path": "example.com/m", "Dir": "/mod/m"}}
{"ImportPath": "main/pkg", "Dir": "/repo", "Module": {"Path": "main", "Dir": "/repo", "Main": true}, "Error": {"Err": "pattern THIRD_PARTY_LICENSES.txt: no matching files found"}}
`
	modules := map[string]*goModule{}
	if err := parseGoList([]byte(out), modules); err != nil {
		t.Fatal(err)
	}
	if len(modules) != 1 || modules["example.com/m"].dir != "/mod/m" || len(modules["example.com/m"].pkgDirs) != 2 {
		t.Errorf("modules = %+v", modules["example.com/m"])
	}
	bad := `{"ImportPath": "example.com/m", "Module": {"Path": "example.com/m"}, "Error": {"Err": "no Go files"}}`
	if err := parseGoList([]byte(bad), map[string]*goModule{}); err == nil || !strings.Contains(err.Error(), "no Go files") {
		t.Errorf("a package error = %v", err)
	}
	mainErr := `{"ImportPath": "main", "Module": {"Path": "main", "Main": true}, "Error": {"Err": "syntax error"}}`
	if err := parseGoList([]byte(mainErr), map[string]*goModule{}); err == nil {
		t.Error("an error of the main module other than an embed pattern was ignored")
	}
}

// fakeGo answers the go commands that goDependencies runs: dist lists the
// packages of the release (any target), test those of the tests.
func fakeGo(goroot string, dist, test []string, tools bool) goRunner {
	listing := func(pkgs []string) []byte {
		var b bytes.Buffer
		for _, p := range pkgs {
			modPath, dir, _ := strings.Cut(p, "=")
			modDir := dir
			if i := strings.Index(dir, "/sub"); i >= 0 {
				modDir = dir[:i]
			}
			fmt.Fprintf(&b, `{"ImportPath": %q, "Dir": %q, "Module": {"Path": %q, "Dir": %q}}`+"\n", modPath, dir, modPath, modDir)
		}
		return b.Bytes()
	}
	return func(env []string, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		switch {
		case cmd == "env GOROOT":
			return []byte(goroot + "\n"), nil
		case cmd == "mod edit -json":
			if tools {
				return []byte(`{"Tool": [{"Path": "example.com/tool"}]}`), nil
			}
			return []byte(`{}`), nil
		case cmd == "list -e -deps -json .":
			if len(env) != 3 || env[0] != "CGO_ENABLED=0" {
				return nil, fmt.Errorf("unexpected environment %v", env)
			}
			return listing(dist), nil
		case strings.HasPrefix(cmd, "list -e -deps -test -json ./..."):
			if tools != strings.HasSuffix(cmd, " tool") {
				return nil, fmt.Errorf("unexpected patterns %q", cmd)
			}
			return listing(test), nil
		}
		return nil, fmt.Errorf("unexpected go %s", cmd)
	}
}

func TestGoDependencies(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"goroot/LICENSE":     "go license",
		"goroot/PATENTS":     "go patents",
		"goroot/README.md":   "readme",
		"m1/LICENSE":         "m1",
		"m1/sub/NOTICE":      "m1 notice",
		"m1/other/LICENSE":   "unused",
		"m2/LICENSE.txt":     "m2",
		"testonly/COPYING":   "test only",
		"testonly/sub/a.go":  "",
		"m1/sub/code.go":     "",
		"m2/code/stay.go":    "",
		"goroot/src/fmt/x.y": "",
	})
	slash := filepath.ToSlash(dir)
	dist := []string{"example.com/m1=" + slash + "/m1/sub", "example.com/m2=" + slash + "/m2"}
	test := append(dist, "example.com/testonly="+slash+"/testonly/sub")
	for _, tools := range []bool{false, true} {
		deps, err := goDependencies(fakeGo(filepath.Join(dir, "goroot"), dist, test, tools))
		if err != nil {
			t.Fatal(err)
		}
		sortDependencies(deps)
		var got []string
		for _, d := range deps {
			got = append(got, fmt.Sprintf("%s %s %s %v", d.ecosystem, d.name, d.scope, paths(d.files)))
		}
		want := []string{
			"go-stdlib Go (runtime and standard library) dist [LICENSE PATENTS]",
			"go example.com/m1 dist [LICENSE sub/NOTICE]",
			"go example.com/m2 dist [LICENSE.txt]",
			"go example.com/testonly test [COPYING]",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("tools %v: deps = %q, want %q", tools, got, want)
		}
	}
}

// frontendTree returns the files of a frontend directory with a bundle of
// two packages and the material icons.
func frontendTree() map[string]string {
	return map[string]string{
		"node_modules/lib/package.json":                           `{"name": "lib", "license": "MIT"}`,
		"node_modules/lib/LICENSE":                                "lib license",
		"node_modules/lib/dist/esm/LICENSE":                       "nested license",
		"node_modules/lib/dist/cjs/LICENSE":                       "not bundled",
		"node_modules/@scope/pkg/package.json":                    `{"name": "@scope/pkg", "license": {"type": "ISC"}}`,
		"node_modules/@scope/pkg/LICENSE.md":                      "pkg license",
		"node_modules/@scope/pkg/node_modules/inner/package.json": `{"name": "inner", "licenses": [{"type": "MIT"}, "Apache-2.0"]}`,
		"node_modules/helper/package.json":                        `{"name": "helper", "license": "MIT"}`,
		"node_modules/helper/LICENSE":                             "helper license",
		"node_modules/@material-design-icons/font/package.json":   `{"name": "@material-design-icons/font", "license": "Apache-2.0"}`,
		"node_modules/@material-design-icons/font/LICENSE":        "apache",
		"node_modules/.bin/x/package.json":                        `{"name": "hidden"}`,
		"node_modules/nolicense/package.json":                     `{"name": "nolicense"}`,
		".license-report.json": `{
  "packages": [
    {"dir": "node_modules/lib", "moduleDirs": ["dist/esm"]},
    {"dir": "node_modules/@scope/pkg", "moduleDirs": [""]}
  ],
  "assets": [
    {"file": "assets/icons-1.woff2", "source": "src/assets/fonts/material-icons/icons.woff2"}
  ]
}`,
	}
}

func TestNpmDependencies(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, frontendTree())
	report := filepath.Join(dir, ".license-report.json")
	deps, err := npmDependencies(dir, report, []string{"helper", "lib"})
	if err != nil {
		t.Fatal(err)
	}
	sortDependencies(deps)
	var got []string
	for _, d := range deps {
		got = append(got, fmt.Sprintf("%s %s %s %s %v", d.ecosystem, d.name, d.scope, d.declared, paths(d.files)))
	}
	want := []string{
		"npm @scope/pkg dist ISC [LICENSE.md]",
		"npm helper dist MIT [LICENSE]",
		"npm lib dist MIT [LICENSE dist/esm/LICENSE]",
		"asset @material-design-icons/font dist Apache-2.0 [LICENSE]",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deps = %q, want %q", got, want)
	}

	pkgs, err := installedPackages(filepath.Join(dir, "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, p := range pkgs {
		got = append(got, p.name+" "+p.declared)
	}
	want = []string{"@material-design-icons/font Apache-2.0", "@scope/pkg ISC", "inner MIT OR Apache-2.0", "helper MIT", "lib MIT", "nolicense "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("installed = %q, want %q", got, want)
	}

	if _, err := npmDependencies(dir, filepath.Join(dir, "missing.json"), nil); err == nil || !strings.Contains(err.Error(), "yarn build") {
		t.Errorf("missing report: %v", err)
	}
	if _, err := npmDependencies(dir, report, []string{"absent"}); err == nil || !strings.Contains(err.Error(), "always_include") {
		t.Errorf("absent always_include: %v", err)
	}
	for name, content := range map[string]string{
		"outside node_modules": `{"packages": [{"dir": "src", "moduleDirs": [""]}], "assets": [{"file": "a.woff2", "source": "src/assets/fonts/material-icons/a.woff2"}]}`,
		"parent directory":     `{"packages": [{"dir": "node_modules/../x", "moduleDirs": [""]}], "assets": []}`,
		"module directory":     `{"packages": [{"dir": "node_modules/lib", "moduleDirs": ["../.."]}], "assets": []}`,
		"unknown asset":        `{"packages": [], "assets": [{"file": "a.png", "source": "src/img/a.png"}]}`,
		"no font":              `{"packages": [], "assets": []}`,
	} {
		writeTree(t, dir, map[string]string{"bad.json": content})
		if _, err := npmDependencies(dir, filepath.Join(dir, "bad.json"), nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// hashEntry returns a dist entry of d with the hashes of its files.
func hashEntry(d *dependency, license string) entry {
	return entry{Ecosystem: d.ecosystem, Name: d.name, License: license, Scope: d.scope, Files: hashFiles(d.files), Reviewed: "2026-12-15"}
}

func TestCheckDependencies(t *testing.T) {
	lib := &dependency{ecosystem: ecosystemNpm, name: "lib", scope: scopeDist, dir: "/n/lib", files: []licenseFile{{"LICENSE", []byte("mit")}, {"NOTICE", []byte("Lib\r\nCopyright X  \r\n")}}}
	mod := &dependency{ecosystem: ecosystemGo, name: "example.com/m", scope: scopeTest, dir: "/m", files: []licenseFile{{"LICENSE", []byte("bsd")}}}
	pylib := &dependency{ecosystem: ecosystemPypi, name: "pylib", version: "2.0", scope: scopeScript, dir: "scripts/x/requirements.txt"}
	installed := []installedPackage{{name: "lib", declared: "MIT"}, {name: "tool", declared: "MPL-2.0"}}
	notice := "Product\n\n" + noticeIntro + "\n\nLib\nCopyright X\n"
	entries := []entry{hashEntry(lib, "MIT"), hashEntry(mod, "BSD-3-Clause"),
		{Ecosystem: ecosystemPypi, Name: "pylib", Version: "2.0", License: "MPL-2.0", Scope: scopeScript, Reviewed: "2026-12-15"}}
	if problems := checkDependencies(validApproved(entries...), []*dependency{lib, mod, pylib}, installed, notice); len(problems) != 0 {
		t.Fatalf("problems = %q", problems)
	}

	for name, c := range map[string]struct {
		change func(a *approved, deps []*dependency, installed *[]installedPackage, notice *string)
		want   string
	}{
		"no entry": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries = a.Entries[1:]
		}, "npm lib (dist) has no entry in approved.json; print one with: go run ./tools/licensegen -print-entry lib"},
		"scope": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries[1].Scope = scopeDist
		}, "go example.com/m is used as test, but its entry has scope dist"},
		"denied": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries[1].License = "GPL-2.0-only"
		}, "go example.com/m: license GPL-2.0-only is denied (GPL-2.0-only)"},
		"not allowed": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries[0].License = "MPL-2.0"
		}, "npm lib: license MPL-2.0 is not allowed in the release"},
		"no files": {func(_ *approved, deps []*dependency, _ *[]installedPackage, _ *string) {
			deps[1] = &dependency{ecosystem: ecosystemGo, name: "example.com/m", scope: scopeTest, dir: "/m"}
		}, "go example.com/m: no license file found in /m"},
		"changed file": {func(_ *approved, deps []*dependency, _ *[]installedPackage, _ *string) {
			deps[1] = &dependency{ecosystem: ecosystemGo, name: "example.com/m", scope: scopeTest, dir: "/m", files: []licenseFile{{"LICENSE", []byte("other")}, {"COPYING", []byte("x")}}}
		}, "go example.com/m: COPYING is not recorded; review it and update approved.json"},
		"notice": {func(_ *approved, _ []*dependency, _ *[]installedPackage, notice *string) {
			*notice = "Product\n"
		}, "npm lib: NOTICE is not reproduced in NOTICE"},
		"notice without intro": {func(_ *approved, _ []*dependency, _ *[]installedPackage, notice *string) {
			*notice = "Product\n\nLib\nCopyright X\n"
		}, "NOTICE does not introduce the third-party notices, after its first paragraph, with: " + strings.ReplaceAll(noticeIntro, "\n", " ")},
		"notice of no dependency": {func(_ *approved, _ []*dependency, _ *[]installedPackage, notice *string) {
			*notice += "\nOther SDK\nCopyright 2015 Other\n"
		}, `NOTICE line 9 ("Other SDK") is not from the NOTICE file of a dependency of the release; remove it, or add it together with the dependency`},
		"stale entry": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries = append(a.Entries, entry{Ecosystem: ecosystemGo, Name: "example.com/gone", License: "MIT", Scope: scopeDist, Files: []fileHash{{"LICENSE", hashA}}, Reviewed: "2026-12-15"})
		}, "approved.json entry go example.com/gone matches no dependency; remove it"},
		"denied build package": {func(_ *approved, _ []*dependency, installed *[]installedPackage, _ *string) {
			*installed = append(*installed, installedPackage{name: "gpl", dir: "/n/gpl", declared: "(MIT OR GPL-3.0)"})
		}, "npm gpl (/n/gpl): license (MIT OR GPL-3.0) is denied (GPL-3.0)"},
		"no declared license": {func(_ *approved, _ []*dependency, installed *[]installedPackage, _ *string) {
			*installed = append(*installed, installedPackage{name: "anon", dir: "/n/anon"})
		}, "npm anon (/n/anon) declares no license; review it and add an entry of scope build: go run ./tools/licensegen -print-entry anon"},
		"pypi version": {func(a *approved, deps []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries[2].Version = "1.0"
		}, "pypi pylib: scripts/x/requirements.txt pins 2.0, but its entry reviewed 1.0; review its license and update approved.json"},
		"denied pypi": {func(a *approved, _ []*dependency, _ *[]installedPackage, _ *string) {
			a.Entries[2].License = "GPL-3.0-only"
		}, "pypi pylib: license GPL-3.0-only is denied (GPL-3.0-only)"},
	} {
		a := validApproved(append([]entry(nil), entries...)...)
		deps := []*dependency{lib, mod, pylib}
		inst := append([]installedPackage(nil), installed...)
		n := notice
		c.change(a, deps, &inst, &n)
		problems := checkDependencies(a, deps, inst, n)
		found := false
		for _, p := range problems {
			found = found || p == c.want
		}
		if !found {
			t.Errorf("%s: problems = %q, want %q", name, problems, c.want)
		}
	}

	// A NOTICE may name each notice in a heading line before it.
	headed := "Product\nCopyright Y\n\n" + noticeIntro + "\n\nlib\nLib\nCopyright X\n"
	if problems := checkDependencies(validApproved(entries...), []*dependency{lib, mod, pylib}, installed, headed); len(problems) != 0 {
		t.Errorf("notice with a heading: %q", problems)
	}

	// A package without a declared license passes with a build entry.
	a := validApproved(append(entries, entry{Ecosystem: ecosystemNpm, Name: "anon", License: "MIT", Scope: scopeBuild, Reviewed: "2026-12-15"})...)
	if problems := checkDependencies(a, []*dependency{lib, mod, pylib}, append(installed, installedPackage{name: "anon"}), notice); len(problems) != 0 {
		t.Errorf("anon with a build entry: %q", problems)
	}

	if checkRelease("Copyright 2026 "+holderPlaceholder) == nil || checkRelease("Copyright 2026 Example") != nil {
		t.Error("checkRelease")
	}
}

func TestSupplyTexts(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"pkg/dist/a.js":         "// Copyright X, MIT\n",
		"tools/texts/a/LICENSE": "MIT License\n\nCopyright X\n",
	})
	source := hashFiles([]licenseFile{{"dist/a.js", []byte("// Copyright X, MIT\n")}})[0]
	text := []licenseFile{{"LICENSE", []byte("MIT License\n\nCopyright X\n")}}
	e := entry{Ecosystem: ecosystemNpm, Name: "a", License: "MIT", Scope: scopeDist, Files: hashFiles(text),
		Supplied: &supplied{Path: "texts/a/LICENSE", Source: source}, Reviewed: "2026-12-15"}
	newDep := func() *dependency {
		return &dependency{ecosystem: ecosystemNpm, name: "a", scope: scopeDist, dir: filepath.Join(dir, "pkg")}
	}

	d := newDep()
	a := validApproved(e)
	if problems := supplyTexts(a, []*dependency{d}, filepath.Join(dir, "tools")); len(problems) != 0 {
		t.Fatalf("problems = %q", problems)
	}
	if !reflect.DeepEqual(d.files, text) {
		t.Errorf("files = %q", d.files)
	}
	if problems := checkDependencies(a, []*dependency{d}, nil, "Product\n"); len(problems) != 0 {
		t.Errorf("check with the supplied text: %q", problems)
	}

	for name, c := range map[string]struct {
		change func(d *dependency, e *entry)
		want   string
	}{
		"own files": {func(d *dependency, _ *entry) { d.files = text }, "npm a has license files of its own; remove supplied from its entry and record them"},
		"changed source": {func(_ *dependency, e *entry) {
			e.Supplied = &supplied{Path: "texts/a/LICENSE", Source: fileHash{"dist/a.js", hashA}}
		}, "npm a: dist/a.js changed; review its license and update approved.json"},
		"missing source": {func(_ *dependency, e *entry) {
			e.Supplied = &supplied{Path: "texts/a/LICENSE", Source: fileHash{"dist/b.js", hashA}}
		}, "npm a: open "},
		"missing text": {func(_ *dependency, e *entry) {
			e.Supplied = &supplied{Path: "texts/b/LICENSE", Source: source}
		}, "npm a: supplied text: open "},
	} {
		d, e := newDep(), e
		c.change(d, &e)
		problems := supplyTexts(validApproved(e), []*dependency{d}, filepath.Join(dir, "tools"))
		if len(problems) != 1 || !strings.HasPrefix(problems[0], c.want) {
			t.Errorf("%s: problems = %q, want %q", name, problems, c.want)
		}
	}
}

func TestCheckNoticeSections(t *testing.T) {
	own := "Product\nCopyright 2026 Holder\n"
	intro := "\n" + noticeIntro + "\n"
	for _, tc := range []struct {
		name   string
		notice string
		texts  []string
		want   []string
	}{
		{"own notice only", own, nil, nil},
		{"own notice of one line", "Product", nil, nil},
		{"notices and heading", own + intro + "\nA\nCopyright A\n\nb\nCopyright B\n", []string{"A\nCopyright A", "Copyright B\r\n"}, nil},
		{"same notice twice", own + intro + "\nCopyright B\n", []string{"Copyright B", "Copyright B"}, nil},
		{"third-party text without dependencies", own + intro + "\nAWS SDK\nCopyright AWS\n", nil, []string{
			`NOTICE line 4 ("This product includes third-party software. The following notices are") is not from the NOTICE file of a dependency of the release; remove it, or add it together with the dependency`,
			`NOTICE line 7 ("AWS SDK") is not from the NOTICE file of a dependency of the release; remove it, or add it together with the dependency`,
		}},
		{"two headings", own + intro + "\nx\ny\nCopyright B\n", []string{"Copyright B"}, []string{
			`NOTICE line 7 ("x") is not from the NOTICE file of a dependency of the release; remove it, or add it together with the dependency`,
		}},
		{"text after a notice", own + intro + "\nCopyright B\nmore\n", []string{"Copyright B"}, []string{
			`NOTICE line 8 ("more") is not from the NOTICE file of a dependency of the release; remove it, or add it together with the dependency`,
		}},
		{"no paragraph for the notices", "Product\nCopyright B\n", []string{"Copyright B"}, []string{
			"NOTICE does not introduce the third-party notices, after its first paragraph, with: " + strings.ReplaceAll(noticeIntro, "\n", " "),
		}},
	} {
		if got := checkNoticeSections(tc.notice, tc.texts); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: problems %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRenderNotices(t *testing.T) {
	deps := []*dependency{
		{ecosystem: ecosystemNpm, name: "lib", scope: scopeDist, files: []licenseFile{{"LICENSE", []byte("\ufeffline 1\r\nline 2\r\n\r\n")}}},
		{ecosystem: ecosystemGo, name: "example.com/test", scope: scopeTest, files: []licenseFile{{"LICENSE", []byte("test")}}},
		{ecosystem: ecosystemAsset, name: "font", scope: scopeDist, files: []licenseFile{{"LICENSE", []byte("font")}}},
		{ecosystem: ecosystemGo, name: "example.com/m", scope: scopeDist, files: []licenseFile{{"COPYING", []byte("a")}, {"sub/NOTICE", []byte("b")}}},
		{ecosystem: ecosystemGoStdlib, name: stdlibName, scope: scopeDist, files: []licenseFile{{"LICENSE", []byte("go")}}},
	}
	var entries []entry
	for _, d := range deps {
		entries = append(entries, hashEntry(d, "MIT"))
	}
	text, err := renderNotices(deps, validApproved(entries...))
	if err != nil {
		t.Fatal(err)
	}
	want := noticesHeader +
		"\n" + separator + "\n" + stdlibName + "\nLicense: MIT\n\nFile: LICENSE\n\ngo\n" +
		"\n" + separator + "\nexample.com/m\nLicense: MIT\n\nFile: COPYING\n\na\n\nFile: sub/NOTICE\n\nb\n" +
		"\n" + separator + "\nlib\nLicense: MIT\n\nFile: LICENSE\n\nline 1\nline 2\n" +
		"\n" + separator + "\nfont\nLicense: MIT\n\nFile: LICENSE\n\nfont\n"
	if string(text) != want {
		t.Errorf("notices =\n%s\nwant\n%s", text, want)
	}
	deps[0].files[0].data = []byte{0xff}
	if _, err := renderNotices(deps, validApproved(entries...)); err == nil {
		t.Error("a file that is not UTF-8 was accepted")
	}
	if _, err := renderNotices(deps, validApproved()); err == nil {
		t.Error("a dependency without an entry was rendered")
	}
}

// testRoot creates a repository root with a Go module, a frontend and an
// approved.json that covers both, and returns it with the go runner.
func testRoot(t *testing.T) (string, goRunner) {
	t.Helper()
	root := t.TempDir()
	tree := map[string]string{
		"goroot/LICENSE":                    "go license",
		"mod/LICENSE":                       "mod license",
		"NOTICE":                            "SecureHands\nCopyright 2026 " + holderPlaceholder + "\n",
		approvedFile:                        "{}",
		"frontend/src/x.ts":                 "",
		"scripts/tool/requirements.txt":     "# runtime\nLib_One==1.0 \\\n    --hash=sha256:" + hashA + "\n",
		"scripts/tool/requirements-dev.txt": "-r requirements.txt\nchecker==2.0  # lint\n",
	}
	for p, content := range frontendTree() {
		tree["frontend/"+p] = content
	}
	writeTree(t, root, tree)
	slash := filepath.ToSlash(root)
	goCmd := fakeGo(filepath.Join(root, "goroot"), []string{"example.com/mod=" + slash + "/mod"}, nil, false)

	a := approved{DistLicenses: []string{"MIT", "ISC", "Apache-2.0"}, DenyLicenses: []string{"GPL-*"}}
	deps, err := goDependencies(goCmd)
	if err != nil {
		t.Fatal(err)
	}
	npm, err := npmDependencies(filepath.Join(root, frontendDir), filepath.Join(root, reportFile), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range append(deps, npm...) {
		license := d.declared
		if license == "" {
			license = "MIT"
		}
		a.Entries = append(a.Entries, hashEntry(d, license))
	}
	a.Entries = append(a.Entries, entry{Ecosystem: ecosystemNpm, Name: "nolicense", License: "MIT", Scope: scopeBuild, Reviewed: "2026-12-15"},
		entry{Ecosystem: ecosystemPypi, Name: "lib-one", Version: "1.0", License: "MIT", Scope: scopeScript, Reviewed: "2026-12-15"},
		entry{Ecosystem: ecosystemPypi, Name: "checker", Version: "2.0", License: "MIT", Scope: scopeBuild, Reviewed: "2026-12-15"})
	b, _ := json.Marshal(a)
	writeTree(t, root, map[string]string{approvedFile: string(b)})
	return root, goCmd
}

func TestOptionsRun(t *testing.T) {
	root, goCmd := testRoot(t)
	exec := func(o options) (int, string, string) {
		o.root = root
		var out, errOut bytes.Buffer
		code := o.run(goCmd, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	code, out, errOut := exec(options{check: true})
	if code != exitFailed || !strings.Contains(errOut, noticesFile+" is out of date") {
		t.Errorf("check before writing = %d %q %q", code, out, errOut)
	}
	code, out, errOut = exec(options{})
	if code != exitSuccess || out != "wrote "+noticesFile+" (5 components)\n" || errOut != "" {
		t.Fatalf("write = %d %q %q", code, out, errOut)
	}
	text, err := os.ReadFile(filepath.Join(root, noticesFile))
	if err != nil || !strings.Contains(string(text), "\nexample.com/mod\nLicense: MIT\n\nFile: LICENSE\n\nmod license\n") {
		t.Errorf("%s = %q, %v", noticesFile, text, err)
	}
	code, out, errOut = exec(options{check: true})
	if code != exitSuccess || !strings.Contains(out, "up to date (5 components)") || errOut != "" {
		t.Errorf("check = %d %q %q", code, out, errOut)
	}
	code, _, errOut = exec(options{check: true, release: true})
	if code != exitFailed || !strings.Contains(errOut, "NOTICE still contains "+holderPlaceholder) {
		t.Errorf("release check = %d %q", code, errOut)
	}
	writeTree(t, root, map[string]string{"NOTICE": "SecureHands\nCopyright 2026 Example\n"})
	if code, _, errOut = exec(options{check: true, release: true}); code != exitSuccess {
		t.Errorf("release check with a holder = %d %q", code, errOut)
	}

	writeTree(t, root, map[string]string{"frontend/node_modules/lib/LICENSE": "changed"})
	code, _, errOut = exec(options{check: true})
	if code != exitFailed || !strings.Contains(errOut, "Error: npm lib: LICENSE has changed") {
		t.Errorf("check after a license change = %d %q", code, errOut)
	}

	code, out, _ = exec(options{printEntry: "lib"})
	var e entry
	if code != exitSuccess || json.Unmarshal([]byte(out), &e) != nil || e.Ecosystem != ecosystemNpm || e.License != "MIT" || e.Scope != scopeDist || len(e.Files) != 2 {
		t.Errorf("print-entry lib = %d %q", code, out)
	}
	code, out, _ = exec(options{printEntry: "inner"})
	var inner entry
	if code != exitSuccess || json.Unmarshal([]byte(out), &inner) != nil || inner.Scope != scopeBuild || inner.Files != nil || inner.License != "MIT OR Apache-2.0" {
		t.Errorf("print-entry inner = %d %q", code, out)
	}
	if code, _, errOut = exec(options{printEntry: "absent"}); code != exitFailed || !strings.Contains(errOut, "no dependency is named absent") {
		t.Errorf("print-entry absent = %d %q", code, errOut)
	}
	code, out, _ = exec(options{printEntry: "checker"})
	var checker entry
	if code != exitSuccess || json.Unmarshal([]byte(out), &checker) != nil || checker.Ecosystem != ecosystemPypi ||
		checker.Version != "2.0" || checker.Scope != scopeBuild || checker.Files != nil {
		t.Errorf("print-entry checker = %d %q", code, out)
	}

	writeTree(t, root, map[string]string{"frontend/node_modules/lib/LICENSE": "lib license",
		"scripts/tool/requirements-dev.txt": "-r requirements.txt\nchecker==2.1\n"})
	code, _, errOut = exec(options{check: true})
	if code != exitFailed || !strings.Contains(errOut, "Error: pypi checker: "+filepath.Join(root, "scripts", "tool", "requirements-dev.txt")+
		" pins 2.1, but its entry reviewed 2.0") {
		t.Errorf("check after a version change = %d %q", code, errOut)
	}
}

func TestPythonDependencies(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"a/requirements.txt":     "# comment\nZope.Interface==6.0 \\\n    --hash=sha256:" + hashA + " \\\n    --hash=sha256:" + hashA + "\r\nshared==1.0\n\n",
		"a/requirements-dev.txt": "-r requirements.txt\nruff==0.1  # lint\nshared==1.0\n",
		"b/requirements.txt":     "shared==1.0\n",
		"b/other.txt":            "ignored\n",
	})
	deps, err := pythonDependencies(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range deps {
		got = append(got, d.ecosystem+" "+d.name+" "+d.version+" "+d.scope)
	}
	want := []string{"pypi zope-interface 6.0 script", "pypi shared 1.0 script", "pypi ruff 0.1 build"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dependencies = %q, want %q", got, want)
	}
	if deps, err := pythonDependencies(filepath.Join(dir, "none")); err != nil || len(deps) != 0 {
		t.Errorf("without scripts = %v, %v", deps, err)
	}

	for name, c := range map[string]struct{ file, want string }{
		"unpinned":    {"lib>=1.0\n", `"lib>=1.0" does not pin one version with ==`},
		"bare":        {"lib\n", `"lib" does not pin one version with ==`},
		"two version": {"shared==2.0\n", "pypi shared is pinned to 1.0 in "},
	} {
		bad := t.TempDir()
		writeTree(t, bad, map[string]string{"a/requirements.txt": "shared==1.0\n", "b/requirements.txt": c.file})
		if _, err := pythonDependencies(bad); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestRunArguments(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"-release"}, {"-check", "-print-entry", "x"}, {"-unknown"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != exitArgument || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("run(%q) = %d %q %q", args, code, out.String(), errOut.String())
		}
	}
}
