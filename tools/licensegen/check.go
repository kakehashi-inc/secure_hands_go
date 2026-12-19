package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// hashFiles returns the paths and SHA-256 of files.
func hashFiles(files []licenseFile) []fileHash {
	hashes := make([]fileHash, 0, len(files))
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		hashes = append(hashes, fileHash{Path: f.path, SHA256: hex.EncodeToString(sum[:])})
	}
	return hashes
}

// supplyTexts gives each release dependency of deps whose entry in a has a
// supplied text that text, read from dir (tools/licensegen), as its license
// file. It returns a problem, and supplies nothing, when the package has
// license files of its own or when the source file of the entry is missing
// or differs from the reviewed one.
func supplyTexts(a *approved, deps []*dependency, dir string) []string {
	entries := map[entryKey]*entry{}
	for i := range a.Entries {
		entries[entryKey{a.Entries[i].Ecosystem, a.Entries[i].Name}] = &a.Entries[i]
	}
	var problems []string
	for _, d := range deps {
		e := entries[d.key()]
		if e == nil || e.Supplied == nil || d.scope != scopeDist {
			continue
		}
		s := e.Supplied
		if len(d.files) > 0 {
			problems = append(problems, fmt.Sprintf("%s %s has license files of its own; remove supplied from its entry and record them", d.ecosystem, d.name))
			continue
		}
		source, err := os.ReadFile(filepath.Join(d.dir, filepath.FromSlash(s.Source.Path)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s %s: %v", d.ecosystem, d.name, err))
			continue
		}
		if sum := sha256.Sum256(source); hex.EncodeToString(sum[:]) != s.Source.SHA256 {
			problems = append(problems, fmt.Sprintf("%s %s: %s changed; review its license and update approved.json", d.ecosystem, d.name, s.Source.Path))
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(s.Path)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s %s: supplied text: %v", d.ecosystem, d.name, err))
			continue
		}
		d.files = []licenseFile{{path: path.Base(s.Path), data: text}}
	}
	return problems
}

// compareFiles describes how the license files found differ from the files
// that the entry records, or returns nil when they are the same.
func compareFiles(found []licenseFile, recorded []fileHash) []string {
	want := map[string]string{}
	for _, f := range recorded {
		want[f.Path] = f.SHA256
	}
	var diffs []string
	for _, f := range hashFiles(found) {
		sum, ok := want[f.Path]
		switch {
		case !ok:
			diffs = append(diffs, fmt.Sprintf("%s is not recorded", f.Path))
		case sum != f.SHA256:
			diffs = append(diffs, fmt.Sprintf("%s has changed (sha256 %s)", f.Path, f.SHA256))
		}
		delete(want, f.Path)
	}
	for p := range want {
		diffs = append(diffs, fmt.Sprintf("%s is recorded but not found", p))
	}
	sort.Strings(diffs)
	return diffs
}

// checkDependencies checks deps against a and returns every problem found:
// a dependency without an entry or with an entry of another scope, a
// license that the release does not allow or that is denied, missing or
// changed license files, a pypi package pinned to another version than the
// reviewed one, and entries that match no dependency.
func checkDependencies(a *approved, deps []*dependency, installed []installedPackage) []string {
	entries := map[entryKey]*entry{}
	for i := range a.Entries {
		e := &a.Entries[i]
		entries[entryKey{e.Ecosystem, e.Name}] = e
	}
	used := map[entryKey]bool{}
	var problems []string

	for _, d := range deps {
		e := entries[d.key()]
		if e == nil {
			problems = append(problems, fmt.Sprintf("%s %s (%s) has no entry in approved.json; print one with: go run ./tools/licensegen -print-entry %s", d.ecosystem, d.name, d.scope, d.name))
			continue
		}
		used[d.key()] = true
		if e.Scope != d.scope {
			problems = append(problems, fmt.Sprintf("%s %s is used as %s, but its entry has scope %s", d.ecosystem, d.name, d.scope, e.Scope))
			continue
		}
		expr, _ := parseExpression(e.License)
		if denied := deniedIDs(expr.ids(), a.DenyLicenses); len(denied) > 0 {
			problems = append(problems, fmt.Sprintf("%s %s: license %s is denied (%s)", d.ecosystem, d.name, e.License, strings.Join(denied, ", ")))
		}
		if d.scope == scopeDist && !expr.satisfiedBy(a.DistLicenses) {
			problems = append(problems, fmt.Sprintf("%s %s: license %s is not allowed in the release", d.ecosystem, d.name, e.License))
		}
		if d.ecosystem == ecosystemPypi {
			if e.Version != d.version {
				problems = append(problems, fmt.Sprintf("pypi %s: %s pins %s, but its entry reviewed %s; review its license and update approved.json",
					d.name, d.dir, d.version, e.Version))
			}
			continue
		}
		if len(d.files) == 0 {
			problems = append(problems, fmt.Sprintf("%s %s: no license file found in %s", d.ecosystem, d.name, d.dir))
			continue
		}
		for _, diff := range compareFiles(d.files, e.Files) {
			problems = append(problems, fmt.Sprintf("%s %s: %s; review it and update approved.json", d.ecosystem, d.name, diff))
		}
	}

	installedNames := map[string]bool{}
	for _, p := range installed {
		installedNames[p.name] = true
		if denied := deniedIDs(looseIDs(p.declared), a.DenyLicenses); len(denied) > 0 {
			problems = append(problems, fmt.Sprintf("npm %s (%s): license %s is denied (%s)", p.name, p.dir, p.declared, strings.Join(denied, ", ")))
		}
		k := entryKey{ecosystemNpm, p.name}
		if e := entries[k]; e != nil && e.Scope != scopeDist {
			used[k] = true
			if denied := deniedIDs(looseIDs(e.License), a.DenyLicenses); len(denied) > 0 {
				problems = append(problems, fmt.Sprintf("npm %s: license %s is denied (%s)", p.name, e.License, strings.Join(denied, ", ")))
			}
		}
		if p.declared == "" && entries[k] == nil {
			problems = append(problems, fmt.Sprintf("npm %s (%s) declares no license; review it and add an entry of scope build: go run ./tools/licensegen -print-entry %s", p.name, p.dir, p.name))
		}
	}

	for _, e := range a.Entries {
		if !used[entryKey{e.Ecosystem, e.Name}] {
			problems = append(problems, fmt.Sprintf("approved.json entry %s %s matches no dependency; remove it", e.Ecosystem, e.Name))
		}
	}
	return problems
}
