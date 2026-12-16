package services

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/models"
)

// Names and values of the query of the received-file lists.
const (
	qFileRequestID     = "file_request_id"
	qUnlinked          = "unlinked"
	receivedSortNames  = "uploaded,name,size"
	maxListIntegerSize = 1 << 62
)

// receivedQuery is a parsed query of a received-file list.
type receivedQuery struct {
	filter     models.ReceivedFilter
	sort       string
	desc       bool
	limit      int
	cursor     string
	withTotal  bool
	conditions url.Values
}

// parseReceivedQuery reads the query of a received-file list for a viewer
// in loc; linkParams accepts file_request_id, unlinked and owner_group_id
// (the list across the links). Values that do not parse are
// validation_failed.
func parseReceivedQuery(query url.Values, loc *time.Location, linkParams bool) (receivedQuery, error) {
	var errs []FieldError
	p := receivedQuery{sort: models.FileSortUploaded, limit: DefaultPageLimit, conditions: url.Values{}}
	f := &p.filter
	get := func(name string) string { return strings.TrimSpace(query.Get(name)) }
	id := func(name string) int64 {
		v := get(name)
		if v == "" {
			return 0
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			errs = append(errs, Field(name, RuleInvalidFormat))
			return 0
		}
		return n
	}
	size := func(name string) *int64 {
		v := get(name)
		if v == "" {
			return nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || n > maxListIntegerSize {
			errs = append(errs, FieldLimit(name, RuleOutOfRange, maxListIntegerSize))
			return nil
		}
		return &n
	}
	list := func(name, allowed string) []string {
		v := get(name)
		if v == "" {
			return nil
		}
		parts := strings.Split(v, ",")
		for _, part := range parts {
			if !slices.Contains(strings.Split(allowed, ","), part) {
				errs = append(errs, Field(name, RuleInvalidFormat))
				return nil
			}
		}
		return parts
	}
	if linkParams {
		f.FileRequestID = id(qFileRequestID)
		switch get(qUnlinked) {
		case "":
		case booleanTrue:
			f.Unlinked = true
		default:
			errs = append(errs, Field(qUnlinked, RuleInvalidFormat))
		}
		if f.Unlinked && f.FileRequestID != 0 {
			errs = append(errs, Field(qUnlinked, RuleNotAllowed))
		}
		f.OwnerGroupID = id(qOwnerGroup)
	}
	if v := get(qSort); v != "" {
		if !slices.Contains(strings.Split(receivedSortNames, ","), v) {
			errs = append(errs, Field(qSort, RuleInvalidFormat))
		} else {
			p.sort = v
		}
	}
	switch v := get(qOrder); v {
	case "":
		p.desc = defaultOrder(p.sort) == orderDesc
	case orderAsc, orderDesc:
		p.desc = v == orderDesc
	default:
		errs = append(errs, Field(qOrder, RuleInvalidFormat))
	}
	words, werr := keywords(get(qQ))
	if werr != nil {
		errs = append(errs, *werr)
	}
	f.Words = words
	f.Encryption, f.Types = list(qEncryption, allowedEncryptions), list(qType, allowedTypes)
	f.SizeMin, f.SizeMax = size(qSizeMin), size(qSizeMax)
	for _, d := range []struct {
		name  string
		to    **int64
		after bool
	}{{qUploadedFrom, &f.UploadedFrom, false}, {qUploadedTo, &f.UploadedTo, true}} {
		v := get(d.name)
		if v == "" {
			continue
		}
		at, ok := parseListDate(v, loc, d.after)
		if !ok {
			errs = append(errs, Field(d.name, RuleInvalidFormat))
			continue
		}
		*d.to = &at
	}
	if v := get(qLimit); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			n = 0
		}
		checkPageLimit(n, &errs)
		p.limit = n
	}
	switch get(qWithTotal) {
	case "", booleanFalse:
	case booleanTrue:
		p.withTotal = true
	default:
		errs = append(errs, Field(qWithTotal, RuleInvalidFormat))
	}
	p.cursor = get(qCursor)
	for _, name := range []string{qFileRequestID, qUnlinked, qOwnerGroup, qQ, qEncryption, qType, qSizeMin, qSizeMax,
		qUploadedFrom, qUploadedTo, qSort, qOrder} {
		if v := get(name); v != "" {
			p.conditions.Set(name, v)
		}
	}
	if len(errs) > 0 {
		return p, Invalid(errs...)
	}
	return p, nil
}

// ListReceivedFiles returns a page of the received files that actor sees
// across the links (GET /received-files): the files of the links the actor
// owns, directly or through a group, or is a member of, and the files
// without a link of the actor or of its groups (of anyone with
// others.view; every received file for an administrator). file_request_id
// lists one link, which the actor must be able to work with (not_found
// when the link is not visible, forbidden when only its row is).
func (s *Files) ListReceivedFiles(ctx context.Context, actor *Actor, query url.Values) (FilePage, error) {
	p, err := parseReceivedQuery(query, userLocation(&actor.User), true)
	if err != nil {
		return FilePage{}, err
	}
	if id := p.filter.FileRequestID; id != 0 {
		_, rights, err := loadRequest(ctx, s.db, actor, id)
		if err == nil {
			err = rights.require(rights.files)
		}
		if err != nil {
			return FilePage{}, err
		}
	}
	return s.receivedPage(ctx, actor, p)
}

// ListFileRequestFiles returns a page of the received files of the link
// with id (GET /file-requests/{id}/files) to those who work with its files:
// not_found when the link is not visible, forbidden when only its row is.
func (s *Files) ListFileRequestFiles(ctx context.Context, actor *Actor, id int64, query url.Values) (FilePage, error) {
	p, err := parseReceivedQuery(query, userLocation(&actor.User), false)
	if err != nil {
		return FilePage{}, err
	}
	_, rights, err := loadRequest(ctx, s.db, actor, id)
	if err == nil {
		err = rights.require(rights.files)
	}
	if err != nil {
		return FilePage{}, err
	}
	p.filter.FileRequestID = id
	return s.receivedPage(ctx, actor, p)
}

// receivedPage returns the page of p to actor.
func (s *Files) receivedPage(ctx context.Context, actor *Actor, p receivedQuery) (FilePage, error) {
	f := &p.filter
	f.Viewer = models.FileViewer{GroupIDs: actor.GroupIDs, OthersView: actor.Has(models.PermissionOthersView),
		Unrestricted: actor.IsAdmin()}
	if !actor.Local {
		f.Viewer.UserID = actor.User.ID
	}
	page := models.FilePage{Sort: p.sort, Desc: p.desc, Limit: p.limit + 1}
	if p.cursor != "" {
		var v fileCursorValue
		id, err := decodeCursor(p.cursor, p.sort, p.conditions, &v)
		if err != nil {
			return FilePage{}, err
		}
		after := models.FileCursor{Part: v.Part, ID: id, Value: v.N}
		if p.sort == models.FileSortName {
			after.Value = v.S
		}
		page.After = &after
	}
	files, err := models.ListReceivedFiles(ctx, s.db, *f, page)
	if err != nil {
		return FilePage{}, err
	}
	out := FilePage{}
	if len(files) > p.limit {
		files = files[:p.limit]
		last := models.FileCursorOf(&files[p.limit-1], p.sort)
		v := fileCursorValue{Part: last.Part}
		switch x := last.Value.(type) {
		case int64:
			v.N = x
		case string:
			v.S = x
		}
		next, err := encodeCursor(p.sort, v, last.ID, p.conditions)
		if err != nil {
			return FilePage{}, err
		}
		out.NextCursor = &next
	}
	if out.Items, err = s.fileDTOs(ctx, s.db, actor, files); err != nil {
		return FilePage{}, err
	}
	if p.withTotal {
		n, err := models.CountReceivedFiles(ctx, s.db, *f)
		if err != nil {
			return FilePage{}, err
		}
		out.Total = &n
	}
	return out, nil
}

// CreateFileRequestArchive issues a ticket for the ZIP archive of received
// files of the link with id (POST /file-requests/{id}/archive): the files
// of in, which must all be received files of the link that are not
// deleted, or without file_ids all of them (at most MaxBulkFiles). The
// link is not_found when it is not visible and forbidden when only its row
// is.
func (s *Files) CreateFileRequestArchive(ctx context.Context, actor *Actor, id int64, in ArchiveRequest) (ArchiveTicket, error) {
	if actor.Local {
		return ArchiveTicket{}, errNoAccount
	}
	_, rights, err := loadRequest(ctx, s.db, actor, id)
	if err == nil {
		err = rights.require(rights.files)
	}
	if err != nil {
		return ArchiveTicket{}, err
	}
	if in.FileIDs.Null {
		return ArchiveTicket{}, Invalid(Field(fileIDsField, RuleNotNullable))
	}
	ids := in.FileIDs.Value
	if !in.FileIDs.Set {
		if ids, err = models.ListRequestFileIDs(ctx, s.db, id, MaxBulkFiles+1); err != nil {
			return ArchiveTicket{}, err
		}
	}
	files, size, err := checkArchive(ctx, s.db, actor, ids, true)
	if err != nil {
		return ArchiveTicket{}, err
	}
	var outside []int64
	for _, f := range files {
		if f.FileRequestID == nil || *f.FileRequestID != id {
			outside = append(outside, f.ID)
		}
	}
	if len(outside) > 0 {
		return ArchiveTicket{}, &Error{Code: CodeNotFound, Message: "files of the archive were not found",
			Params: map[string]any{fileIDsField: outside}}
	}
	return s.issueArchive(actor, ids, files, size)
}
