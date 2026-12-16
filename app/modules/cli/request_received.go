package cli

import (
	"context"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules/services"
)

// commentCellLength is the most characters of a comment in a table.
const commentCellLength = 40

// ReceivedFilterFlags are the conditions of a list of received files.
type ReceivedFilterFlags struct {
	Q            *string  `name:"q" placeholder:"TEXT" help:"Words that the names contain"`
	Encryption   []string `placeholder:"LIST" help:"Only these encryptions: none, server, e2e, both (repeated or comma-separated)"`
	Type         []string `placeholder:"LIST" help:"Only these types: image, video, audio, document, archive, other (repeated or comma-separated)"`
	SizeMin      *string  `name:"size-min" placeholder:"SIZE" help:"Only the files of at least this size, such as 10MiB"`
	SizeMax      *string  `name:"size-max" placeholder:"SIZE" help:"Only the files of at most this size"`
	UploadedFrom *string  `name:"uploaded-from" placeholder:"DATE" help:"Only the files received on or after this day (YYYY-MM-DD)"`
	UploadedTo   *string  `name:"uploaded-to" placeholder:"DATE" help:"Only the files received on or before this day (YYYY-MM-DD)"`
	Sort         *string  `placeholder:"KEY" enum:"uploaded,name,size" help:"Sort by uploaded (the time received, default), name or size"`
	Order        *string  `placeholder:"asc|desc" enum:"asc,desc" help:"Sort order (default: desc for uploaded, asc for the others)"`
}

// query returns the conditions of the arguments as a query.
func (c *ReceivedFilterFlags) query() (url.Values, error) {
	q := url.Values{}
	err := listConditions{Q: c.Q, Encryption: c.Encryption, Type: c.Type, SizeMin: c.SizeMin, SizeMax: c.SizeMax,
		UploadedFrom: c.UploadedFrom, UploadedTo: c.UploadedTo, Sort: c.Sort, Order: c.Order}.set(q)
	return q, err
}

// commentCell renders the comment of a received file in a table: its
// first commentCellLength characters with the line breaks as spaces and an
// ellipsis (U+2026) when longer, "(encrypted)" for an end-to-end encrypted
// one, and "" when the answer has none.
func commentCell(f services.File) string {
	switch {
	case f.E2EComment != nil:
		return "(encrypted)"
	case f.Comment == nil:
		return ""
	}
	s := strings.Join(strings.Fields(strings.ReplaceAll(*f.Comment, "\n", " ")), " ")
	if r := []rune(s); len(r) > commentCellLength {
		return string(r[:commentCellLength]) + "\u2026"
	}
	return s
}

// receivedHeader is the header of a table of received files.
var receivedHeader = []string{"ID", "NAME", "SIZE", "RECEIVED", "REQUEST", "OWNER", "COMMENT"}

// receivedRow renders a received file in a table: ID, NAME, SIZE,
// RECEIVED, REQUEST (the title of the link, "-" without one), OWNER (of a
// file without a link; "-" for a file that follows its link) and COMMENT.
func receivedRow(f services.File, loc *time.Location) []string {
	owner := "-"
	if f.OwnerKind != services.OwnerKindRequest {
		owner = ownerLabel(f)
	}
	return []string{idText(f.ID), nameCell(f), formatBytes(uint64(max(0, f.Size))), tableTime(&f.CreatedAt, loc),
		stringOrDash(f.FileRequestTitle), owner, commentCell(f)}
}

// printReceived prints the received files of p as a table (receivedRow).
// With --e2e-names (names) the names and comments of the end-to-end
// encrypted files are opened, and with the keyword q the names of the
// index that index returns are searched (openListing); the keys of the
// links of links and of the links of the files of p are opened for that
// search.
func printReceived(ctx context.Context, env *Env, b Backend, p page[services.File], names *E2ENamesFlags, q string,
	links []int64, index func(context.Context, *RemoteBackend) (services.E2EIndex, error)) error {
	if !names.E2ENames {
		return printPage(ctx, env, p, receivedHeader, receivedRow, func(f services.File) int64 { return f.ID })
	}
	for _, f := range p.Items {
		if f.E2E && f.FileRequestID != nil && !slices.Contains(links, *f.FileRequestID) {
			links = append(links, *f.FileRequestID)
		}
	}
	l, err := openListing(ctx, env, b, &names.Unlock, p, q, links, index)
	if err != nil {
		return err
	}
	return printListing(ctx, env, l, receivedHeader, receivedRow)
}

// fetchReceived fetches the pages that flags select with the conditions q
// through list, and reports the conditions that the server left out.
func fetchReceived(flags PageFlags, q url.Values, list func(url.Values) (services.FilePage, error)) (page[services.File], error) {
	var warnings []services.Warning
	p, err := fetchPages(flags, func(limit int, cursor string, total bool) (page[services.File], error) {
		query := pageQuery(limit, cursor, total)
		for k, v := range q {
			query[k] = v
		}
		res, err := list(query)
		if len(warnings) == 0 {
			warnings = res.Warnings
		}
		return page[services.File]{Items: res.Items, NextCursor: res.NextCursor, Total: res.Total}, err
	})
	warnIgnored(warnings)
	return p, err
}

// RequestReceivedCmd lists the received files across the links.
type RequestReceivedCmd struct {
	Request    *string             `placeholder:"ID" help:"Only the files received through this link"`
	Unlinked   bool                `help:"Only the received files without a link (kept when their link was deleted)"`
	OwnerGroup *string             `name:"owner-group" placeholder:"GROUP" help:"Only the received files of this group (of its links, or without a link), a name or ID"`
	Conditions ReceivedFilterFlags `embed:""`
	Page       PageFlags           `embed:""`
	E2E        E2ENamesFlags       `embed:""`
}

func (c *RequestReceivedCmd) stdinArgs() []*string {
	return c.E2E.Unlock.files()
}

// Run prints the received files that match the conditions. With
// --e2e-names the names and comments of the end-to-end encrypted files are
// opened, and searched with --q through the index of GET
// /received-files/e2e-index.
func (c *RequestReceivedCmd) Run(env *Env) error {
	ctx := context.Background()
	if c.Request != nil && c.Unlinked {
		return argumentErrorf("give only one of --request and --unlinked")
	}
	if err := c.E2E.check(env.Conn.Remote); err != nil {
		return err
	}
	q, err := c.Conditions.query()
	if err != nil {
		return err
	}
	var links []int64
	if c.Request != nil {
		id, err := requestID(*c.Request)
		if err != nil {
			return err
		}
		q.Set("file_request_id", strconv.FormatInt(id, 10))
		links = append(links, id)
	}
	if c.Unlinked {
		q.Set("unlinked", "true")
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	if c.OwnerGroup != nil {
		id, err := b.GroupID(ctx, *c.OwnerGroup)
		if err != nil {
			return err
		}
		q.Set("owner_group_id", strconv.FormatInt(id, 10))
	}
	p, err := fetchReceived(c.Page, q, func(query url.Values) (services.FilePage, error) {
		return b.ListReceivedFiles(ctx, query)
	})
	if err != nil {
		return err
	}
	if c.E2E.E2ENames && c.Request == nil && !c.Unlinked && strings.TrimSpace(q.Get("q")) != "" {
		if links, err = e2eLinks(ctx, b, q.Get("owner_group_id")); err != nil {
			return err
		}
	}
	return printReceived(ctx, env, b, p, &c.E2E, q.Get("q"), links,
		func(ctx context.Context, rb *RemoteBackend) (services.E2EIndex, error) {
			return rb.GetReceivedE2EIndex(ctx, indexQuery(q))
		})
}

// e2eLinks returns the IDs of the links with end-to-end encryption that the
// API key owner sees (GET /file-requests), of the group groupID when it is
// not empty: the links whose keys may open the received files of a list.
func e2eLinks(ctx context.Context, b Backend, groupID string) ([]int64, error) {
	var ids []int64
	query := url.Values{"limit": {strconv.Itoa(services.MaxPageLimit)}}
	if groupID != "" {
		query.Set("owner_group_id", groupID)
	}
	for {
		res, err := b.ListFileRequests(ctx, query)
		if err != nil {
			return nil, err
		}
		for _, r := range res.Items {
			if r.E2E {
				ids = append(ids, r.ID)
			}
		}
		if res.NextCursor == nil {
			return ids, nil
		}
		query.Set("cursor", *res.NextCursor)
	}
}

// RequestFilesCmd lists the files received through a link.
type RequestFilesCmd struct {
	ID         string              `arg:"" placeholder:"ID" help:"ID of the link"`
	Conditions ReceivedFilterFlags `embed:""`
	Page       PageFlags           `embed:""`
	E2E        E2ENamesFlags       `embed:""`
}

func (c *RequestFilesCmd) stdinArgs() []*string {
	return c.E2E.Unlock.files()
}

// Run prints the received files of the link that match the conditions.
// With --e2e-names the names and comments of the end-to-end encrypted
// files are opened, and searched with --q through the index of GET
// /received-files/e2e-index limited to the link.
func (c *RequestFilesCmd) Run(env *Env) error {
	ctx := context.Background()
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	if err := c.E2E.check(env.Conn.Remote); err != nil {
		return err
	}
	q, err := c.Conditions.query()
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	p, err := fetchReceived(c.Page, q, func(query url.Values) (services.FilePage, error) {
		return b.ListFileRequestFiles(ctx, id, query)
	})
	if err != nil {
		return err
	}
	return printReceived(ctx, env, b, p, &c.E2E, q.Get("q"), []int64{id},
		func(ctx context.Context, rb *RemoteBackend) (services.E2EIndex, error) {
			iq := indexQuery(q)
			iq.Set("file_request_id", strconv.FormatInt(id, 10))
			return rb.GetReceivedE2EIndex(ctx, iq)
		})
}

// RequestZipCmd downloads received files of a link as one ZIP archive.
type RequestZipCmd struct {
	ID     string   `arg:"" placeholder:"ID" help:"ID of the link"`
	File   []string `placeholder:"FILE_ID" help:"Only these received files of the link (default: all of them), repeated or comma-separated"`
	Output string   `short:"o" required:"" placeholder:"FILE" help:"Where to write the ZIP archive"`
	Force  bool     `help:"Replace an existing file"`
}

// Run writes the archive through the backend to a temporary file that
// replaces FILE once complete.
func (c *RequestZipCmd) Run(env *Env) error {
	id, err := requestID(c.ID)
	if err != nil {
		return err
	}
	ids, err := fileIDs(splitList(c.File))
	if err != nil {
		return err
	}
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	return writeZip(env, c.Output, c.Force, func(ctx context.Context, w io.Writer) (int64, error) {
		return b.ZipFileRequest(ctx, id, ids, w)
	})
}
