// Package cli implements the commands of the command line. The kong
// top-level structure and the global flags live in main.go; each command group
// has one file here.
package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/width"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// Env is passed to every command's Run method. It carries the output mode
// chosen with the global flags, the streams to read from and write to, and
// the connection flags of the remote mode.
type Env struct {
	Mode   modules.OutputMode
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Terminal is true when the standard input and the standard output are
	// both terminals.
	Terminal bool
	// Conn are the global flags that choose the remote mode and its server.
	Conn ConnFlags
	// ReadSecret reads one answer without echo after printing prompt; nil
	// reads it from the terminal of the standard input.
	ReadSecret func(prompt string) (string, error)
	// PublicTransport sends the requests of the public operations; nil
	// sends them over the network.
	PublicTransport http.RoundTripper

	// backend is the Backend of the run, opened by the first command that
	// needs it.
	backend Backend
	// openBackend opens the Backend of the run; nil opens the local or the
	// remote backend that Conn selects.
	openBackend func(*Env) (Backend, error)
	// loc is the time zone of the dates shown, once known.
	loc *time.Location
}

// NewEnv returns an Env reading the standard input of the process and
// writing to stdout and stderr in mode.
func NewEnv(mode modules.OutputMode, stdout, stderr io.Writer) *Env {
	return &Env{
		Mode:     mode,
		Stdin:    os.Stdin,
		Stdout:   stdout,
		Stderr:   stderr,
		Terminal: isTerminal(os.Stdin) && isTerminal(stdout),
	}
}

// WithBackend makes the commands run on env use b instead of the backend
// that the connection flags select.
func (e *Env) WithBackend(b Backend) *Env {
	e.openBackend = func(*Env) (Backend, error) { return b, nil }
	return e
}

// Close releases the backend of the run.
func (e *Env) Close() {
	if e.backend != nil {
		e.backend.Close()
		e.backend = nil
	}
}

// Interactive reports whether a command may ask questions: both standard
// streams are terminals and neither -q nor --json is given.
func (e *Env) Interactive() bool {
	return e.Terminal && e.Mode == modules.OutputText
}

// Text writes a formatted line to stdout in the text mode only (no -q, no
// --json). Results and status messages for people go through it.
func (e *Env) Text(format string, args ...any) {
	if e.Mode == modules.OutputText {
		fmt.Fprintf(e.Stdout, format+"\n", args...)
	}
}

// Quiet writes s as one line to stdout in the quiet mode (-q) only. It is the
// bare result: an ID, a URL or a value.
func (e *Env) Quiet(s string) {
	if e.Mode == modules.OutputQuiet {
		fmt.Fprintln(e.Stdout, s)
	}
}

// JSON writes v as one indented JSON value to stdout in the JSON mode
// (--json) only.
func (e *Env) JSON(v any) error {
	if e.Mode != modules.OutputJSON {
		return nil
	}
	b, err := modules.MarshalJSON(v, true)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(e.Stdout, string(b))
	return err
}

// JSONAt writes v as JSON like JSON, with every date-time of the API
// (i18n.UTCTime) rendered in RFC 3339 with the offset of loc.
func (e *Env) JSONAt(v any, loc *time.Location) error {
	if e.Mode != modules.OutputJSON {
		return nil
	}
	b, err := json.Marshal(v, jsontext.WithIndent("  "), json.WithMarshalers(
		json.MarshalToFunc(func(enc *jsontext.Encoder, t i18n.UTCTime) error {
			return enc.WriteToken(jsontext.String(i18n.FormatRFC3339(t.Time(), loc)))
		})))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(e.Stdout, string(b))
	return err
}

// Table writes rows as aligned columns to stdout in the text mode only. The
// first row is the header.
func (e *Env) Table(rows [][]string) {
	if e.Mode != modules.OutputText || len(rows) == 0 {
		return
	}
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			if w := displayWidth(cell); i < len(widths) && w > widths[i] {
				widths[i] = w
			}
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, cell := range row {
			if i == len(row)-1 {
				b.WriteString(cell)
				break
			}
			b.WriteString(cell)
			b.WriteString(strings.Repeat(" ", widths[i]-displayWidth(cell)+2))
		}
		fmt.Fprintln(e.Stdout, b.String())
	}
}

// displayWidth returns the columns that s takes on a terminal: two for each
// wide or fullwidth East Asian character, none for a combining mark and one
// for the other characters.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
		case width.LookupRune(r).Kind() == width.EastAsianWide || width.LookupRune(r).Kind() == width.EastAsianFullwidth:
			n += 2
		default:
			n++
		}
	}
	return n
}

// Pairs writes the key and value rows of one item as two aligned columns in
// the text mode only.
func (e *Env) Pairs(rows [][2]string) {
	table := make([][]string, 0, len(rows))
	for _, r := range rows {
		table = append(table, []string{r[0] + ":", r[1]})
	}
	if len(table) > 0 {
		e.Table(table)
	}
}

// Location returns the time zone of the dates that the command shows and of
// the dates without an offset that it reads: the OS time zone in the local
// mode, and in the remote mode the time zone of the owner of the API key
// (UTC when the key lacks me:read).
func (e *Env) Location(ctx context.Context) (*time.Location, error) {
	if e.loc != nil {
		return e.loc, nil
	}
	b, err := e.Backend(nil)
	if err != nil {
		return nil, err
	}
	loc, err := b.Location(ctx)
	if err != nil {
		return nil, err
	}
	e.loc = loc
	return loc, nil
}

// tableTime renders t for a table, "-" for nil.
func tableTime(t *i18n.UTCTime, loc *time.Location) string {
	if t == nil {
		return "-"
	}
	return i18n.FormatTableTime(t.Time(), loc)
}

// idText renders an id for the -q output and the tables.
func idText(id int64) string {
	return strconv.FormatInt(id, 10)
}

// joinOrDash joins items with "," and renders an empty list as "-".
func joinOrDash(items []string) string {
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ",")
}

// valueOrDash renders an empty string as "-".
func valueOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// PageFlags are the arguments of the commands that print a list which the
// API divides into pages.
type PageFlags struct {
	Limit     int    `placeholder:"N" help:"Items per page: 1 to 200 (default: 50)"`
	Cursor    string `placeholder:"C" help:"Start after the page that printed this next cursor"`
	WithTotal bool   `name:"with-total" help:"Also print the number of items"`
	AllPages  bool   `name:"all-pages" help:"Fetch every page and print them as one list"`
}

// given reports whether a page argument is given.
func (f *PageFlags) given() bool {
	return f.Limit != 0 || f.Cursor != "" || f.WithTotal || f.AllPages
}

// page is one page of a list, the form of the API: {items, next_cursor,
// total?}.
type page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	Total      *int64  `json:"total,omitzero"`
}

// fetchPages fetches the page that flags select, or with --all-pages every
// page from it on, as one page. Without --limit a page has
// services.DefaultPageLimit items, and services.MaxPageLimit with
// --all-pages. --with-total asks only the first request for the total.
func fetchPages[T any](flags PageFlags, fetch func(limit int, cursor string, withTotal bool) (page[T], error)) (page[T], error) {
	out := page[T]{Items: []T{}}
	cursor, limit := flags.Cursor, flags.Limit
	switch {
	case limit != 0:
	case flags.AllPages:
		limit = services.MaxPageLimit
	default:
		limit = services.DefaultPageLimit
	}
	for first := true; ; first = false {
		p, err := fetch(limit, cursor, flags.WithTotal && first)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, p.Items...)
		if first {
			out.Total = p.Total
		}
		out.NextCursor = p.NextCursor
		if !flags.AllPages || p.NextCursor == nil {
			return out, nil
		}
		cursor = *p.NextCursor
	}
}

// printPage prints p: in the text mode a table of header and the rows of
// row, then "next cursor: C" when there are more and "total: N" when asked;
// with -q the id of each item on a line; with --json the page itself, the
// dates in the time zone of Location.
func printPage[T any](ctx context.Context, env *Env, p page[T], header []string, row func(T, *time.Location) []string, id func(T) int64) error {
	if env.Mode == modules.OutputQuiet {
		for _, item := range p.Items {
			env.Quiet(idText(id(item)))
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(p, loc)
	}
	rows := [][]string{header}
	for _, item := range p.Items {
		rows = append(rows, row(item, loc))
	}
	env.Table(rows)
	if p.NextCursor != nil {
		env.Text("next cursor: %s", *p.NextCursor)
	}
	if p.Total != nil {
		env.Text("total: %d", *p.Total)
	}
	return nil
}

// printItem prints one item: the key and value rows of pairs in the text
// mode, quiet with -q, and v with --json, the dates in the time zone of
// Location.
func printItem(ctx context.Context, env *Env, v any, quiet string, pairs func(*time.Location) [][2]string) error {
	if env.Mode == modules.OutputQuiet {
		env.Quiet(quiet)
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(v, loc)
	}
	env.Pairs(pairs(loc))
	return nil
}

// confirm asks question on the terminal unless yes (-y) is given. A refusal
// and the end of the input are ExitErrors with ExitArgument; without a
// terminal (or with -q or --json) the confirmation needs -y.
func (e *Env) confirm(yes bool, question string) error {
	if yes {
		return nil
	}
	if !e.Interactive() {
		return argumentErrorf("%s", confirmationMessage)
	}
	ok, err := NewPrompter(e.Stdin, e.Stdout, e.Stderr).Confirm(question, false)
	if err != nil || !ok {
		return argumentErrorf("cancelled; nothing was changed")
	}
	return nil
}

// confirmTyped asks to type want on the terminal unless yes (-y) is given;
// another answer cancels.
func (e *Env) confirmTyped(yes bool, question, want string) error {
	if yes {
		return nil
	}
	if !e.Interactive() {
		return argumentErrorf("%s", confirmationMessage)
	}
	answer, err := NewPrompter(e.Stdin, e.Stdout, e.Stderr).readLine(question + ": ")
	if err != nil || answer != want {
		return argumentErrorf("cancelled; nothing was changed")
	}
	return nil
}

// userLabel renders a user in a table: "display (email)", "display" when
// the answer has no email address, and "(deleted) display" for a deleted
// user.
func userLabel(ref services.UserRef) string {
	s := ref.DisplayName
	var email string
	if len(ref.Email) > 0 && json.Unmarshal(ref.Email, &email) == nil && email != "" {
		s += " (" + email + ")"
	}
	if ref.Deleted {
		s = "(deleted) " + s
	}
	return s
}

// quotaText renders a quota as "used / limit" (limit unlimited when there
// is none) with the use by kind.
func quotaText(q services.Quota) string {
	limit := "unlimited"
	if q.LimitBytes != nil {
		limit = formatBytes(uint64(*q.LimitBytes))
	}
	b := q.Breakdown
	return fmt.Sprintf("%s / %s (own files %s, group uploads %s, shared uploads %s, open uploads %s)",
		formatBytes(uint64(q.UsedBytes)), limit, formatBytes(uint64(b.OwnFiles)), formatBytes(uint64(b.GroupUploads)),
		formatBytes(uint64(b.SharedUploads)), formatBytes(uint64(b.OpenUploads)))
}

// effectivePermissions renders the effective permissions with the groups
// that give them: "p" when given directly, "p [group a, b]" when given by
// groups, and "p [direct, group a]" when both.
func effectivePermissions(effective, direct []string, sets []services.GroupPermissionSet, groups []services.GroupRef) []string {
	names := map[int64]string{}
	for _, g := range groups {
		names[g.ID] = g.Name
	}
	out := make([]string, 0, len(effective))
	for _, p := range effective {
		var from []string
		for _, set := range sets {
			if slices.Contains(set.Permissions, p) {
				from = append(from, "group "+valueOrDash(names[set.GroupID]))
			}
		}
		switch {
		case len(from) == 0:
			out = append(out, p)
		case slices.Contains(direct, p):
			out = append(out, p+" [direct, "+strings.Join(from, ", ")+"]")
		default:
			out = append(out, p+" ["+strings.Join(from, ", ")+"]")
		}
	}
	return out
}

// groupNames returns the names of groups.
func groupNames(groups []services.GroupRef) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.Name)
	}
	return out
}

// onOff renders a flag as on or off.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// sessionRows returns the table of a session list.
func sessionRows(list services.SessionList, loc *time.Location) [][]string {
	rows := [][]string{{"ID", "CREATED", "LAST SEEN", "EXPIRES", "IP", "USER AGENT", "CURRENT"}}
	for _, s := range list.Items {
		ip, ua := "-", "-"
		if s.IP != nil {
			ip = *s.IP
		}
		if s.UserAgent != nil {
			ua = *s.UserAgent
		}
		current := ""
		if s.Current {
			current = "yes"
		}
		rows = append(rows, []string{idText(s.ID), tableTime(&s.CreatedAt, loc), tableTime(&s.LastSeenAt, loc),
			tableTime(&s.ExpiresAt, loc), ip, ua, current})
	}
	return rows
}

// printSessions prints a session list: a table, the ids with -q, and the
// list with --json.
func printSessions(ctx context.Context, env *Env, list services.SessionList) error {
	if env.Mode == modules.OutputQuiet {
		for _, s := range list.Items {
			env.Quiet(idText(s.ID))
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(list, loc)
	}
	env.Table(sessionRows(list, loc))
	return nil
}
