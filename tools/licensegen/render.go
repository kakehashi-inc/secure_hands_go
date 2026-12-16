package main

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// separator starts each component of the notices.
var separator = strings.Repeat("=", 80)

// noticesHeader is the beginning of THIRD_PARTY_LICENSES.txt.
const noticesHeader = `SecureHands - third-party licenses

SecureHands includes the third-party software listed below: the Go
distribution, Go modules, npm packages and assets, in this order. Each
component shows its name, its license as an SPDX expression, and the
license files that come with it.
`

// ecosystemOrder is the order of the ecosystems in the notices.
var ecosystemOrder = map[string]int{ecosystemGoStdlib: 0, ecosystemGo: 1, ecosystemNpm: 2, ecosystemAsset: 3, ecosystemPypi: 4}

// sortDependencies sorts deps by ecosystem (the Go distribution, Go modules,
// npm packages, assets) and then by name.
func sortDependencies(deps []*dependency) {
	sort.SliceStable(deps, func(i, j int) bool {
		if oi, oj := ecosystemOrder[deps[i].ecosystem], ecosystemOrder[deps[j].ecosystem]; oi != oj {
			return oi < oj
		}
		return deps[i].name < deps[j].name
	})
}

// renderNotices returns THIRD_PARTY_LICENSES.txt for the dist dependencies of
// deps, with the licenses of their entries. The text is UTF-8 with LF line
// ends and has no versions, so it changes only when a component or one of
// its license files changes.
func renderNotices(deps []*dependency, a *approved) ([]byte, error) {
	licenses := map[entryKey]string{}
	for _, e := range a.Entries {
		licenses[entryKey{e.Ecosystem, e.Name}] = e.License
	}
	var dist []*dependency
	for _, d := range deps {
		if d.scope == scopeDist {
			dist = append(dist, d)
		}
	}
	sortDependencies(dist)

	var b bytes.Buffer
	b.WriteString(noticesHeader)
	for _, d := range dist {
		license, ok := licenses[d.key()]
		if !ok {
			return nil, fmt.Errorf("%s %s has no entry", d.ecosystem, d.name)
		}
		fmt.Fprintf(&b, "\n%s\n%s\nLicense: %s\n", separator, d.name, license)
		for _, f := range d.files {
			text, err := normalizeText(f.data)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %s: %w", d.ecosystem, d.name, f.path, err)
			}
			fmt.Fprintf(&b, "\nFile: %s\n\n%s", f.path, text)
		}
	}
	return b.Bytes(), nil
}

// normalizeText returns data as text without a byte order mark, with LF line
// ends and with exactly one line end at the end. Data that is not UTF-8 is
// an error.
func normalizeText(data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", fmt.Errorf("not UTF-8")
	}
	s := strings.TrimPrefix(string(data), "\ufeff")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.TrimRight(s, "\n") + "\n", nil
}
