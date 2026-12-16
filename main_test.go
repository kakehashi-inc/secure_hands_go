package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"secure_hands/app/modules"
)

// runArgs runs the command line args and returns the exit code and output.
func runArgs(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestRunVersion(t *testing.T) {
	code, out, errOut := runArgs("version")
	if code != 0 || out != version+"\n" || errOut != "" {
		t.Errorf("version = %d %q %q", code, out, errOut)
	}
	// The version is that of the executable, also with --remote.
	if code, out, errOut := runArgs("--remote", "-q", "version"); code != 0 || out != version+"\n" || errOut != "" {
		t.Errorf("--remote -q version = %d %q %q", code, out, errOut)
	}
	code, out, _ = runArgs("--json", "version")
	var v map[string]string
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v["version"] != version {
		t.Errorf("--json version = %d %q", code, out)
	}
}

func TestRunLicenses(t *testing.T) {
	code, out, errOut := runArgs("licenses")
	if code != 0 || errOut != "" {
		t.Fatalf("licenses = %d %q", code, errOut)
	}
	license := strings.Index(out, "Apache License\n                           Version 2.0, January 2004")
	notice := strings.Index(out, "SecureHands\nCopyright 2026 ")
	thirdParty := strings.Index(out, "SecureHands - third-party licenses\n")
	if license < 0 || notice < license || thirdParty < notice || !strings.Contains(out, "\nGo (runtime and standard library)\n") {
		t.Errorf("licenses prints the texts at %d, %d and %d", license, notice, thirdParty)
	}
	code, out, _ = runArgs("licenses", "--file", "notice")
	if code != 0 || !strings.HasPrefix(out, "SecureHands\nCopyright 2026 ") || strings.Contains(out, "Apache License") {
		t.Errorf("licenses --file notice = %d %q", code, out)
	}
}

func TestRunHelp(t *testing.T) {
	code, out, errOut := runArgs("--help")
	if code != 0 || !strings.Contains(out, "Usage: secure_hands") || errOut != "" {
		t.Errorf("--help = %d %q %q", code, out, errOut)
	}
	code, out, _ = runArgs("service", "start", "--help")
	if code != 0 || !strings.Contains(out, "--listen=ADDR") || !strings.Contains(out, "--port=N") {
		t.Errorf("service start --help = %d %q", code, out)
	}
	code, out, _ = runArgs("setup", "--help")
	if code != 0 || !strings.Contains(out, "--public-url=URL") || !strings.Contains(out, "--port=N") ||
		!strings.Contains(out, "(default: 8080)") || !strings.Contains(out, "--no-admin") ||
		!strings.Contains(out, "--admin-password-file=FILE|-") || !strings.Contains(out, "--s3-secret-file=FILE|-") ||
		!strings.Contains(out, "--skip-check") {
		t.Errorf("setup --help = %d %q", code, out)
	}
}

func TestRunFlagErrors(t *testing.T) {
	code, out, errOut := runArgs("-q", "--json", "version")
	if code != 2 || out != "" || errOut != "Error: --quiet and --json cannot be used together\n" {
		t.Errorf("-q --json = %d %q %q", code, out, errOut)
	}

	// A command line kong cannot parse prints the usage to stdout and the
	// error to stderr as text, even with --json.
	for _, args := range [][]string{{"bogus"}, {"--json", "bogus"}, {"service", "start", "--port", "x"}} {
		code, out, errOut = runArgs(args...)
		if code != 80 || !strings.Contains(out, "Usage: secure_hands") ||
			!strings.HasPrefix(errOut, "Error: ") || strings.Count(errOut, "\n") != 1 {
			t.Errorf("%q = %d %q %q", args, code, out, errOut)
		}
	}
}

// commandPattern matches a command line of the program in a message: the
// program name followed by one or more arguments, a double-quoted argument
// counting as one.
var commandPattern = regexp.MustCompile(`\bsecure_hands((?: (?:"[^"]*"|[^\s"',;]+))+)`)

// argumentPattern matches one argument of a command line of commandPattern.
var argumentPattern = regexp.MustCompile(`"[^"]*"|[^\s"]+`)

// guidanceCommands returns the arguments of every command line that text
// names. A placeholder such as <email> becomes a sample value, and a period
// that ends the sentence is not part of the last argument.
func guidanceCommands(text string) [][]string {
	var commands [][]string
	for _, m := range commandPattern.FindAllStringSubmatch(text, -1) {
		var args []string
		for _, tok := range argumentPattern.FindAllString(m[1], -1) {
			switch {
			case strings.HasPrefix(tok, `"`):
				tok = strings.Trim(tok, `"`)
			case strings.HasPrefix(tok, "<") && strings.HasSuffix(tok, ">"):
				tok = "user@example.org"
			}
			args = append(args, tok)
		}
		if n := len(args) - 1; n >= 0 {
			args[n] = strings.TrimSuffix(args[n], ".")
		}
		commands = append(commands, args)
	}
	return commands
}

func TestGuidanceCommandsParse(t *testing.T) {
	old := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(old)
		_ = modules.SetDataDir("")
	})
	dir := filepath.Join(t.TempDir(), "my data")
	code, out, errOut := runArgs("--data-dir", dir, "--json", "setup", "--public-url", "https://files.example.org",
		"--exposure", "proxy", "--no-admin")
	var res struct {
		NextSteps []string `json:"next_steps"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil {
		t.Fatalf("setup = %d %q %q", code, out, errOut)
	}
	texts := append(res.NextSteps, modules.NotSetUpMessage, modules.NoAdminWarning)
	_, _, errOut = runArgs("--data-dir", dir, "setup", "--set", "smtp.password=x")
	texts = append(texts, errOut)

	found := 0
	for _, text := range texts {
		for _, args := range guidanceCommands(text) {
			found++
			var c CLI
			parser, err := newParser(&c, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parser.Parse(args); err != nil {
				t.Errorf("%q names %q, which does not parse: %v", text, args, err)
			}
		}
	}
	if found < 2 {
		t.Errorf("found %d command lines in %q", found, texts)
	}
	if got := guidanceCommands(`stop it with "secure_hands service stop", then run secure_hands setup.`); len(got) != 2 ||
		strings.Join(got[0], " ") != "service stop" || strings.Join(got[1], " ") != "setup" {
		t.Errorf("guidanceCommands = %q", got)
	}
}

// TestCLIOperationCommandsExist checks that every command named in the
// x-sh-cli of an operation of Documents/openapi.json that has a route
// (it is not in testdata/pending_operations.txt) is a command of the CLI,
// except the commands of testdata/pending_cli_commands.txt, which the
// document names and the CLI does not have yet.
func TestCLIOperationCommandsExist(t *testing.T) {
	raw, err := os.ReadFile("Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	pendingRaw, err := os.ReadFile("testdata/pending_operations.txt")
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(pendingRaw))
	pendingCommands := readPendingCommands(t, "testdata/pending_cli_commands.txt")
	named := map[string]bool{}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			CLI         any    `json:"x-sh-cli"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var c CLI
	parser, err := newParser(&c, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for path, item := range doc.Paths {
		for method, op := range item {
			if op.OperationID == "" || slices.Contains(pending, op.OperationID) {
				continue
			}
			var names []string
			switch v := op.CLI.(type) {
			case string:
				names = []string{v}
			case []any:
				for _, s := range v {
					name, _ := s.(string)
					names = append(names, name)
				}
			}
			for _, name := range names {
				named[name] = true
				if name == "-" || slices.Contains(pendingCommands, name) {
					continue
				}
				checked++
				if !isCommand(parser.Model.Node, name) {
					t.Errorf("%s %s lists %q, which is not a command", strings.ToUpper(method), path, name)
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no operation lists a command")
	}
	for _, name := range pendingCommands {
		switch {
		case !named[name]:
			t.Errorf("pending command %q is not named in the document", name)
		case isCommand(parser.Model.Node, name):
			t.Errorf("pending command %q is a command: remove it from the list", name)
		}
	}
}

// isCommand reports whether the words of name lead from node to a command.
func isCommand(node *kong.Node, name string) bool {
	for _, word := range strings.Fields(name) {
		i := slices.IndexFunc(node.Children, func(n *kong.Node) bool { return n.Name == word })
		if i < 0 {
			return false
		}
		node = node.Children[i]
	}
	return true
}

// readPendingCommands reads the commands of a list whose lines are sorted
// and without duplicates: a line is a command, or "COMMAND: OPERATION_ID"
// for an operation that an existing command does not call yet, which is
// not returned.
func readPendingCommands(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines, out []string
	for line := range strings.Lines(string(raw)) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
			if !strings.Contains(line, ":") {
				out = append(out, line)
			}
		}
	}
	if !slices.IsSorted(lines) || len(slices.Compact(slices.Clone(lines))) != len(lines) {
		t.Errorf("%s is not sorted or has duplicates", path)
	}
	return out
}
