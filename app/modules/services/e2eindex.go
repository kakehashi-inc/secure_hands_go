package services

import (
	"context"
	"net/url"
	"slices"

	"secure_hands/app/models"
)

// MaxE2EIndexEntries is the most entries of an end-to-end index; a list
// with more is cut there and marked truncated.
const MaxE2EIndexEntries = 5000

// E2EIndexEntry is an end-to-end encrypted file in an index: what a
// client needs to decrypt its name for searching and sorting.
type E2EIndexEntry struct {
	ID        int64        `json:"id"`
	SortValue any          `json:"sort_value"`
	E2EHeader string       `json:"e2e_header"`
	E2EMeta   string       `json:"e2e_meta"`
	Envelope  *E2EEnvelope `json:"envelope"`
}

// E2EIndex is the answer of GET /files/e2e-index and GET
// /received-files/e2e-index.
type E2EIndex struct {
	Items     []E2EIndexEntry `json:"items"`
	Truncated bool            `json:"truncated"`
}

// indexQuery returns query without its paging, which an index does not
// take: q, cursor, limit and with_total are validation_failed not_allowed.
func indexQuery(query url.Values) error {
	for _, name := range []string{qQ, qCursor, qLimit, qWithTotal} {
		if query.Has(name) {
			return Invalid(Field(name, RuleNotAllowed))
		}
	}
	return nil
}

// e2eOnly returns the encryption condition enc limited to end-to-end
// encrypted files, and false when enc selects none of them.
func e2eOnly(enc []string) ([]string, bool) {
	switch {
	case len(enc) == 0, slices.Contains(enc, models.EncryptionE2E):
		return []string{models.EncryptionE2E}, true
	case slices.Contains(enc, models.EncryptionBoth):
		return []string{models.EncryptionBoth}, true
	}
	return nil, false
}

// GetFileE2EIndex returns the end-to-end encrypted sent files that actor
// sees under query (the conditions and the order of GET /files), at most
// MaxE2EIndexEntries of them.
func (s *Files) GetFileE2EIndex(ctx context.Context, actor *Actor, query url.Values) (E2EIndex, error) {
	if err := indexQuery(query); err != nil {
		return E2EIndex{}, err
	}
	p, err := parseFileQuery(query, userLocation(&actor.User), s.now().Unix())
	if err != nil {
		return E2EIndex{}, err
	}
	if err := s.resolveEmails(ctx, actor, &p); err != nil {
		return E2EIndex{}, err
	}
	s.applyViewer(actor, &p.filter)
	enc, ok := e2eOnly(p.filter.Encryption)
	if !ok {
		return E2EIndex{Items: []E2EIndexEntry{}}, nil
	}
	p.filter.Encryption = enc
	files, err := models.ListFiles(ctx, s.db, p.filter,
		models.FilePage{Sort: p.sort, Desc: p.desc, Limit: MaxE2EIndexEntries + 1})
	if err != nil {
		return E2EIndex{}, err
	}
	return s.e2eIndex(ctx, actor, files, p.sort)
}

// GetReceivedE2EIndex returns the end-to-end encrypted received files that
// actor sees under query (the conditions and the order of GET
// /received-files), at most MaxE2EIndexEntries of them.
func (s *Files) GetReceivedE2EIndex(ctx context.Context, actor *Actor, query url.Values) (E2EIndex, error) {
	if err := indexQuery(query); err != nil {
		return E2EIndex{}, err
	}
	p, err := parseReceivedQuery(query, userLocation(&actor.User), true)
	if err != nil {
		return E2EIndex{}, err
	}
	if id := p.filter.FileRequestID; id != 0 {
		_, rights, err := loadRequest(ctx, s.db, actor, id)
		if err == nil {
			err = rights.require(rights.files)
		}
		if err != nil {
			return E2EIndex{}, err
		}
	}
	f := &p.filter
	f.Viewer = models.FileViewer{GroupIDs: actor.GroupIDs, OthersView: actor.Has(models.PermissionOthersView),
		Unrestricted: actor.IsAdmin()}
	if !actor.Local {
		f.Viewer.UserID = actor.User.ID
	}
	enc, ok := e2eOnly(f.Encryption)
	if !ok {
		return E2EIndex{Items: []E2EIndexEntry{}}, nil
	}
	f.Encryption = enc
	files, err := models.ListReceivedFiles(ctx, s.db, *f,
		models.FilePage{Sort: p.sort, Desc: p.desc, Limit: MaxE2EIndexEntries + 1})
	if err != nil {
		return E2EIndex{}, err
	}
	return s.e2eIndex(ctx, actor, files, p.sort)
}

// e2eIndex returns the index of files ordered by sort for actor, cut at
// MaxE2EIndexEntries.
func (s *Files) e2eIndex(ctx context.Context, actor *Actor, files []models.File, sort string) (E2EIndex, error) {
	out := E2EIndex{Items: make([]E2EIndexEntry, 0, min(len(files), MaxE2EIndexEntries))}
	if len(files) > MaxE2EIndexEntries {
		files, out.Truncated = files[:MaxE2EIndexEntries], true
	}
	blobIDs := make([]int64, len(files))
	for i := range files {
		blobIDs[i] = files[i].BlobID
	}
	blobs, err := models.ListBlobsByIDs(ctx, s.db, compactIDs(blobIDs))
	if err != nil {
		return E2EIndex{}, err
	}
	headers := map[int64][]byte{}
	for _, b := range blobs {
		headers[b.ID] = b.E2EHeader
	}
	for i := range files {
		f := &files[i]
		if f.E2EMeta == nil {
			continue
		}
		env, err := fileEnvelope(ctx, s.db, actor, f)
		if err != nil {
			return E2EIndex{}, err
		}
		out.Items = append(out.Items, E2EIndexEntry{
			ID: f.ID, SortValue: sortValue(f, sort), E2EHeader: b64(headers[f.BlobID]), E2EMeta: b64(f.E2EMeta),
			Envelope: env,
		})
	}
	return out, nil
}

// sortValue returns the value of the sort key sort of f in an index: a
// time as UTC RFC 3339, a count or a size as a number, and null for a file
// without the value (no expiry, a name kept in the metadata envelope).
func sortValue(f *models.File, sort string) any {
	v := models.FileCursorOf(f, sort).Value
	n, ok := v.(int64)
	switch {
	case v == nil:
		return nil
	case ok && (sort == models.FileSortUploaded || sort == models.FileSortExpires):
		return utcTime(n)
	}
	return v
}
