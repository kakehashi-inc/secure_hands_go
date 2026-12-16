package workers

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"secure_hands/app/modules/cli"
)

// cliCommand is a command of the CLI that has no subcommands: its words
// ("user list") and its node.
type cliCommand struct {
	name string
	node *kong.Node
}

// cliCommands returns the root node of the command tree of the CLI and its
// commands that have no subcommands, in the order of the help.
func cliCommands(t *testing.T) (*kong.Node, []cliCommand) {
	t.Helper()
	var root cli.Commands
	p, err := kong.New(&root, kong.Vars(cli.HelpVars))
	if err != nil {
		t.Fatal(err)
	}
	var out []cliCommand
	var walk func(n *kong.Node, words []string)
	walk = func(n *kong.Node, words []string) {
		leaf := true
		for _, child := range n.Children {
			if child.Type == kong.CommandNode {
				leaf = false
				walk(child, append(slices.Clone(words), child.Name))
			}
		}
		if leaf && n.Type == kong.CommandNode {
			out = append(out, cliCommand{name: strings.Join(words, " "), node: n})
		}
	}
	walk(p.Model.Node, nil)
	return p.Model.Node, out
}

// commandMode is how a command of the CLI relates to the remote mode.
type commandMode int

const (
	// modeBoth: the command runs in the local and in the remote mode.
	modeBoth commandMode = iota
	// modeLocal: the command rejects --remote ([L]).
	modeLocal
	// modeRemote: the command requires --remote ([R]).
	modeRemote
	// modeConnection: remote login, logout and status, which manage the
	// connection of the remote mode and take no --remote.
	modeConnection
	// modePublic: the command uses the public routes of a site, with or
	// without --remote.
	modePublic
)

// modeOf returns the mode of c from the checks that CheckCommand applies
// to the connection flags before a command runs.
func modeOf(c cliCommand) commandMode {
	cmd := c.node.Target.Addr().Interface()
	caFile := "ca.pem"
	remoteErr := cli.CheckCommand(cmd, cli.ConnFlags{Remote: true})
	localErr := cli.CheckCommand(cmd, cli.ConnFlags{})
	publicErr := cli.CheckCommand(cmd, cli.ConnFlags{CAFile: &caFile})
	switch {
	case remoteErr != nil && strings.Contains(remoteErr.Error(), "remote login"):
		return modeConnection
	case remoteErr != nil:
		return modeLocal
	case localErr != nil:
		return modeRemote
	case publicErr == nil:
		return modePublic
	}
	return modeBoth
}

// operationCommands returns, for each command that the x-sh-cli of an
// operation of Documents/openapi.json names, the ids of those operations.
func operationCommands(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile("../../Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			CLI         any    `json:"x-sh-cli"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, item := range doc.Paths {
		for _, op := range item {
			switch c := op.CLI.(type) {
			case string:
				out[c] = append(out[c], op.OperationID)
			case []any:
				for _, v := range c {
					s, _ := v.(string)
					out[s] = append(out[s], op.OperationID)
				}
			}
		}
	}
	return out
}

// pendingCommands returns the commands that x-sh-cli names only for
// operations of pendingOperationsFile, which the CLI does not have yet.
func pendingCommands(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(pendingOperationsFile)
	if err != nil {
		t.Fatal(err)
	}
	pending := strings.Fields(string(raw))
	var out []string
	for name, ids := range operationCommands(t) {
		if !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(pending, id) }) {
			out = append(out, name)
		}
	}
	return out
}

// checkRemoteCommands checks that every command of the CLI that the remote
// mode has succeeded in the remote mode in the scenario of rt. The commands
// of the local mode only are left out, and so are remote login, logout and
// status, which set up the remote mode itself (app/modules/cli tests them),
// and the commands whose operations all wait in pendingOperationsFile.
func checkRemoteCommands(t *testing.T, rt *recordingTransport) {
	t.Helper()
	pending := pendingCommands(t)
	checked := 0
	_, commands := cliCommands(t)
	for _, c := range commands {
		switch modeOf(c) {
		case modeLocal, modeConnection:
			continue
		}
		if slices.Contains(pending, c.name) {
			continue
		}
		checked++
		if !rt.succeeded[c.name] {
			t.Errorf("%s did not succeed in the remote mode", c.name)
		}
	}
	if checked < 100 {
		t.Errorf("checked only %d commands of the remote mode", checked)
	}
}

// correspondenceRow is a row of the table of the screen operations and the
// CLI commands in Documents/システム仕様.md.
type correspondenceRow struct {
	line                            int
	screen, operation, api, command string
	local, remote                   string
}

// correspondenceTableHeading starts the section of the table in
// Documents/システム仕様.md; the next heading of the same level ends it.
const correspondenceTableHeading = "## 12. 画面の操作と CLI の対応表"

// readCorrespondenceRows returns the rows of the tables of the section
// correspondenceTableHeading, without the header and separator rows.
func readCorrespondenceRows(t *testing.T) []correspondenceRow {
	t.Helper()
	raw, err := os.ReadFile("../../Documents/システム仕様.md")
	if err != nil {
		t.Fatal(err)
	}
	var rows []correspondenceRow
	in := false
	for i, line := range strings.Split(string(raw), "\n") {
		switch {
		case line == correspondenceTableHeading:
			in = true
			continue
		case in && strings.HasPrefix(line, "## "):
			in = false
		}
		if !in || !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") || strings.HasPrefix(line, "| 画面 |") {
			continue
		}
		cells := strings.Split(strings.Trim(strings.ReplaceAll(line, `\|`, "\x00"), "|"), "|")
		if len(cells) != 6 {
			t.Errorf("line %d has %d cells: %s", i+1, len(cells), line)
			continue
		}
		for j, c := range cells {
			cells[j] = strings.TrimSpace(strings.ReplaceAll(c, "\x00", "|"))
		}
		rows = append(rows, correspondenceRow{line: i + 1, screen: cells[0], operation: cells[1], api: cells[2],
			command: cells[3], local: cells[4], remote: cells[5]})
	}
	return rows
}

// Patterns of the cells of the table: a code span, an operation of the API,
// and the long and short flags of a command line.
var (
	codeSpanPattern  = regexp.MustCompile("`([^`]+)`")
	operationPattern = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) (/[^?\s]*)`)
	longFlagPattern  = regexp.MustCompile(`(?:^|[\s\[(|])--([a-z0-9][a-z0-9-]*)`)
	shortFlagPattern = regexp.MustCompile(`(?:^|[\s\[(|])-([a-zA-Z])(?:$|[\s\])|])`)
	pathParamPattern = regexp.MustCompile(`\{[^}]+\}`)
)

// globalFlags are the flags of the executable that every command takes.
var globalFlags = []string{"data-dir", "quiet", "json", "remote", "server", "api-key-file", "ca-file", "allow-http", "help"}

// resolveCommand returns the command of the CLI that the leading words of
// span name, or nil when its first word is not a command.
func resolveCommand(root *kong.Node, span string) *kong.Node {
	node := root
	for _, word := range strings.Fields(span) {
		i := slices.IndexFunc(node.Children, func(n *kong.Node) bool { return n.Type == kong.CommandNode && n.Name == word })
		if i < 0 {
			break
		}
		node = node.Children[i]
	}
	if node == root {
		return nil
	}
	return node
}

// hasFlag reports whether node or its parents have the long flag name (a
// negatable flag also as "no-" and its name), or the short flag short.
func hasFlag(node *kong.Node, name string, short rune) bool {
	if short == 'q' || slices.Contains(globalFlags, name) {
		return true
	}
	for _, group := range node.AllFlags(false) {
		for _, f := range group {
			switch {
			case short != 0 && f.Short == short,
				name != "" && f.Name == name,
				name != "" && f.Tag.Negatable == "_" && "no-"+f.Name == name,
				name != "" && f.Tag.Negatable != "" && f.Tag.Negatable == name:
				return true
			}
		}
	}
	return false
}

// TestCorrespondenceTable checks every row of the table of the screen
// operations and the CLI commands against the API description and the
// command tree: each operation of the API column is an operation of
// Documents/openapi.json, and every operation is in the table; each command
// of the CLI column is a command without subcommands that has the flags
// that the row names, with the local and remote columns of its mode; every
// row of a screen operation has a command, except the operations that only
// move within a screen and the rows "対応なし", whose operations the CLI
// never calls (x-sh-cli "-"); and every command of the CLI is in the table.
func TestCorrespondenceTable(t *testing.T) {
	root, commands := cliCommands(t)
	modes := map[*kong.Node]commandMode{}
	for _, c := range commands {
		modes[c.node] = modeOf(c)
	}

	raw, err := os.ReadFile("../../Documents/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			CLI any `json:"x-sh-cli"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	type operation struct{ method, path string }
	withoutCLI := map[operation]bool{}
	for path, item := range doc.Paths {
		for method, op := range item {
			key := operation{strings.ToUpper(method), pathParamPattern.ReplaceAllString(path, "{}")}
			withoutCLI[key] = op.CLI == "-"
		}
	}

	pending := pendingCommands(t)

	rows := readCorrespondenceRows(t)
	if len(rows) < 150 {
		t.Fatalf("the table has only %d rows", len(rows))
	}
	listed := map[operation]bool{}
	named := map[*kong.Node]bool{}
	screenRows, unsupported := 0, 0
	for _, row := range rows {
		where := fmt.Sprintf("line %d (%s)", row.line, row.operation)
		for _, v := range []string{row.local, row.remote} {
			if v != "○" && v != "-" && v != "公開" {
				t.Errorf("%s: mode column %q", where, v)
			}
		}
		var ops []operation
		for _, m := range codeSpanPattern.FindAllStringSubmatch(row.api, -1) {
			if strings.HasPrefix(row.api, "なし") {
				// The operations of the control socket, outside the API.
				break
			}
			if o := operationPattern.FindStringSubmatch(m[1]); o != nil {
				key := operation{o[1], pathParamPattern.ReplaceAllString(o[2], "{}")}
				if _, ok := withoutCLI[key]; !ok {
					t.Errorf("%s: %s %s is not an operation of the API", where, o[1], o[2])
				}
				listed[key] = true
				ops = append(ops, key)
			}
		}

		withinScreen := strings.Contains(row.operation, "画面内の操作")
		noCLI := strings.HasPrefix(row.command, "対応なし")
		var commands []*kong.Node
		var last *kong.Node
		for _, m := range codeSpanPattern.FindAllStringSubmatch(row.command, -1) {
			span := m[1]
			node := last
			if !strings.HasPrefix(span, "-") {
				if node = resolveCommand(root, span); node == nil {
					continue
				}
				if _, ok := modes[node]; !ok && slices.ContainsFunc(pending, func(c string) bool {
					return span == c || strings.HasPrefix(span, c+" ")
				}) {
					last = nil
					continue
				}
				last = node
				named[node] = true
				if !noCLI {
					commands = append(commands, node)
				}
			}
			if node == nil {
				if !slices.ContainsFunc(pending, func(c string) bool { return strings.Contains(row.command, "`"+c) }) {
					t.Errorf("%s: %q names no command", where, span)
				}
				continue
			}
			if _, ok := modes[node]; !ok {
				t.Errorf("%s: %q is not a complete command", where, span)
				continue
			}
			for _, f := range longFlagPattern.FindAllStringSubmatch(span, -1) {
				if !hasFlag(node, f[1], 0) {
					t.Errorf("%s: %q: %s has no flag --%s", where, span, strings.TrimSpace(node.Path()), f[1])
				}
			}
			for _, f := range shortFlagPattern.FindAllStringSubmatch(span, -1) {
				if !hasFlag(node, "", rune(f[1][0])) {
					t.Errorf("%s: %q: %s has no flag -%s", where, span, strings.TrimSpace(node.Path()), f[1])
				}
			}
		}

		if row.screen != "-" {
			screenRows++
		}
		switch {
		case noCLI:
			if row.local != "-" || row.remote != "-" {
				t.Errorf("%s: a row without a command has the modes %s and %s", where, row.local, row.remote)
			}
			for _, o := range ops {
				if !withoutCLI[o] {
					t.Errorf("%s: %s %s has x-sh-cli, but the row has no command", where, o.method, o.path)
				}
			}
			if row.screen != "-" {
				unsupported++
			}
			continue
		case withinScreen:
			continue
		case len(commands) == 0:
			if !slices.ContainsFunc(pending, func(c string) bool { return strings.Contains(row.command, "`"+c) }) {
				t.Errorf("%s: the operation has no command", where)
			}
			continue
		case row.local == "-" && row.remote == "-":
			t.Errorf("%s: a row with a command is in neither mode", where)
		}
		for _, node := range commands {
			mode := modes[node]
			ok := true
			switch mode {
			case modeLocal:
				ok = row.local == "○" && row.remote == "-"
			case modeRemote, modeConnection:
				ok = row.local == "-" && row.remote == "○"
			case modePublic:
				// A public operation that also works on IDs (file download).
				ok = row.local != "-" && row.remote != "-"
			}
			if !ok {
				t.Errorf("%s: %s is listed as local %s and remote %s", where, strings.TrimSpace(node.Path()), row.local, row.remote)
			}
		}
	}

	for o := range withoutCLI {
		if !listed[o] {
			t.Errorf("%s %s is in no row of the table", o.method, o.path)
		}
	}
	for node := range modes {
		if !named[node] {
			t.Errorf("%s is in no row of the table", strings.TrimSpace(node.Path()))
		}
	}
	// The screen operations without a command: the sign-in, its code, the
	// re-authentication, the sign-out, the notifications and the preview.
	if screenRows < 100 || unsupported != 6 {
		t.Errorf("%d rows of screen operations, %d of them without a command", screenRows, unsupported)
	}
}

// localOnlyHelp matches the help of a command that runs in the local mode
// only, such as "... (local mode only)" or "... (server stopped, local mode
// only)", and not a note on some of its flags.
var localOnlyHelp = regexp.MustCompile(`\((?:[a-z][a-z ]*, )?local mode only\)$`)

// TestCommandModeHelp checks that the help of every command of the local
// or the remote mode only says so, on the command or on a parent command,
// and that a command whose help ends with the local mode only
// (localOnlyHelp) or "(remote mode only)" has that mode.
func TestCommandModeHelp(t *testing.T) {
	_, commands := cliCommands(t)
	for _, c := range commands {
		mode := modeOf(c)
		var helps []string
		for n := c.node; n != nil && n.Type == kong.CommandNode; n = n.Parent {
			helps = append(helps, n.Help)
		}
		says := func(text string) bool {
			return slices.ContainsFunc(helps, func(h string) bool { return strings.Contains(h, text) })
		}
		switch {
		case localOnlyHelp.MatchString(c.node.Help) && mode != modeLocal,
			strings.HasSuffix(c.node.Help, "(remote mode only)") && mode != modeRemote:
			t.Errorf("%s: the help %q does not match the mode", c.name, c.node.Help)
		case mode == modeLocal && !says("local mode only"):
			t.Errorf("%s: the help does not say that it runs in the local mode only", c.name)
		case mode == modeRemote && !says("remote mode only"):
			t.Errorf("%s: the help does not say that it runs in the remote mode only", c.name)
		}
	}
}
