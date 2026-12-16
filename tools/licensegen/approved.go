package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Ecosystems of the entries.
const (
	ecosystemGo       = "go"
	ecosystemGoStdlib = "go-stdlib"
	ecosystemNpm      = "npm"
	ecosystemAsset    = "asset"
	ecosystemPypi     = "pypi"
)

// Scopes of the entries. script is a package that an operator script below
// scripts/ needs to run (its requirements.txt); such a script is not part of
// the release.
const (
	scopeDist   = "dist"
	scopeTest   = "test"
	scopeBuild  = "build"
	scopeScript = "script"
)

// approved is the content of approved.json: the licenses allowed in the
// release, the denied licenses, and one reviewed entry per dependency.
type approved struct {
	// DistLicenses are the SPDX identifiers allowed in the release.
	DistLicenses []string `json:"dist_licenses"`
	// DenyLicenses are SPDX identifiers or prefixes ending in "*" that no
	// dependency may use, in the release or in the build.
	DenyLicenses []string `json:"deny_licenses"`
	// AlwaysInclude are npm packages that are part of the bundle without
	// appearing as modules of it (runtime helpers and generated CSS).
	AlwaysInclude []string `json:"always_include"`
	Entries       []entry  `json:"entries"`
}

// entry is the reviewed license of one dependency.
type entry struct {
	Ecosystem string `json:"ecosystem"`
	// Name is the module path (go), the package name (npm, asset), the
	// normalized project name (pypi) or the name of the Go distribution
	// (go-stdlib).
	Name string `json:"name"`
	// Version is, for a pypi package only, the version that the review
	// covers; the requirements files pin one version of each package, and
	// the wheels that hold its license files are not in the repository.
	Version string `json:"version,omitempty"`
	// License is an SPDX expression with AND and OR.
	License string `json:"license"`
	Scope   string `json:"scope"`
	// Files are the license files of the dependency with their SHA-256. A
	// build or test npm package records none.
	Files []fileHash `json:"files,omitempty"`
	// Supplied is the license text kept in this repository for a release
	// dependency whose package has no license file.
	Supplied *supplied `json:"supplied,omitempty"`
	Reviewed string    `json:"reviewed"`
	Note     string    `json:"note,omitempty"`
}

// supplied is a license text kept under tools/licensegen for a release
// dependency whose package has no license file. The text stands for the
// license file named by the last element of Path, which Files records like
// any other license file.
type supplied struct {
	// Path is the text, relative to tools/licensegen, with "/".
	Path string `json:"path"`
	// Source is the file of the package that states its copyright and
	// license, relative to the root of the package, with its SHA-256; a
	// new version of the file calls for a new review.
	Source fileHash `json:"source"`
}

// fileHash is one license file: its path relative to the root of the module
// or package, with "/", and the SHA-256 of its content in lowercase hex.
type fileHash struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// entryKey identifies an entry and the dependency it covers.
type entryKey struct{ ecosystem, name string }

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// loadApproved reads and validates the approved.json at path.
func loadApproved(path string) (*approved, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var a approved
	if err := dec.Decode(&a); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := a.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &a, nil
}

// validate checks the lists and every entry of a.
func (a *approved) validate() error {
	if len(a.DistLicenses) == 0 {
		return fmt.Errorf("dist_licenses is empty")
	}
	for _, p := range a.DenyLicenses {
		if p == "" || strings.Contains(strings.TrimSuffix(p, "*"), "*") {
			return fmt.Errorf("deny_licenses: %q is not an identifier or a prefix ending in *", p)
		}
	}
	seen := map[entryKey]bool{}
	for i := range a.Entries {
		e := &a.Entries[i]
		if err := e.validate(); err != nil {
			return fmt.Errorf("entry %s %q: %w", e.Ecosystem, e.Name, err)
		}
		k := entryKey{e.Ecosystem, e.Name}
		if seen[k] {
			return fmt.Errorf("entry %s %q appears twice", e.Ecosystem, e.Name)
		}
		seen[k] = true
	}
	return nil
}

// allowedScopes lists the scopes that each ecosystem may use.
var allowedScopes = map[string][]string{
	ecosystemGo:       {scopeDist, scopeTest},
	ecosystemGoStdlib: {scopeDist},
	ecosystemNpm:      {scopeDist, scopeTest, scopeBuild},
	ecosystemAsset:    {scopeDist},
	ecosystemPypi:     {scopeScript, scopeBuild},
}

// pypiVersion matches a version pinned in a requirements file.
var pypiVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+!_-]*$`)

// validate checks the fields of e.
func (e *entry) validate() error {
	scopes, ok := allowedScopes[e.Ecosystem]
	if !ok {
		return fmt.Errorf("unknown ecosystem")
	}
	if e.Name == "" {
		return fmt.Errorf("name is empty")
	}
	valid := false
	for _, s := range scopes {
		valid = valid || s == e.Scope
	}
	if !valid {
		return fmt.Errorf("scope %q is not allowed for this ecosystem", e.Scope)
	}
	if _, err := parseExpression(e.License); err != nil {
		return fmt.Errorf("license: %w", err)
	}
	if _, err := time.Parse(time.DateOnly, e.Reviewed); err != nil {
		return fmt.Errorf("reviewed %q is not a date (YYYY-MM-DD)", e.Reviewed)
	}
	if e.Ecosystem == ecosystemPypi {
		if !pypiVersion.MatchString(e.Version) {
			return fmt.Errorf("version %q is not the version of a pypi package", e.Version)
		}
	} else if e.Version != "" {
		return fmt.Errorf("only a pypi package records a version")
	}
	if e.recordsFiles() {
		if len(e.Files) == 0 {
			return fmt.Errorf("files is empty")
		}
	} else if len(e.Files) != 0 {
		return fmt.Errorf("an entry of %s scope %s records no files", e.Ecosystem, e.Scope)
	}
	paths := map[string]bool{}
	for _, f := range e.Files {
		if f.Path == "" || strings.HasPrefix(f.Path, "/") || strings.Contains(f.Path, "\\") {
			return fmt.Errorf("file path %q is not a relative path with /", f.Path)
		}
		if paths[f.Path] {
			return fmt.Errorf("file %s appears twice", f.Path)
		}
		paths[f.Path] = true
		if !sha256Hex.MatchString(f.SHA256) {
			return fmt.Errorf("file %s: sha256 is not 64 lowercase hex digits", f.Path)
		}
	}
	if e.Supplied != nil {
		return e.Supplied.validate(e)
	}
	return nil
}

// validate checks s, the supplied text of e.
func (s *supplied) validate(e *entry) error {
	if e.Scope != scopeDist {
		return fmt.Errorf("supplied: only an entry of scope dist supplies a license text")
	}
	for _, p := range []string{s.Path, s.Source.Path} {
		if !isLocalSlashPath(p) {
			return fmt.Errorf("supplied: path %q is not a relative path with / inside its directory", p)
		}
	}
	if !sha256Hex.MatchString(s.Source.SHA256) {
		return fmt.Errorf("supplied: source %s: sha256 is not 64 lowercase hex digits", s.Source.Path)
	}
	name := path.Base(s.Path)
	for _, f := range e.Files {
		if f.Path == name {
			return nil
		}
	}
	return fmt.Errorf("supplied: files does not record %s", name)
}

// isLocalSlashPath reports whether p is a relative path with "/" that stays
// inside its base directory.
func isLocalSlashPath(p string) bool {
	return p != "" && !strings.Contains(p, "\\") && path.Clean(p) == p && filepath.IsLocal(filepath.FromSlash(p))
}

// recordsFiles reports whether e records the hashes of its license files:
// every entry except the npm packages used only by the build or the tests
// and the pypi packages.
func (e *entry) recordsFiles() bool {
	switch e.Ecosystem {
	case ecosystemPypi:
		return false
	case ecosystemNpm:
		return e.Scope == scopeDist
	}
	return true
}

// expression is a parsed SPDX license expression: a single identifier, or
// an operator (AND, OR) over two or more operands.
type expression struct {
	id       string
	op       string
	operands []*expression
}

// parseExpression parses an SPDX expression with AND, OR and parentheses.
// AND binds tighter than OR. WITH is not accepted.
func parseExpression(s string) (*expression, error) {
	tokens := tokenizeExpression(s)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("empty expression")
	}
	p := &exprParser{tokens: tokens}
	e, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.tokens) {
		return nil, fmt.Errorf("unexpected %q in %q", p.tokens[p.pos], s)
	}
	return e, nil
}

// tokenizeExpression splits s into identifiers, operators and parentheses.
func tokenizeExpression(s string) []string {
	s = strings.NewReplacer("(", " ( ", ")", " ) ").Replace(s)
	return strings.Fields(s)
}

// exprParser is a recursive descent parser over the tokens of an expression.
type exprParser struct {
	tokens []string
	pos    int
}

func (p *exprParser) peek() string {
	if p.pos < len(p.tokens) {
		return p.tokens[p.pos]
	}
	return ""
}

func (p *exprParser) parseOr() (*expression, error) {
	return p.parseBinary("OR", p.parseAnd)
}

func (p *exprParser) parseAnd() (*expression, error) {
	return p.parseBinary("AND", p.parseAtom)
}

// parseBinary parses operands joined by op.
func (p *exprParser) parseBinary(op string, operand func() (*expression, error)) (*expression, error) {
	first, err := operand()
	if err != nil {
		return nil, err
	}
	operands := []*expression{first}
	for p.peek() == op {
		p.pos++
		next, err := operand()
		if err != nil {
			return nil, err
		}
		operands = append(operands, next)
	}
	if len(operands) == 1 {
		return first, nil
	}
	return &expression{op: op, operands: operands}, nil
}

// identifier matches an SPDX license identifier or a LicenseRef.
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+-]*$`)

func (p *exprParser) parseAtom() (*expression, error) {
	t := p.peek()
	switch {
	case t == "":
		return nil, fmt.Errorf("expression ends early")
	case t == "(":
		p.pos++
		e, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek() != ")" {
			return nil, fmt.Errorf("missing )")
		}
		p.pos++
		return e, nil
	case t == "AND" || t == "OR" || t == "WITH" || t == ")":
		return nil, fmt.Errorf("unexpected %q", t)
	case !identifier.MatchString(t):
		return nil, fmt.Errorf("%q is not a license identifier", t)
	}
	p.pos++
	return &expression{id: t}, nil
}

// ids returns every identifier of e.
func (e *expression) ids() []string {
	if e.op == "" {
		return []string{e.id}
	}
	var ids []string
	for _, o := range e.operands {
		ids = append(ids, o.ids()...)
	}
	return ids
}

// satisfiedBy reports whether e holds when only the identifiers in allowed
// may be chosen: an identifier must be allowed, AND needs every operand and
// OR needs one. Identifiers compare without regard to case.
func (e *expression) satisfiedBy(allowed []string) bool {
	switch e.op {
	case "":
		for _, a := range allowed {
			if strings.EqualFold(a, e.id) {
				return true
			}
		}
		return false
	case "AND":
		for _, o := range e.operands {
			if !o.satisfiedBy(allowed) {
				return false
			}
		}
		return true
	default:
		for _, o := range e.operands {
			if o.satisfiedBy(allowed) {
				return true
			}
		}
		return false
	}
}

// deniedIDs returns the identifiers of ids that match a pattern of deny: the
// same identifier, or for a pattern ending in "*" an identifier starting with
// the rest. Matching ignores case.
func deniedIDs(ids, deny []string) []string {
	var out []string
	for _, id := range ids {
		for _, p := range deny {
			prefix, wildcard := strings.CutSuffix(p, "*")
			if (wildcard && len(id) >= len(prefix) && strings.EqualFold(id[:len(prefix)], prefix)) ||
				(!wildcard && strings.EqualFold(id, p)) {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

// looseIDs returns the license identifiers of a license field of a
// package.json, which may not be a valid expression: the words other than
// the operators and parentheses.
func looseIDs(s string) []string {
	var ids []string
	for _, t := range tokenizeExpression(s) {
		switch t {
		case "(", ")", "AND", "OR", "WITH", "and", "or":
			continue
		}
		ids = append(ids, t)
	}
	return ids
}
