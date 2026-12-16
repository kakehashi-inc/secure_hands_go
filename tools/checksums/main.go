// Command checksums writes the SHA-256 of files in the format that
// "sha256sum -c" and "shasum -a 256 -c" read: one line per file with 64
// lowercase hex digits, two spaces and the base name of the file, sorted by
// name. It uses only the standard library.
//
// Usage:
//
//	go run ./tools/checksums [-o FILE] FILE...
//
// Without -o the lines go to the standard output. Exit codes: 0 success,
// 2 invalid arguments, 6 a file could not be read or written.
package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Exit codes.
const (
	exitSuccess  = 0
	exitArgument = 2
	exitFileIO   = 6
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run parses args, writes the checksums and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checksums", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "write the checksums to `FILE` instead of the standard output")
	if err := fs.Parse(args); err != nil {
		return exitArgument
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "Error: no file given; usage: checksums [-o FILE] FILE...")
		return exitArgument
	}
	names := map[string]string{}
	for _, p := range fs.Args() {
		name := filepath.Base(p)
		if strings.ContainsAny(name, "\n\\") {
			fmt.Fprintf(stderr, "Error: the file name %q cannot be written in a checksum file\n", name)
			return exitArgument
		}
		if other, ok := names[name]; ok {
			fmt.Fprintf(stderr, "Error: %s and %s have the same name\n", other, p)
			return exitArgument
		}
		names[name] = p
	}
	text, err := checksums(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFileIO
	}
	if *out == "" {
		fmt.Fprint(stdout, text)
		return exitSuccess
	}
	if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return exitFileIO
	}
	fmt.Fprintf(stdout, "wrote %s (%d files)\n", *out, len(names))
	return exitSuccess
}

// checksums returns the checksum lines of the files at paths, sorted by
// base name.
func checksums(paths []string) (string, error) {
	type line struct {
		name string
		sum  [sha256.Size]byte
	}
	lines := make([]line, 0, len(paths))
	for _, p := range paths {
		sum, err := fileSHA256(p)
		if err != nil {
			return "", err
		}
		lines = append(lines, line{filepath.Base(p), sum})
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].name < lines[j].name })
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "%x  %s\n", l.sum, l.name)
	}
	return b.String(), nil
}

// fileSHA256 returns the SHA-256 of the file at p.
func fileSHA256(p string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := os.Open(p)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	h.Sum(sum[:0])
	return sum, nil
}
