package services

import (
	"archive/zip"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/security"
)

// Limits of the ZIP archives.
const (
	// ArchiveTicketSeconds is the lifetime of an archive ticket.
	ArchiveTicketSeconds = 60
	// MaxArchiveBytes is the largest total size of the files of an archive.
	MaxArchiveBytes = 100 << 30
	// MaxArchivesPerUser is the most archives one user downloads at once.
	MaxArchivesPerUser = 2
	// MaxArchiveTicketsPerUser is the most unused tickets one user holds;
	// issuing one more drops the one that expires first.
	MaxArchiveTicketsPerUser = 10
	// archiveKind is params.kind of concurrency_limited for the archives.
	archiveKind = "archive"
	// fileIDsField names the list of files in the errors.
	fileIDsField = "file_ids"
)

// ArchiveRequest is the body of POST /files/archive.
type ArchiveRequest struct {
	FileIDs Optional[[]int64] `json:"file_ids"`
}

// ArchiveTicket is the answer of POST /files/archive: the ticket of GET
// /files/archive/{ticket}/content, the number of files the archive holds
// (end-to-end encrypted files are left out) and their total size.
type ArchiveTicket struct {
	Ticket    string       `json:"ticket"`
	ExpiresAt i18n.UTCTime `json:"expires_at"`
	Files     int64        `json:"files"`
	Size      int64        `json:"size"`
}

// archiveTicket is an issued ticket: who may use it, until when, and the
// files.
type archiveTicket struct {
	userID   int64
	apiKeyID int64
	session  int64
	fileIDs  []int64
	expires  time.Time
}

// archiveTickets holds the tickets in memory, and the archives being sent
// per user. Expired tickets are dropped when a ticket is issued or used,
// and a user holds at most MaxArchiveTicketsPerUser of them.
type archiveTickets struct {
	mu      sync.Mutex
	tickets map[string]archiveTicket
	active  map[int64]int
}

func newArchiveTickets() *archiveTickets {
	return &archiveTickets{tickets: map[string]archiveTicket{}, active: map[int64]int{}}
}

// prune drops the tickets expired at now; t.mu is held.
func (t *archiveTickets) prune(now time.Time) {
	for k, v := range t.tickets {
		if !now.Before(v.expires) {
			delete(t.tickets, k)
		}
	}
}

// add keeps the ticket t under token, first dropping the tickets of its
// user that expire first while the user holds MaxArchiveTicketsPerUser or
// more; t.mu is held.
func (t *archiveTickets) add(token string, ticket archiveTicket) {
	for {
		count, oldest := 0, ""
		for k, v := range t.tickets {
			if v.userID != ticket.userID {
				continue
			}
			count++
			if oldest == "" || v.expires.Before(t.tickets[oldest].expires) {
				oldest = k
			}
		}
		if count < MaxArchiveTicketsPerUser {
			break
		}
		delete(t.tickets, oldest)
	}
	t.tickets[token] = ticket
}

// ticketOwner returns the user, API key and session of actor as a ticket
// keeps them.
func ticketOwner(actor *Actor) (user, key, session int64) {
	if actor.APIKey != nil {
		key = actor.APIKey.ID
	}
	if actor.Session != nil {
		session = actor.Session.ID
	}
	return actor.User.ID, key, session
}

// archiveFiles reads the files of ids for actor in that order: every file
// must be visible and downloadable (not_found for the whole request
// otherwise, with the ids in params.file_ids). End-to-end encrypted files
// are left out.
func archiveFiles(ctx context.Context, q models.Querier, actor *Actor, ids []int64) ([]models.File, error) {
	var out []models.File
	var missing []int64
	for _, id := range ids {
		f, rights, err := loadFile(ctx, q, actor, id)
		if err == nil && !rights.download {
			err = ErrNotFound
		}
		switch {
		case err == ErrNotFound || err == ErrForbidden:
			missing = append(missing, id)
		case err != nil:
			return nil, err
		case f.E2EMeta == nil:
			out = append(out, f)
		}
	}
	if len(missing) > 0 {
		return nil, &Error{Code: CodeNotFound, Message: "files of the archive were not found",
			Params: map[string]any{fileIDsField: missing}}
	}
	return out, nil
}

// checkArchive checks the files ids of an archive for actor: 1 to
// MaxBulkFiles distinct ids, all visible and downloadable, at least one
// that is not end-to-end encrypted, at most MaxArchiveBytes in total. It
// returns the files of the archive and their total size.
func checkArchive(ctx context.Context, q models.Querier, actor *Actor, ids []int64, present bool) ([]models.File, int64, error) {
	switch {
	case !present || len(ids) == 0:
		return nil, 0, Invalid(FieldLimit(fileIDsField, RuleTooShort, 1))
	case len(ids) > MaxBulkFiles:
		return nil, 0, Invalid(FieldLimit(fileIDsField, RuleTooLong, MaxBulkFiles))
	case len(compactIDs(append([]int64(nil), ids...))) != len(ids):
		return nil, 0, Invalid(Field(fileIDsField, RuleNotAllowed))
	}
	files, err := archiveFiles(ctx, q, actor, ids)
	if err != nil {
		return nil, 0, err
	}
	if len(files) == 0 {
		return nil, 0, Invalid(Field(fileIDsField, RuleNotAllowed))
	}
	var size int64
	for _, f := range files {
		size += f.SizeBytes
	}
	if size > MaxArchiveBytes {
		return nil, 0, Invalid(FieldLimit(fileIDsField, RuleOutOfRange, MaxArchiveBytes))
	}
	return files, size, nil
}

// CreateArchive checks the files of in for actor (checkArchive) and issues
// a ticket for their ZIP archive.
func (s *Files) CreateArchive(ctx context.Context, actor *Actor, in ArchiveRequest) (ArchiveTicket, error) {
	if actor.Local {
		return ArchiveTicket{}, errNoAccount
	}
	ids := in.FileIDs.Value
	files, size, err := checkArchive(ctx, s.db, actor, ids, in.FileIDs.Present())
	if err != nil {
		return ArchiveTicket{}, err
	}
	return s.issueArchive(actor, ids, files, size)
}

// issueArchive issues to actor a ticket for the ZIP archive of the files
// ids, checked before: files are those the archive holds and size their
// total size.
func (s *Files) issueArchive(actor *Actor, ids []int64, files []models.File, size int64) (ArchiveTicket, error) {
	token, err := security.NewLinkToken()
	if err != nil {
		return ArchiveTicket{}, err
	}
	now := s.now()
	user, key, session := ticketOwner(actor)
	t := archiveTicket{userID: user, apiKeyID: key, session: session, fileIDs: ids,
		expires: now.Add(ArchiveTicketSeconds * time.Second)}
	s.archives.mu.Lock()
	s.archives.prune(now)
	s.archives.add(token, t)
	s.archives.mu.Unlock()
	return ArchiveTicket{Ticket: token, ExpiresAt: utcTime(t.expires.Unix()), Files: int64(len(files)), Size: size}, nil
}

// Archive is a ZIP archive ready to be sent. Close it once sent.
type Archive struct {
	Name  string
	files []models.File
	loc   *time.Location
	s     *Files
	once  sync.Once
	// user holds a slot of the archives being sent; 0 for none.
	user int64
}

// Files returns the number of files the archive holds.
func (a *Archive) Files() int64 {
	return int64(len(a.files))
}

// archiveName returns the name of an archive made at now in loc.
func archiveName(now time.Time, loc *time.Location) string {
	return "files-" + i18n.FileStamp(now, loc) + ".zip"
}

// ticketOf returns the ticket that is valid at now for actor, who must be
// the user, session or API key it was issued to, and whether there is one;
// s.archives.mu is held.
func (s *Files) ticketOf(actor *Actor, ticket string, now time.Time) (archiveTicket, bool) {
	user, key, session := ticketOwner(actor)
	s.archives.prune(now)
	t, ok := s.archives.tickets[ticket]
	return t, ok && t.userID == user && t.apiKeyID == key && t.session == session
}

// ArchiveName returns the name of the archive of ticket while the ticket
// is valid for actor (not_found otherwise). It leaves the ticket unused,
// takes no slot and audits nothing.
func (s *Files) ArchiveName(actor *Actor, ticket string) (string, error) {
	if actor.Local {
		return "", errNoAccount
	}
	now := s.now()
	s.archives.mu.Lock()
	_, ok := s.ticketOf(actor, ticket, now)
	s.archives.mu.Unlock()
	if !ok {
		return "", ErrNotFound
	}
	return archiveName(now, userLocation(&actor.User)), nil
}

// OpenArchive takes the ticket for actor (ticketOf; a used, expired or
// unknown ticket is not_found), reads its files again with the rights of
// now and audits the download (file.zip_downloaded). A user sends
// MaxArchivesPerUser archives at most at once.
func (s *Files) OpenArchive(ctx context.Context, actor *Actor, ticket string) (*Archive, error) {
	if actor.Local {
		return nil, errNoAccount
	}
	now := s.now()
	s.archives.mu.Lock()
	t, ok := s.ticketOf(actor, ticket, now)
	if !ok {
		s.archives.mu.Unlock()
		return nil, ErrNotFound
	}
	if s.archives.active[t.userID] >= MaxArchivesPerUser {
		s.archives.mu.Unlock()
		return nil, ConcurrencyLimited(MaxArchivesPerUser, archiveKind)
	}
	delete(s.archives.tickets, ticket)
	s.archives.active[t.userID]++
	s.archives.mu.Unlock()
	a := &Archive{s: s, user: t.userID, loc: userLocation(&actor.User)}
	files, err := archiveFiles(ctx, s.db, actor, t.fileIDs)
	if err == nil && len(files) == 0 {
		err = ErrNotFound
	}
	if err == nil {
		err = s.auditArchive(ctx, actor, files)
	}
	if err != nil {
		a.Close()
		return nil, err
	}
	a.files = files
	a.Name = archiveName(now, a.loc)
	return a, nil
}

// LocalArchive prepares the ZIP archive of the files ids for the local
// actor (actor.Local), without a ticket or a slot: the files are checked as
// for CreateArchive (checkArchive) and the download is audited
// (file.zip_downloaded).
func (s *Files) LocalArchive(ctx context.Context, actor *Actor, ids []int64) (*Archive, error) {
	if !actor.Local {
		return nil, ErrForbidden
	}
	files, _, err := checkArchive(ctx, s.db, actor, ids, true)
	if err != nil {
		return nil, err
	}
	if err := s.auditArchive(ctx, actor, files); err != nil {
		return nil, err
	}
	loc := userLocation(&actor.User)
	return &Archive{s: s, files: files, loc: loc, Name: archiveName(s.now(), loc)}, nil
}

// auditArchive records the download of the archive of files by actor
// (file.zip_downloaded with the number, the total size and the ids).
func (s *Files) auditArchive(ctx context.Context, actor *Actor, files []models.File) error {
	var size int64
	ids := make([]int64, 0, len(files))
	for _, f := range files {
		size += f.SizeBytes
		ids = append(ids, f.ID)
	}
	return s.audit.inTx(ctx, s.db, func(tx *sql.Tx, b *auditBatch) error {
		return b.add(ctx, tx, actor, AuditEvent{Action: ActionFileZipDownloaded,
			Details: map[string]any{"files": len(files), "size": size, "file_ids": ids}})
	})
}

// userLocation returns the time zone of user, or the one of the OS.
func userLocation(user *models.User) *time.Location {
	if user.Timezone != "" {
		if loc, err := time.LoadLocation(user.Timezone); err == nil {
			return loc
		}
	}
	return time.Local
}

// Close frees the archive slot of the user, if it holds one.
func (a *Archive) Close() {
	a.once.Do(func() {
		if a.user == 0 {
			return
		}
		a.s.archives.mu.Lock()
		defer a.s.archives.mu.Unlock()
		if a.s.archives.active[a.user]--; a.s.archives.active[a.user] <= 0 {
			delete(a.s.archives.active, a.user)
		}
	})
}

// WriteTo writes the archive to w: stored (no compression) entries in the
// order of the request, named by ZipEntryName with " (2)", " (3)" and so
// on before the extension of a name seen before (ignoring case), dated at
// the upload of each file. It returns the bytes written; on an error the
// archive is incomplete.
func (a *Archive) WriteTo(ctx context.Context, w io.Writer) (int64, error) {
	cw := &countingWriter{w: w}
	zw := zip.NewWriter(cw)
	seen := map[string]bool{}
	for i := range a.files {
		f := &a.files[i]
		name := uniqueEntryName(security.ZipEntryName(f.Name), seen)
		hw, err := zw.CreateHeader(&zip.FileHeader{
			Name: name, Method: zip.Store, Modified: time.Unix(f.CreatedAt, 0).In(a.loc),
		})
		if err != nil {
			return cw.n, err
		}
		obj, err := a.s.openContent(ctx, f)
		if err != nil {
			return cw.n, err
		}
		_, err = io.Copy(hw, io.NewSectionReader(obj, 0, f.SizeBytes))
		_ = obj.Close()
		if err != nil {
			slog.Error("failed to read a file into an archive", "file_id", f.ID, "error", err)
			return cw.n, err
		}
	}
	err := zw.Close()
	a.s.addStat(models.UsageStat{BytesSent: cw.n})
	return cw.n, err
}

// uniqueEntryName returns name, or name with " (n)" before its extension
// when seen holds it already (ignoring case), and records the result.
func uniqueEntryName(name string, seen map[string]bool) string {
	out := name
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 2; seen[strings.ToLower(out)]; n++ {
		out = base + " (" + strconv.Itoa(n) + ")" + ext
	}
	seen[strings.ToLower(out)] = true
	return out
}

// countingWriter counts the bytes written through it.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
