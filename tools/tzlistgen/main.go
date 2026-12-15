// Command tzlistgen generates app/modules/i18n/tzdb_gen.go, the list of time
// zone candidates and their aliases, from an IANA tzdata archive
// (tzdataYYYYx.tar.gz). The archive must be the release named by DATA in
// $(go env GOROOT)/lib/time/update.bash. The tool reads only the file given
// on the command line and uses no network.
//
// Usage:
//
//	go run ./tools/tzlistgen -o app/modules/i18n/tzdb_gen.go tzdata2026c.tar.gz
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// linkFiles are the archive files whose Link lines become aliases. backzone
// is not read, matching the tzdata that the Go toolchain embeds.
var linkFiles = []string{
	"africa", "antarctica", "asia", "australasia", "europe",
	"northamerica", "southamerica", "etcetera", "backward",
}

// utcZone is the candidate that every UTC and GMT spelling normalizes to.
const utcZone = "UTC"

// utcAliases are the names mapped to utcZone, replacing the links of the
// archive (which point to Etc/UTC and Etc/GMT).
var utcAliases = []string{
	"Etc/UTC", "Etc/UCT", "Etc/Universal", "Etc/Zulu", "UCT", "Universal", "Zulu",
	"Etc/GMT", "Etc/GMT0", "Etc/GMT+0", "Etc/GMT-0", "GMT", "GMT0", "GMT+0", "GMT-0",
	"Etc/Greenwich", "Greenwich",
}

// maxMemberBytes caps the size of an archive member that is read.
const maxMemberBytes = 4 << 20

func main() {
	out := flag.String("o", "app/modules/i18n/tzdb_gen.go", "output Go file")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: tzlistgen [-o FILE] tzdataYYYYx.tar.gz")
		os.Exit(2)
	}
	src, err := generateFromArchive(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(6)
	}
	fmt.Println("wrote", *out)
}

// generateFromArchive reads the archive at path and returns the Go source.
func generateFromArchive(path string) ([]byte, error) {
	files, err := readArchive(path)
	if err != nil {
		return nil, err
	}
	db, err := build(files)
	if err != nil {
		return nil, err
	}
	return db.source()
}

// readArchive returns the members of the gzip-compressed tar archive at path
// that the generator uses: version, zone.tab and the link files.
func readArchive(path string) (map[string][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	wanted := map[string]bool{"version": true, "zone.tab": true}
	for _, name := range linkFiles {
		wanted[name] = true
	}
	files := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || !wanted[h.Name] {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxMemberBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxMemberBytes {
			return nil, fmt.Errorf("%s is larger than %d bytes", h.Name, maxMemberBytes)
		}
		files[h.Name] = data
	}
	return files, nil
}

// tzdb is the generated content.
type tzdb struct {
	version string
	zones   []string
	aliases map[string]string
}

// build computes the candidates and aliases from the archive members.
func build(files map[string][]byte) (*tzdb, error) {
	for _, name := range append([]string{"version", "zone.tab"}, linkFiles...) {
		if _, ok := files[name]; !ok {
			return nil, fmt.Errorf("the archive has no %s", name)
		}
	}
	version := strings.TrimSpace(string(files["version"]))
	if version == "" || strings.ContainsAny(version, " \t\n") {
		return nil, fmt.Errorf("unexpected version %q", version)
	}
	zones, err := zoneTab(files["zone.tab"])
	if err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, name := range linkFiles {
		if err := readLinks(files[name], links); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	isZone := map[string]bool{utcZone: true}
	for _, z := range zones {
		isZone[z] = true
	}
	aliases := map[string]string{}
	for alias := range links {
		if isZone[alias] {
			continue
		}
		if target, ok := resolve(alias, links, isZone); ok {
			aliases[alias] = target
		}
	}
	for _, alias := range utcAliases {
		aliases[alias] = utcZone
	}
	slices.Sort(zones)
	return &tzdb{version: version, zones: append([]string{utcZone}, zones...), aliases: aliases}, nil
}

// zoneTab returns the zone names of zone.tab (the third column).
func zoneTab(data []byte) ([]string, error) {
	seen := map[string]bool{}
	var zones []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 || fields[2] == "" {
			return nil, fmt.Errorf("zone.tab: malformed line %q", line)
		}
		if !seen[fields[2]] && fields[2] != utcZone {
			seen[fields[2]] = true
			zones = append(zones, fields[2])
		}
	}
	return zones, sc.Err()
}

// readLinks adds the "Link TARGET ALIAS" lines of data to links.
func readLinks(data []byte, links map[string]string) error {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "Link" {
			continue
		}
		if len(fields) != 3 {
			return fmt.Errorf("malformed link line %q", sc.Text())
		}
		links[fields[2]] = fields[1]
	}
	return sc.Err()
}

// resolve follows the links from name until it reaches a candidate zone. It
// reports false when the chain ends outside the candidates or loops.
func resolve(name string, links map[string]string, isZone map[string]bool) (string, bool) {
	for range len(links) + 1 {
		target, ok := links[name]
		if !ok {
			return "", false
		}
		if isZone[target] {
			return target, true
		}
		name = target
	}
	return "", false
}

// source returns the formatted Go source of db.
func (db *tzdb) source() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by tools/tzlistgen; DO NOT EDIT.\n\n")
	b.WriteString("package i18n\n\n")
	b.WriteString("// TZDataVersion is the IANA tzdata release of Zones and Aliases.\n")
	fmt.Fprintf(&b, "const TZDataVersion = %s\n\n", strconv.Quote(db.version))
	b.WriteString("// Zones are the time zone candidates: UTC first, then the names of\n")
	b.WriteString("// zone.tab in lexical order.\n")
	b.WriteString("var Zones = []string{\n")
	for _, z := range db.zones {
		fmt.Fprintf(&b, "\t%s,\n", strconv.Quote(z))
	}
	b.WriteString("}\n\n")
	b.WriteString("// Aliases maps other names of a zone to its candidate in Zones.\n")
	b.WriteString("var Aliases = map[string]string{\n")
	keys := make([]string, 0, len(db.aliases))
	for k := range db.aliases {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "\t%s: %s,\n", strconv.Quote(k), strconv.Quote(db.aliases[k]))
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}
