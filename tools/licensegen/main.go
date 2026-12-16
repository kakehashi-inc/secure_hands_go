// Command licensegen writes THIRD_PARTY_LICENSES.txt, the license texts of
// the third-party software in the release, and checks every dependency of
// the release, the tests, the frontend build and the Python scripts below
// scripts/ against the reviewed entries of tools/licensegen/approved.json.
// It uses only the standard library and the go command.
//
// The release consists of the packages linked into the binaries of the six
// release targets (go list -deps), the Go distribution, the npm packages
// and assets of the frontend bundle (frontend/.license-report.json, written
// by the frontend build) and the npm packages of always_include.
//
// Usage (from the repository root, after the frontend build):
//
//	go run ./tools/licensegen                    check and write THIRD_PARTY_LICENSES.txt
//	go run ./tools/licensegen -check             check, and compare with THIRD_PARTY_LICENSES.txt
//	go run ./tools/licensegen -check -release    also require the copyright holder in NOTICE
//	go run ./tools/licensegen -print-entry NAME  print an approved.json entry for NAME
//
// Exit codes: 0 success, 1 a check failed or a dependency could not be
// read, 2 invalid arguments, 6 THIRD_PARTY_LICENSES.txt could not be written.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Paths relative to the repository root.
const (
	approvedFile = "tools/licensegen/approved.json"
	noticesFile  = "THIRD_PARTY_LICENSES.txt"
	noticeFile   = "NOTICE"
	frontendDir  = "frontend"
	reportFile   = "frontend/.license-report.json"
	scriptsDir   = "scripts"
)

// Exit codes.
const (
	exitSuccess  = 0
	exitFailed   = 1
	exitArgument = 2
	exitFileIO   = 6
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// options are the command line options.
type options struct {
	root       string
	check      bool
	release    bool
	printEntry string
}

// run parses args, runs the selected mode and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	var o options
	fs := flag.NewFlagSet("licensegen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.root, "root", ".", "repository root")
	fs.BoolVar(&o.check, "check", false, "check and compare with "+noticesFile+" instead of writing it")
	fs.BoolVar(&o.release, "release", false, "with -check, also fail while NOTICE contains "+holderPlaceholder)
	fs.StringVar(&o.printEntry, "print-entry", "", "print an approved.json entry for the dependency `NAME`")
	if err := fs.Parse(args); err != nil {
		return exitArgument
	}
	switch {
	case fs.NArg() != 0:
		fmt.Fprintln(stderr, "Error: unexpected argument", fs.Arg(0))
		return exitArgument
	case o.release && !o.check:
		fmt.Fprintln(stderr, "Error: -release requires -check")
		return exitArgument
	case o.printEntry != "" && o.check:
		fmt.Fprintln(stderr, "Error: -print-entry cannot be used with -check")
		return exitArgument
	}
	return o.run(runGo(o.root), stdout, stderr)
}

// run collects the dependencies with goCmd and runs the selected mode.
func (o *options) run(goCmd goRunner, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFailed
	}
	a, err := loadApproved(filepath.Join(o.root, approvedFile))
	if err != nil {
		return fail(err)
	}
	deps, err := goDependencies(goCmd)
	if err != nil {
		return fail(err)
	}
	npmDeps, err := npmDependencies(filepath.Join(o.root, frontendDir), filepath.Join(o.root, reportFile), a.AlwaysInclude)
	if err != nil {
		return fail(err)
	}
	deps = append(deps, npmDeps...)
	pyDeps, err := pythonDependencies(filepath.Join(o.root, scriptsDir))
	if err != nil {
		return fail(err)
	}
	deps = append(deps, pyDeps...)
	sortDependencies(deps)
	installed, err := installedPackages(filepath.Join(o.root, frontendDir, "node_modules"))
	if err != nil {
		return fail(err)
	}

	if o.printEntry != "" {
		e, ok := entryFor(o.printEntry, deps, installed)
		if !ok {
			return fail(fmt.Errorf("no dependency is named %s", o.printEntry))
		}
		out, _ := json.MarshalIndent(e, "", "  ")
		fmt.Fprintln(stdout, string(out))
		return exitSuccess
	}

	notice, err := os.ReadFile(filepath.Join(o.root, noticeFile))
	if err != nil {
		return fail(err)
	}
	problems := supplyTexts(a, deps, filepath.Join(o.root, filepath.Dir(approvedFile)))
	problems = append(problems, checkDependencies(a, deps, installed, string(notice))...)
	if o.release {
		problems = append(problems, checkRelease(string(notice))...)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(stderr, "Error:", p)
		}
		return exitFailed
	}
	text, err := renderNotices(deps, a)
	if err != nil {
		return fail(err)
	}

	path := filepath.Join(o.root, noticesFile)
	count := 0
	for _, d := range deps {
		if d.scope == scopeDist {
			count++
		}
	}
	if o.check {
		current, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail(err)
		}
		if !bytes.Equal(current, text) {
			return fail(fmt.Errorf("%s is out of date; run make licenses and commit it", noticesFile))
		}
		fmt.Fprintf(stdout, "third-party licenses are approved and %s is up to date (%d components)\n", noticesFile, count)
		return exitSuccess
	}
	if err := os.WriteFile(path, text, 0o644); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFileIO
	}
	fmt.Fprintf(stdout, "wrote %s (%d components)\n", noticesFile, count)
	return exitSuccess
}

// entryFor returns a draft entry for the dependency or installed npm package
// named name, with the hashes of its license files, the license that its
// package.json declares and, for a pypi package, the pinned version. The
// license of a Go module or a pypi package and the review date are left for
// the reviewer.
func entryFor(name string, deps []*dependency, installed []installedPackage) (entry, bool) {
	for _, d := range deps {
		if d.name != name {
			continue
		}
		e := entry{Ecosystem: d.ecosystem, Name: d.name, Version: d.version, License: d.declared, Scope: d.scope}
		if e.recordsFiles() {
			e.Files = hashFiles(d.files)
		}
		return e, true
	}
	for _, p := range installed {
		if p.name == name {
			return entry{Ecosystem: ecosystemNpm, Name: p.name, License: p.declared, Scope: scopeBuild}, true
		}
	}
	return entry{}, false
}
