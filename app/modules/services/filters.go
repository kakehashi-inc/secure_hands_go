package services

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
)

// Limits of the file lists and the saved filters.
const (
	// MaxKeywords, MaxKeywordRunes and MaxQueryRunes bound q.
	MaxKeywords     = 5
	MaxKeywordRunes = 100
	MaxQueryRunes   = 200
	// MaxSavedFilters is the most saved filters of one user.
	MaxSavedFilters = 50
	// MaxSavedFilterName is the longest name of a saved filter, in
	// characters.
	MaxSavedFilterName = 100
	// MaxSavedFilterQuery is the longest saved query string.
	MaxSavedFilterQuery = 4096
	// FilterVocabVersion is the version of the list vocabulary that the
	// saved filters record.
	FilterVocabVersion = 1
	// WarningFilterParamIgnored is the code of the warning of the
	// conditions left out of a list.
	WarningFilterParamIgnored = "filter_param_ignored"
)

// Names of the query of GET /files.
const (
	qScope, qQ, qSort, qOrder              = "scope", "q", "sort", "order"
	qHasExpiry, qHasPassword               = "has_expiry", "has_password"
	qHasDownloadLimit, qHasHotlink         = "has_download_limit", "has_hotlink"
	qDownloaded, qInactive                 = "downloaded", "inactive"
	qExpiresWithin, qRemainingLTE          = "expires_within_days", "remaining_lte"
	qEncryption, qType                     = "encryption", "type"
	qOwnerUserID, qOwnerEmail, qOwnerGroup = "owner_user_id", "owner_email", "owner_group_id"
	qUploadedByID, qUploadedByEmail        = "uploaded_by_user_id", "uploaded_by_email"
	qSizeMin, qSizeMax                     = "size_min", "size_max"
	qUploadedFrom, qUploadedTo             = "uploaded_from", "uploaded_to"
	qLimit, qCursor, qWithTotal            = "limit", "cursor", "with_total"
	orderAsc, orderDesc                    = "asc", "desc"
	allowedTypes                           = "image,video,audio,document,archive,other"
	allowedEncryptions                     = "none,server,e2e,both"
	maxExpiresWithinDays, maxRemainingLTE  = 365, MaxFileDownloads
	dateLayout                             = "2006-01-02"
	booleanTrue, booleanFalse              = "true", "false"
	scopeNames                             = "all,mine,group,shared,others"
	sortNames                              = "uploaded,expires,name,size,downloads"
	defaultScope, defaultSort              = models.FileScopeAll, models.FileSortUploaded
)

// Warning is a warning of a list answer.
type Warning struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params"`
}

// FilePage is the answer of GET /files.
type FilePage struct {
	Items      []File    `json:"items"`
	NextCursor *string   `json:"next_cursor"`
	Total      *int64    `json:"total,omitzero"`
	Warnings   []Warning `json:"warnings,omitzero"`
}

// fileQuery is a parsed query of GET /files.
type fileQuery struct {
	filter     models.FileFilter
	ownerEmail string
	upEmail    string
	sort       string
	desc       bool
	// conditions is the normalized query (NormalizeFileQuery).
	conditions url.Values
}

// knownNames are the names of the list vocabulary.
var knownNames = []string{qScope, qQ, qHasExpiry, qExpiresWithin, qHasPassword, qHasDownloadLimit, qHasHotlink,
	qRemainingLTE, qDownloaded, qEncryption, qOwnerUserID, qOwnerEmail, qOwnerGroup, qUploadedByID, qUploadedByEmail,
	qType, qSizeMin, qSizeMax, qUploadedFrom, qUploadedTo, qInactive, qSort, qOrder}

// NormalizeFileQuery returns the conditions of query in normal form: the
// names of the vocabulary only, without values equal to their default
// (the default order of the sort key included), names in order and the
// values of the lists in order.
func NormalizeFileQuery(query url.Values) url.Values {
	out := url.Values{}
	sort := query.Get(qSort)
	if sort == "" {
		sort = defaultSort
	}
	for _, name := range knownNames {
		v := strings.TrimSpace(query.Get(name))
		if v == "" {
			continue
		}
		switch name {
		case qScope:
			if v == defaultScope {
				continue
			}
		case qSort:
			if v == defaultSort {
				continue
			}
		case qOrder:
			if v == defaultOrder(sort) {
				continue
			}
		case qEncryption, qType:
			parts := strings.Split(v, ",")
			slices.Sort(parts)
			v = strings.Join(slices.Compact(parts), ",")
		}
		out.Set(name, v)
	}
	return out
}

// defaultOrder returns the default order of the sort key.
func defaultOrder(sort string) string {
	if sort == models.FileSortName || sort == models.FileSortExpires {
		return orderAsc
	}
	return orderDesc
}

// parseFileQuery reads query for a viewer in loc at now. Values that do not
// parse are validation_failed.
func parseFileQuery(query url.Values, loc *time.Location, now int64) (fileQuery, error) {
	var errs []FieldError
	p := fileQuery{conditions: NormalizeFileQuery(query), sort: defaultSort}
	f := &p.filter
	f.Now, f.Scope = now, defaultScope
	get := func(name string) string { return strings.TrimSpace(query.Get(name)) }
	boolean := func(name string) *bool {
		switch get(name) {
		case "":
			return nil
		case booleanTrue:
			v := true
			return &v
		case booleanFalse:
			v := false
			return &v
		}
		errs = append(errs, Field(name, RuleInvalidFormat))
		return nil
	}
	integer := func(name string, lo, hi int64) int64 {
		v := get(name)
		if v == "" {
			return 0
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < lo || n > hi {
			errs = append(errs, FieldLimit(name, RuleOutOfRange, hi))
			return 0
		}
		return n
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
	if v := get(qScope); v != "" {
		if !slices.Contains(strings.Split(scopeNames, ","), v) {
			errs = append(errs, Field(qScope, RuleInvalidFormat))
		} else {
			f.Scope = v
		}
	}
	if v := get(qSort); v != "" {
		if !slices.Contains(strings.Split(sortNames, ","), v) {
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
	words, err := keywords(get(qQ))
	if err != nil {
		errs = append(errs, *err)
	}
	f.Words = words
	f.HasExpiry, f.HasPassword = boolean(qHasExpiry), boolean(qHasPassword)
	f.HasDownloadLimit, f.HasHotlink = boolean(qHasDownloadLimit), boolean(qHasHotlink)
	f.Downloaded, f.Inactive = boolean(qDownloaded), boolean(qInactive)
	f.ExpiresWithinDays = integer(qExpiresWithin, 1, maxExpiresWithinDays)
	f.RemainingLTE = integer(qRemainingLTE, 1, maxRemainingLTE)
	f.Encryption, f.Types = list(qEncryption, allowedEncryptions), list(qType, allowedTypes)
	f.OwnerUserID = integer(qOwnerUserID, 1, 1<<62)
	f.OwnerGroupID = integer(qOwnerGroup, 1, 1<<62)
	f.UploadedByUserID = integer(qUploadedByID, 1, 1<<62)
	p.ownerEmail, p.upEmail = get(qOwnerEmail), get(qUploadedByEmail)
	if p.ownerEmail != "" && f.OwnerUserID != 0 {
		errs = append(errs, Field(qOwnerEmail, RuleNotAllowed))
	}
	if p.upEmail != "" && f.UploadedByUserID != 0 {
		errs = append(errs, Field(qUploadedByEmail, RuleNotAllowed))
	}
	for _, b := range []struct {
		name string
		to   **int64
	}{{qSizeMin, &f.SizeMin}, {qSizeMax, &f.SizeMax}} {
		if get(b.name) != "" {
			n := integer(b.name, 0, 1<<62)
			*b.to = &n
		}
	}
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
	if len(errs) > 0 {
		return p, Invalid(errs...)
	}
	return p, nil
}

// parseListDate reads v, a date (YYYY-MM-DD in loc) or an RFC 3339 time,
// as UNIX seconds: the start of the date, or of the next day for after (an
// exclusive bound).
func parseListDate(v string, loc *time.Location, after bool) (int64, bool) {
	if d, err := time.ParseInLocation(dateLayout, v, loc); err == nil {
		if after {
			d = d.AddDate(0, 0, 1)
		}
		return d.Unix(), true
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		if after {
			return t.Unix() + 1, true
		}
		return t.Unix(), true
	}
	return 0, false
}

// keywords returns the folded words of q: at most MaxKeywords words of
// MaxKeywordRunes characters, MaxQueryRunes characters in all.
func keywords(q string) ([]string, *FieldError) {
	if q == "" {
		return nil, nil
	}
	if len([]rune(q)) > MaxQueryRunes {
		e := FieldLimit(qQ, RuleTooLong, MaxQueryRunes)
		return nil, &e
	}
	words := strings.FieldsFunc(q, unicode.IsSpace)
	if len(words) > MaxKeywords {
		e := FieldLimit(qQ, RuleOutOfRange, MaxKeywords)
		return nil, &e
	}
	out := make([]string, 0, len(words))
	for _, w := range words {
		if len([]rune(w)) > MaxKeywordRunes {
			e := FieldLimit(qQ, RuleTooLong, MaxKeywordRunes)
			return nil, &e
		}
		out = append(out, FoldName(w))
	}
	return out, nil
}

// fileCursorValue is the sort value of a file list cursor: the part of the
// order (1 for the files without an expiry or a server name) and the value.
type fileCursorValue struct {
	Part int    `json:"p,omitzero"`
	N    int64  `json:"n,omitzero"`
	S    string `json:"s,omitzero"`
}

// ListFiles returns a page of the sent files that actor sees under query.
// Conditions that the actor may no longer use (a scope or an owner beyond
// its permissions) are left out with the warning filter_param_ignored.
func (s *Files) ListFiles(ctx context.Context, actor *Actor, query url.Values) (FilePage, error) {
	now := s.now().Unix()
	p, err := parseFileQuery(query, userLocation(&actor.User), now)
	if err != nil {
		return FilePage{}, err
	}
	limit := DefaultPageLimit
	if v := query.Get(qLimit); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxPageLimit {
			return FilePage{}, Invalid(FieldLimit(qLimit, RuleOutOfRange, MaxPageLimit))
		}
		limit = n
	}
	f := &p.filter
	if err := s.resolveEmails(ctx, actor, &p); err != nil {
		return FilePage{}, err
	}
	ignored := s.applyViewer(actor, f)
	page := models.FilePage{Sort: p.sort, Desc: p.desc, Limit: limit + 1}
	if c := query.Get(qCursor); c != "" {
		var v fileCursorValue
		id, err := decodeCursor(c, p.sort, p.conditions, &v)
		if err != nil {
			return FilePage{}, err
		}
		after := models.FileCursor{Part: v.Part, ID: id, Value: v.N}
		if p.sort == models.FileSortName {
			after.Value = v.S
		}
		page.After = &after
	}
	files, err := models.ListFiles(ctx, s.db, *f, page)
	if err != nil {
		return FilePage{}, err
	}
	out := FilePage{}
	if len(files) > limit {
		files = files[:limit]
		last := models.FileCursorOf(&files[limit-1], p.sort)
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
	if v := query.Get(qWithTotal); v == booleanTrue {
		n, err := models.CountFiles(ctx, s.db, *f)
		if err != nil {
			return FilePage{}, err
		}
		out.Total = &n
	}
	if len(ignored) > 0 {
		out.Warnings = []Warning{{Code: WarningFilterParamIgnored, Params: map[string]any{"names": ignored}}}
	}
	return out, nil
}

// resolveEmails turns the email addresses of the owner and the uploader of
// p into user ids with Users.ResolveEmail: an address that names no active
// user (or is malformed) is not_found, and one used by an actor who may not
// look users up forbidden.
func (s *Files) resolveEmails(ctx context.Context, actor *Actor, p *fileQuery) error {
	for _, e := range []struct {
		email string
		to    *int64
	}{{p.ownerEmail, &p.filter.OwnerUserID}, {p.upEmail, &p.filter.UploadedByUserID}} {
		if e.email == "" {
			continue
		}
		u, err := s.users.ResolveEmail(ctx, s.db, actor, e.email)
		if err != nil {
			return err
		}
		*e.to = u.ID
	}
	return nil
}

// applyViewer sets the viewer of f from actor and leaves out the
// conditions the actor may not use; it returns their names.
func (s *Files) applyViewer(actor *Actor, f *models.FileFilter) []string {
	v := models.FileViewer{
		GroupIDs: actor.GroupIDs, SharedView: actor.Has(models.PermissionSharedView),
		OthersView: actor.Has(models.PermissionOthersView),
	}
	if !actor.Local {
		v.UserID = actor.User.ID
	}
	v.Unrestricted = actor.IsAdmin() || (v.SharedView && v.OthersView)
	f.Viewer = v
	var ignored []string
	switch {
	case f.Scope == models.FileScopeShared && !v.SharedView && !actor.IsAdmin(),
		f.Scope == models.FileScopeOthers && !v.OthersView && !actor.IsAdmin():
		f.Scope = models.FileScopeAll
		ignored = append(ignored, qScope)
	}
	seesOthers := actor.IsAdmin() || v.OthersView
	if f.OwnerUserID > 0 && !seesOthers && f.OwnerUserID != v.UserID {
		f.OwnerUserID = 0
		ignored = append(ignored, qOwnerUserID)
	}
	if f.OwnerGroupID > 0 && !seesOthers && !slices.Contains(v.GroupIDs, f.OwnerGroupID) {
		f.OwnerGroupID = 0
		ignored = append(ignored, qOwnerGroup)
	}
	return ignored
}

// SavedFilter is a saved filter in the answers of the API.
type SavedFilter struct {
	ID           int64        `json:"id"`
	Name         string       `json:"name"`
	Query        string       `json:"query"`
	VocabVersion int64        `json:"vocab_version"`
	CreatedAt    i18n.UTCTime `json:"created_at"`
	UpdatedAt    i18n.UTCTime `json:"updated_at"`
	ETag         string       `json:"etag"`
	// RowVersion is the ETag of the saved filter.
	RowVersion int64 `json:"-"`
}

// SavedFilterList is the answer of GET /me/saved-filters.
type SavedFilterList struct {
	Items []SavedFilter `json:"items"`
}

// SavedFilterInput is the body of POST and PATCH /me/saved-filters.
type SavedFilterInput struct {
	Name  Optional[string] `json:"name"`
	Query Optional[string] `json:"query"`
}

// savedFilterDTO returns the answer of f.
func savedFilterDTO(f *models.SavedFilter) SavedFilter {
	return SavedFilter{
		ID: f.ID, Name: f.Name, Query: f.Query, VocabVersion: f.VocabVersion, CreatedAt: utcTime(f.CreatedAt),
		UpdatedAt: utcTime(f.UpdatedAt), ETag: ETag(f.RowVersion), RowVersion: f.RowVersion,
	}
}

// filterName returns the normalized name of a saved filter: NFC, without
// control characters and surrounding spaces, 1 to MaxSavedFilterName
// characters.
func filterName(name string, errs *[]FieldError) string {
	n := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, norm.NFC.String(name)))
	switch l := len([]rune(n)); {
	case l == 0:
		*errs = append(*errs, FieldLimit("name", RuleTooShort, 1))
	case l > MaxSavedFilterName:
		*errs = append(*errs, FieldLimit("name", RuleTooLong, MaxSavedFilterName))
	}
	return n
}

// filterQuery returns the normalized form of a saved query string; a query
// that does not parse is validation_failed.
func filterQuery(raw string, errs *[]FieldError) string {
	values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
	if err == nil {
		_, err = parseFileQuery(values, time.UTC, 0)
	}
	if err != nil {
		*errs = append(*errs, Field("query", RuleInvalidFormat))
		return ""
	}
	q := NormalizeFileQuery(values).Encode()
	if len(q) > MaxSavedFilterQuery {
		*errs = append(*errs, FieldLimit("query", RuleTooLong, MaxSavedFilterQuery))
	}
	return q
}

// ListSavedFilters returns the saved filters of actor, by name.
func (s *Files) ListSavedFilters(ctx context.Context, actor *Actor) (SavedFilterList, error) {
	if actor.Local {
		return SavedFilterList{}, errNoAccount
	}
	list, err := models.ListSavedFilters(ctx, s.db, actor.User.ID)
	if err != nil {
		return SavedFilterList{}, err
	}
	out := SavedFilterList{Items: make([]SavedFilter, 0, len(list))}
	for i := range list {
		out.Items = append(out.Items, savedFilterDTO(&list[i]))
	}
	return out, nil
}

// CreateSavedFilter saves a filter of actor: MaxSavedFilters at most, the
// name unique for the user.
func (s *Files) CreateSavedFilter(ctx context.Context, actor *Actor, in SavedFilterInput) (SavedFilter, error) {
	if actor.Local {
		return SavedFilter{}, errNoAccount
	}
	errs := notNullable(nullMember{"name", in.Name.Null}, nullMember{"query", in.Query.Null})
	if !in.Name.Set {
		errs = append(errs, Field("name", RuleRequired))
	}
	if !in.Query.Set {
		errs = append(errs, Field("query", RuleRequired))
	}
	name, query := filterName(in.Name.Value, &errs), filterQuery(in.Query.Value, &errs)
	if len(errs) > 0 {
		return SavedFilter{}, Invalid(errs...)
	}
	now := s.now().Unix()
	f := models.SavedFilter{UserID: actor.User.ID, Name: name, Query: query, VocabVersion: FilterVocabVersion,
		CreatedAt: now, UpdatedAt: now}
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		n, err := models.CountUserSavedFilters(ctx, tx, actor.User.ID)
		if err != nil {
			return err
		}
		if n >= MaxSavedFilters {
			return Invalid(FieldLimit("saved_filters", RuleOutOfRange, MaxSavedFilters))
		}
		return savedFilterWrite(models.InsertSavedFilter(ctx, tx, &f))
	})
	if err != nil {
		return SavedFilter{}, err
	}
	return savedFilterDTO(&f), nil
}

// savedFilterWrite turns a duplicate name into validation_failed.
func savedFilterWrite(err error) error {
	if models.IsUniqueViolation(err) {
		return Invalid(Field("name", RuleNotAllowed))
	}
	return err
}

// ownFilter reads the saved filter id of actor; those of others are
// not_found.
func ownFilter(ctx context.Context, q models.Querier, actor *Actor, id int64) (models.SavedFilter, error) {
	if actor.Local {
		return models.SavedFilter{}, errNoAccount
	}
	f, err := models.GetSavedFilter(ctx, q, id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && f.UserID != actor.User.ID) {
		return f, ErrNotFound
	}
	return f, err
}

// UpdateSavedFilter renames the saved filter id of actor or replaces its
// query.
func (s *Files) UpdateSavedFilter(ctx context.Context, actor *Actor, id int64, in SavedFilterInput, ifMatch string) (SavedFilter, error) {
	errs := notNullable(nullMember{"name", in.Name.Null}, nullMember{"query", in.Query.Null})
	var name, query string
	if in.Name.Present() {
		name = filterName(in.Name.Value, &errs)
	}
	if in.Query.Present() {
		query = filterQuery(in.Query.Value, &errs)
	}
	if len(errs) > 0 {
		return SavedFilter{}, Invalid(errs...)
	}
	var out models.SavedFilter
	err := inTx(ctx, s.db, func(tx *sql.Tx) error {
		f, err := ownFilter(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, f.RowVersion); err != nil {
			return err
		}
		if in.Name.Present() {
			f.Name = name
		}
		if in.Query.Present() {
			f.Query, f.VocabVersion = query, FilterVocabVersion
		}
		now := s.now().Unix()
		ok, err := models.UpdateSavedFilter(ctx, tx, &f, now)
		if err = savedFilterWrite(err); err != nil {
			return err
		}
		if !ok {
			return ErrPreconditionFailed
		}
		f.RowVersion++
		f.UpdatedAt = now
		out = f
		return nil
	})
	if err != nil {
		return SavedFilter{}, err
	}
	return savedFilterDTO(&out), nil
}

// DeleteSavedFilter deletes the saved filter id of actor.
func (s *Files) DeleteSavedFilter(ctx context.Context, actor *Actor, id int64, ifMatch string) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error {
		f, err := ownFilter(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if err := matchETag(ifMatch, f.RowVersion); err != nil {
			return err
		}
		return models.DeleteSavedFilter(ctx, tx, id)
	})
}
