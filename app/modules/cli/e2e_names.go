package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/services"
)

// encryptedCell stands for a name or a comment that the output cannot
// show because it is end-to-end encrypted.
const encryptedCell = "(encrypted)"

// E2ENamesFlags open the names and comments of the end-to-end encrypted
// files of a list with the keys of the API key owner, and search them.
type E2ENamesFlags struct {
	E2ENames bool           `name:"e2e-names" help:"Open the names and comments of the end-to-end encrypted files with your keys and search those names with --q (remote mode only)"`
	Unlock   E2EUnlockFlags `embed:""`
}

// check rejects the unlocking arguments without --e2e-names, and
// --e2e-names outside the remote mode.
func (f *E2ENamesFlags) check(remote bool) error {
	switch {
	case !f.E2ENames && f.Unlock.given():
		return argumentErrorf("--passphrase-file and --recovery-key-file can be used only with --e2e-names")
	case f.E2ENames && !remote:
		return argumentErrorf("%s", e2eRemoteMessage)
	}
	return nil
}

// nameCell renders the name of a file, "(encrypted)" for an end-to-end
// encrypted one whose name is not opened.
func nameCell(f services.File) string {
	if f.Name == "" && f.E2E {
		return encryptedCell
	}
	return f.Name
}

// openShown returns f with its name, and the comment of a received file,
// opened from its envelopes with keys: Name holds the name, Comment the
// comment and E2EComment is nil. A file without end-to-end encryption is
// returned as it is.
func openShown(ctx context.Context, keys *e2eKeys, f services.File) (services.File, error) {
	if !f.E2E {
		return f, nil
	}
	ef, err := openOwnedFile(ctx, keys, f)
	if err != nil {
		return f, err
	}
	if f.E2EMeta == nil {
		return f, modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	m, err := ef.openMeta(*f.E2EMeta)
	if err != nil {
		return f, err
	}
	f.Name = m.Name
	if f.E2EComment != nil {
		c, err := ef.openComment(*f.E2EComment)
		if err != nil {
			return f, err
		}
		f.Comment, f.E2EComment = &c, nil
	}
	return f, nil
}

// openShownFile returns f with its name and comment opened (openShown)
// for the output of one file in the remote mode. The names stay hidden,
// with a WARN, when no secret unlocks the end-to-end key or when the keys
// of the API key owner do not open the file; a secret that does not unlock
// the key is an error.
func openShownFile(ctx context.Context, env *Env, b Backend, unlock *E2EUnlockFlags, f services.File) (services.File, error) {
	rb, ok := b.(*RemoteBackend)
	if !f.E2E || !ok {
		return f, nil
	}
	if !unlock.usable(env) {
		slog.Warn(fmt.Sprintf("the name of file %d is end-to-end encrypted: pass --passphrase-file or --recovery-key-file, or run on a terminal, to show it", f.ID))
		return f, nil
	}
	keys := newE2EKeys(env, rb, unlock)
	shown, err := openShown(ctx, keys, f)
	switch {
	case err == nil:
		return shown, nil
	case keys.unlockErr != nil:
		return f, err
	}
	slog.Warn(fmt.Sprintf("the name of file %d stays hidden", f.ID), "error", client.ExitErrorOf(err).Error())
	return f, nil
}

// openShownPage returns the files of p with their names and comments
// opened (openShown) with keys, and how many end-to-end encrypted files
// keys could not open. A failure to unlock the user key is an error.
func openShownPage(ctx context.Context, keys *e2eKeys, p page[services.File]) (page[services.File], int, error) {
	unopened := 0
	items := make([]services.File, len(p.Items))
	for i, f := range p.Items {
		shown, err := openShown(ctx, keys, f)
		if err != nil {
			if keys.unlockErr != nil {
				return p, 0, err
			}
			unopened++
		}
		items[i] = shown
	}
	p.Items = items
	return p, unopened, nil
}

// e2eMatch is an end-to-end encrypted file whose opened name matches the
// words of a search: its ID, its name and its plaintext size.
type e2eMatch struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// e2eSearch is the search of the end-to-end encrypted names of a list.
type e2eSearch struct {
	matches []e2eMatch
	// truncated is set when the index held only the newest
	// services.MaxE2EIndexEntries files.
	truncated bool
	// unopened counts the files of the index whose names the keys do not
	// open.
	unopened int
}

// searchWords returns the words of the keyword q folded like the names:
// the words that the server matches the plain names with.
func searchWords(q string) []string {
	words := strings.FieldsFunc(q, unicode.IsSpace)
	for i, w := range words {
		words[i] = services.FoldName(w)
	}
	return words
}

// searchIndex opens the names of the entries of index with keys (the user
// key, the generations of the keys of the groups of the owner and the link
// keys opened so far) and returns those whose folded name contains every
// word of words.
func searchIndex(ctx context.Context, keys *e2eKeys, index services.E2EIndex, words []string) (e2eSearch, error) {
	out := e2eSearch{matches: []e2eMatch{}, truncated: index.Truncated}
	groups, err := keys.openMyGroupKeys(ctx)
	if err != nil && !lacksScope(err) {
		return out, err
	}
	for _, e := range index.Items {
		header, err := decodeB64(e.E2EHeader)
		if err != nil {
			return out, err
		}
		key, err := keys.envelopeKey(ctx, e.Envelope, header, groups)
		if err != nil {
			return out, err
		}
		if key == nil {
			out.unopened++
			continue
		}
		ef, err := openE2EFile(key, header)
		if err != nil {
			out.unopened++
			continue
		}
		m, err := ef.openMeta(e.E2EMeta)
		if err != nil {
			out.unopened++
			continue
		}
		folded := services.FoldName(m.Name)
		matched := true
		for _, w := range words {
			matched = matched && strings.Contains(folded, w)
		}
		if matched {
			out.matches = append(out.matches, e2eMatch{ID: e.ID, Name: m.Name, Size: m.Size})
		}
	}
	return out, nil
}

// indexQuery returns q without the members that an end-to-end index does
// not take: the keyword and the paging.
func indexQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		switch k {
		case "q", "cursor", "limit", "with_total":
		default:
			out[k] = v
		}
	}
	return out
}

// e2eListing is a list whose end-to-end encrypted names were opened: the
// page with the opened names, and the search of the names when the list
// has a keyword.
type e2eListing struct {
	page   page[services.File]
	search *e2eSearch
}

// e2eListingJSON is the --json output of a list with a search of its
// end-to-end encrypted names.
type e2eListingJSON struct {
	Items        []services.File `json:"items"`
	NextCursor   *string         `json:"next_cursor"`
	Total        *int64          `json:"total,omitzero"`
	E2EMatches   []e2eMatch      `json:"e2e_matches"`
	E2ETruncated bool            `json:"e2e_truncated"`
	E2EUnopened  int             `json:"e2e_unopened"`
}

// openListing opens the names of the files of p with the keys of the API
// key owner, and with a keyword q also searches the names of the index
// that index returns (the same conditions without q and the paging); the
// keys of the links of links are opened first. Files whose names stay
// closed are reported with a WARN.
func openListing(ctx context.Context, env *Env, b Backend, unlock *E2EUnlockFlags, p page[services.File], q string,
	links []int64, index func(context.Context, *RemoteBackend) (services.E2EIndex, error)) (e2eListing, error) {
	rb, ok := b.(*RemoteBackend)
	if !ok {
		return e2eListing{}, argumentErrorf("%s", e2eRemoteMessage)
	}
	keys := newE2EKeys(env, rb, unlock)
	shown, unopened, err := openShownPage(ctx, keys, p)
	if err != nil {
		return e2eListing{}, err
	}
	if unopened > 0 {
		slog.Warn(fmt.Sprintf("%d end-to-end encrypted names could not be opened with your keys", unopened))
	}
	out := e2eListing{page: shown}
	if strings.TrimSpace(q) == "" {
		return out, nil
	}
	for _, id := range links {
		if err := keys.openLinkKeys(ctx, id); err != nil && keys.unlockErr != nil {
			return out, err
		}
	}
	idx, err := index(ctx, rb)
	if err != nil {
		return out, err
	}
	search, err := searchIndex(ctx, keys, idx, searchWords(q))
	if err != nil {
		return out, err
	}
	if search.truncated {
		slog.Warn(fmt.Sprintf("only the newest %d end-to-end encrypted files were searched", services.MaxE2EIndexEntries))
	}
	if search.unopened > 0 {
		slog.Warn(fmt.Sprintf("%d end-to-end encrypted files were not searched: your keys do not open their names", search.unopened))
	}
	out.search = &search
	return out, nil
}

// printListing prints l like printPage with header and row, followed by
// the end-to-end encrypted files whose names match the keyword: a table of
// ID, NAME and SIZE in the text mode, their IDs with -q, and the members
// e2e_matches, e2e_truncated and e2e_unopened of the page with --json.
func printListing(ctx context.Context, env *Env, l e2eListing, header []string, row func(services.File, *time.Location) []string) error {
	s := l.search
	if s == nil || env.Mode != modules.OutputJSON {
		if err := printPage(ctx, env, l.page, header, row, func(f services.File) int64 { return f.ID }); err != nil {
			return err
		}
	}
	if s == nil {
		return nil
	}
	switch env.Mode {
	case modules.OutputJSON:
		loc, err := env.Location(ctx)
		if err != nil {
			return err
		}
		return env.JSONAt(e2eListingJSON{Items: l.page.Items, NextCursor: l.page.NextCursor, Total: l.page.Total,
			E2EMatches: s.matches, E2ETruncated: s.truncated, E2EUnopened: s.unopened}, loc)
	case modules.OutputQuiet:
		for _, m := range s.matches {
			env.Quiet(idText(m.ID))
		}
		return nil
	}
	env.Text("End-to-end encrypted files whose names match: %d", len(s.matches))
	if len(s.matches) > 0 {
		rows := [][]string{{"ID", "NAME", "SIZE"}}
		for _, m := range s.matches {
			rows = append(rows, []string{idText(m.ID), m.Name, formatBytes(uint64(max(0, m.Size)))})
		}
		env.Table(rows)
	}
	return nil
}

// e2eMetaFor returns the metadata envelope (base64url) of the end-to-end
// encrypted file f renamed to name: the type of the new name and the size
// of the current envelope, sealed with the file key that keys opens.
func e2eMetaFor(ctx context.Context, keys *e2eKeys, f services.File, name string) (string, error) {
	ef, err := openOwnedFile(ctx, keys, f)
	if err != nil {
		return "", err
	}
	if f.E2EMeta == nil {
		return "", modules.NewExitError(modules.ExitExec, e2eUnreadableAnswer)
	}
	cur, err := ef.openMeta(*f.E2EMeta)
	if err != nil {
		return "", err
	}
	meta, err := ef.meta(name, cur.Size)
	if err != nil {
		return "", err
	}
	return encodeB64(meta), nil
}

// e2eFileOf returns a new encryption of content with the file key key: a
// new header (and so a new content key and new nonces) that the same key
// opens, so that a link with the key keeps opening the file.
func e2eFileOf(key []byte) (*e2eFile, error) {
	h, err := encryption.NewSHC1Header(key, encryption.LayerE2E, encryption.SHC1ChunkSize)
	if err != nil {
		return nil, err
	}
	return openE2EFile(key, h.Bytes())
}
