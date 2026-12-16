package services

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/settings"
)

// Codes of the warnings of the status page.
const (
	WarningLowDisk                 = "low_disk"
	WarningPlainBlobs              = "plain_blobs"
	WarningRestartPending          = "restart_pending"
	WarningGarbageFailing          = "garbage_failing"
	WarningRequestsStoppedByPolicy = "requests_stopped_by_policy"
	WarningNoActiveAdmin           = "no_active_admin"
	WarningPublicURLNotHTTPS       = "public_url_not_https"
	WarningLogWriteFailed          = "log_write_failed"
)

// Limits of the status page and the statistics.
const (
	// GarbageFailingAttempts is how many failed attempts make a row of
	// storage_garbage count as failing.
	GarbageFailingAttempts = 3
	// StatusTransferDays is how many days of transfers the status page
	// shows, today included.
	StatusTransferDays = 30
	// MaxStatsDays is the longest period of the statistics.
	MaxStatsDays = 400
	// lowDiskMarginDivisor makes the low disk warning start at
	// upload.min_free_bytes plus a tenth of it.
	lowDiskMarginDivisor = 10
)

// Granularities of the statistics.
const (
	StatsDay  = "day"
	StatsHour = "hour"
)

// MailCounters are the numbers of the mails sent and failed since the
// server started, and the time and the step of the last failure.
type MailCounters struct {
	Sent, Failed    int64
	LastFailureAt   time.Time
	LastFailureStep string
}

// StatusPage collects the values of the status page, on each request
// without a cache, and the transfer statistics.
type StatusPage struct {
	db        *sql.DB
	snapshot  func(context.Context) *settings.Snapshot
	storage   *Storage
	dataDir   string
	publicURL string
	startedAt time.Time
	now       func() time.Time
	// LogFiles, when set, are the log files whose write failures are
	// reported.
	LogFiles *modules.LogFiles
	// Mail, when set, returns the mail counters.
	Mail func() MailCounters
	// RestartPending, when set, returns the saved settings that take effect
	// only after a restart.
	RestartPending func() []string
}

// NewStatusPage returns the status page of the server that started at
// startedAt with the data directory dataDir and the public URL publicURL,
// over the account operations users and the storage operations storage.
func NewStatusPage(users *Users, storage *Storage, dataDir, publicURL string, startedAt time.Time) *StatusPage {
	return &StatusPage{
		db: users.db, snapshot: users.snapshot, storage: storage, dataDir: dataDir, publicURL: publicURL,
		startedAt: startedAt, now: time.Now,
	}
}

// StatusServer is the program and the run of the server.
type StatusServer struct {
	Version       string       `json:"version"`
	GoVersion     string       `json:"go_version"`
	SQLiteVersion string       `json:"sqlite_version"`
	OS            string       `json:"os"`
	Arch          string       `json:"arch"`
	StartedAt     i18n.UTCTime `json:"started_at"`
	UptimeSeconds int64        `json:"uptime_seconds"`
}

// StatusMemory is the memory of the Go runtime (modules.MemoryBytes).
type StatusMemory struct {
	TotalBytes       uint64 `json:"total_bytes"`
	HeapObjectsBytes uint64 `json:"heap_objects_bytes"`
}

// StatusDisk is the file system of the data directory: its free and total
// bytes, the size of the database (the main file and the WAL) and
// upload.min_free_bytes.
type StatusDisk struct {
	FreeBytes    uint64 `json:"free_bytes"`
	TotalBytes   uint64 `json:"total_bytes"`
	DBBytes      int64  `json:"db_bytes"`
	MinFreeBytes int64  `json:"min_free_bytes"`
}

// StatusCounts are the numbers of the users and groups that are not
// deleted, of the files that are not deleted by kind (received files apart
// from the others whatever their owner) with their total size, of the links
// that are neither deleted nor expired by status, of the blobs stored
// without server-side encryption, and of the rows of storage_garbage and
// those that failed GarbageFailingAttempts times or more.
type StatusCounts struct {
	Users             int64 `json:"users"`
	Groups            int64 `json:"groups"`
	UserFiles         int64 `json:"user_files"`
	GroupFiles        int64 `json:"group_files"`
	SharedFiles       int64 `json:"shared_files"`
	ReceivedFiles     int64 `json:"received_files"`
	TotalFileBytes    int64 `json:"total_file_bytes"`
	RequestsAccepting int64 `json:"requests_accepting"`
	RequestsStopped   int64 `json:"requests_stopped"`
	PlainBlobs        int64 `json:"plain_blobs"`
	Garbage           int64 `json:"garbage"`
	GarbageFailing    int64 `json:"garbage_failing"`
}

// StatusMail is whether mail is set up (smtp.host) and the mail counters.
type StatusMail struct {
	Configured      bool          `json:"configured"`
	Sent            int64         `json:"sent"`
	Failed          int64         `json:"failed"`
	LastFailureAt   *i18n.UTCTime `json:"last_failure_at"`
	LastFailureStep *string       `json:"last_failure_step"`
}

// StatusLogFile is the number of lines of a kind of log file dropped
// because the file could not be written, and the time of the last failure.
type StatusLogFile struct {
	Dropped       int64         `json:"dropped"`
	LastFailureAt *i18n.UTCTime `json:"last_failure_at"`
}

// StatusLogFiles are the StatusLogFile of each kind of log file.
type StatusLogFiles struct {
	App    StatusLogFile `json:"app"`
	Error  StatusLogFile `json:"error"`
	Auth   StatusLogFile `json:"auth"`
	Access StatusLogFile `json:"access"`
	Audit  StatusLogFile `json:"audit"`
}

// StatsTotals are transfer counts.
type StatsTotals struct {
	Downloads      int64 `json:"downloads"`
	BytesSent      int64 `json:"bytes_sent"`
	Uploads        int64 `json:"uploads"`
	BytesReceived  int64 `json:"bytes_received"`
	RequestUploads int64 `json:"request_uploads"`
}

// StatsBucket are the transfer counts of the day or the hour that starts at
// Start.
type StatsBucket struct {
	Start i18n.UTCTime `json:"start"`
	StatsTotals
}

// StatusTransfer are the transfer counts of all time and of each of the
// last StatusTransferDays days (today included, the oldest first, days
// without transfers included).
type StatusTransfer struct {
	AllTime    StatsTotals   `json:"all_time"`
	Last30Days []StatsBucket `json:"last_30_days"`
}

// StatusWarning is a warning of the status page: its code and the values
// that its message shows.
type StatusWarning struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitzero"`
}

// SystemStatus is the answer of GET /system/status.
type SystemStatus struct {
	CollectedAt i18n.UTCTime     `json:"collected_at"`
	Server      StatusServer     `json:"server"`
	Memory      StatusMemory     `json:"memory"`
	Disk        StatusDisk       `json:"disk"`
	Storage     []StorageBackend `json:"storage"`
	Counts      StatusCounts     `json:"counts"`
	Mail        StatusMail       `json:"mail"`
	LogFiles    StatusLogFiles   `json:"log_files"`
	Transfer    StatusTransfer   `json:"transfer"`
	Warnings    []StatusWarning  `json:"warnings"`
}

// Collect returns the status of the server now, in the time zone of the
// actor for the transfers of the last days, with the warnings
// (statusWarnings). Admins only.
func (p *StatusPage) Collect(ctx context.Context, actor *Actor) (SystemStatus, error) {
	if err := RequireAdmin(actor); err != nil {
		return SystemStatus{}, err
	}
	now := p.now()
	snap := p.snapshot(ctx)
	out := SystemStatus{CollectedAt: i18n.NewUTCTime(now), Warnings: []StatusWarning{}}
	out.Server = StatusServer{
		Version: modules.AppVersion, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		StartedAt: i18n.NewUTCTime(p.startedAt), UptimeSeconds: int64(now.Sub(p.startedAt) / time.Second),
	}
	if err := p.db.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&out.Server.SQLiteVersion); err != nil {
		return SystemStatus{}, err
	}
	out.Memory.TotalBytes, out.Memory.HeapObjectsBytes = modules.MemoryBytes()
	disk, err := p.disk(snap)
	if err != nil {
		return SystemStatus{}, err
	}
	out.Disk = disk
	backends, err := p.storage.Status(ctx, actor)
	if err != nil {
		return SystemStatus{}, err
	}
	out.Storage = backends.Items
	stoppedByPolicy, err := p.counts(ctx, snap, now.Unix(), &out.Counts)
	if err != nil {
		return SystemStatus{}, err
	}
	out.Mail = p.mail(snap)
	out.LogFiles = p.logFiles()
	if out.Transfer, err = p.transfer(ctx, userLocation(&actor.User), now); err != nil {
		return SystemStatus{}, err
	}
	admins, err := models.CountActiveAdmins(ctx, p.db)
	if err != nil {
		return SystemStatus{}, err
	}
	out.Warnings = p.statusWarnings(snap, &out, stoppedByPolicy, admins)
	return out, nil
}

// disk returns the space of the file system of the data directory and the
// size of the database files.
func (p *StatusPage) disk(snap *settings.Snapshot) (StatusDisk, error) {
	free, total, err := modules.DiskSpace(p.dataDir)
	if err != nil {
		return StatusDisk{}, err
	}
	out := StatusDisk{FreeBytes: free, TotalBytes: total, MinFreeBytes: snap.Int(settings.UploadMinFreeBytes)}
	dbPath := filepath.Join(p.dataDir, modules.DBFileName)
	for _, name := range []string{dbPath, dbPath + "-wal"} {
		st, err := os.Stat(name)
		switch {
		case err == nil:
			out.DBBytes += st.Size()
		case !errors.Is(err, fs.ErrNotExist):
			return StatusDisk{}, err
		}
	}
	return out, nil
}

// counts fills c and returns how many links are stopped while
// requests.enabled is on, that is by the password or encryption policy.
func (p *StatusPage) counts(ctx context.Context, snap *settings.Snapshot, now int64, c *StatusCounts) (int64, error) {
	var err error
	if c.Users, err = models.CountActiveUsers(ctx, p.db); err != nil {
		return 0, err
	}
	if c.Groups, err = models.CountActiveGroups(ctx, p.db); err != nil {
		return 0, err
	}
	files, err := models.CountFilesByKind(ctx, p.db)
	if err != nil {
		return 0, err
	}
	c.UserFiles, c.GroupFiles, c.SharedFiles, c.ReceivedFiles, c.TotalFileBytes =
		files.User, files.Group, files.Shared, files.Received, files.Bytes
	links, err := models.ListLiveFileRequests(ctx, p.db, now)
	if err != nil {
		return 0, err
	}
	for i := range links {
		switch requestStatus(snap, &links[i], now) {
		case RequestAccepting:
			c.RequestsAccepting++
		case RequestStopped:
			c.RequestsStopped++
		}
	}
	if c.PlainBlobs, err = models.CountAllPlainBlobs(ctx, p.db); err != nil {
		return 0, err
	}
	if c.Garbage, c.GarbageFailing, err = models.CountStorageGarbage(ctx, p.db, GarbageFailingAttempts); err != nil {
		return 0, err
	}
	if !snap.Bool(settings.RequestsEnabled) {
		return 0, nil
	}
	return c.RequestsStopped, nil
}

// mail returns the mail state.
func (p *StatusPage) mail(snap *settings.Snapshot) StatusMail {
	out := StatusMail{Configured: snap.String(settings.SMTPHost) != ""}
	if p.Mail == nil {
		return out
	}
	m := p.Mail()
	out.Sent, out.Failed, out.LastFailureAt = m.Sent, m.Failed, i18n.OptionalUTCTime(m.LastFailureAt)
	if m.LastFailureStep != "" {
		out.LastFailureStep = &m.LastFailureStep
	}
	return out
}

// logFiles returns the write failures of each kind of log file.
func (p *StatusPage) logFiles() StatusLogFiles {
	stat := func(kind modules.LogKind) StatusLogFile {
		s := p.LogFiles.Stats(kind)
		return StatusLogFile{Dropped: s.Dropped, LastFailureAt: i18n.OptionalUTCTime(s.LastFailureAt)}
	}
	return StatusLogFiles{
		App: stat(modules.LogApp), Error: stat(modules.LogError), Auth: stat(modules.LogAuth),
		Access: stat(modules.LogAccess), Audit: stat(modules.LogAudit),
	}
}

// transfer returns the transfers of all time and of the last
// StatusTransferDays days in loc.
func (p *StatusPage) transfer(ctx context.Context, loc *time.Location, now time.Time) (StatusTransfer, error) {
	all, _, err := models.SumUsageStats(ctx, p.db)
	if err != nil {
		return StatusTransfer{}, err
	}
	today := bucketStart(now, loc, false)
	first := today.AddDate(0, 0, 1-StatusTransferDays)
	rows, err := models.ListUsageStats(ctx, p.db, first.Unix(), today.AddDate(0, 0, 1).Unix())
	if err != nil {
		return StatusTransfer{}, err
	}
	byDay := map[int64]StatsTotals{}
	for _, b := range aggregate(rows, loc, false) {
		byDay[b.Start.Time().Unix()] = b.StatsTotals
	}
	out := StatusTransfer{AllTime: totalsOf(all), Last30Days: make([]StatsBucket, 0, StatusTransferDays)}
	for i := range StatusTransferDays {
		day := first.AddDate(0, 0, i)
		out.Last30Days = append(out.Last30Days, StatsBucket{Start: i18n.NewUTCTime(day), StatsTotals: byDay[day.Unix()]})
	}
	return out, nil
}

// statusWarnings returns the warnings of the status s: free disk space
// below upload.min_free_bytes plus a tenth of it, blobs without server-side
// encryption while the policy is optional_on or required, saved settings
// that wait for a restart, garbage that keeps failing, links stopped by
// the password or encryption policy, no active administrator, a public URL
// that is not a secure connection, and dropped lines of log files.
func (p *StatusPage) statusWarnings(snap *settings.Snapshot, s *SystemStatus, stoppedByPolicy, admins int64) []StatusWarning {
	out := []StatusWarning{}
	add := func(code string, params map[string]any) {
		out = append(out, StatusWarning{Code: code, Params: params})
	}
	if limit := uint64(s.Disk.MinFreeBytes + s.Disk.MinFreeBytes/lowDiskMarginDivisor); s.Disk.FreeBytes < limit {
		add(WarningLowDisk, map[string]any{"free_bytes": s.Disk.FreeBytes, "min_free_bytes": s.Disk.MinFreeBytes})
	}
	if policy := snap.String(settings.EncryptionServerPolicy); s.Counts.PlainBlobs > 0 &&
		(policy == settings.PolicyOptionalOn || policy == settings.PolicyRequired) {
		add(WarningPlainBlobs, map[string]any{"count": s.Counts.PlainBlobs})
	}
	if p.RestartPending != nil {
		if keys := p.RestartPending(); len(keys) > 0 {
			add(WarningRestartPending, map[string]any{"keys": keys})
		}
	}
	if s.Counts.GarbageFailing > 0 {
		add(WarningGarbageFailing, map[string]any{"count": s.Counts.GarbageFailing})
	}
	if stoppedByPolicy > 0 {
		add(WarningRequestsStoppedByPolicy, map[string]any{"count": stoppedByPolicy})
	}
	if admins == 0 {
		add(WarningNoActiveAdmin, map[string]any{"command": modules.CreateAdminCommand})
	}
	if !settings.IsSecurePublicURL(p.publicURL) {
		add(WarningPublicURLNotHTTPS, nil)
	}
	var kinds []string
	for _, k := range modules.LogKinds {
		if p.LogFiles.Stats(k).Dropped > 0 {
			kinds = append(kinds, k.String())
		}
	}
	if len(kinds) > 0 {
		add(WarningLogWriteFailed, map[string]any{"kinds": kinds})
	}
	return out
}

// totalsOf returns the transfer counts of s.
func totalsOf(s models.UsageStat) StatsTotals {
	return StatsTotals{
		Downloads: s.Downloads, BytesSent: s.BytesSent, Uploads: s.Uploads, BytesReceived: s.BytesReceived,
		RequestUploads: s.RequestUploads,
	}
}

// add adds the counts of o to t.
func (t *StatsTotals) add(o StatsTotals) {
	t.Downloads += o.Downloads
	t.BytesSent += o.BytesSent
	t.Uploads += o.Uploads
	t.BytesReceived += o.BytesReceived
	t.RequestUploads += o.RequestUploads
}

// bucketStart returns the start of the day, or with hour of the hour, in
// loc that holds t. The hours of a day with a change of the clock stay
// apart.
func bucketStart(t time.Time, loc *time.Location, hour bool) time.Time {
	lt := t.In(loc)
	if hour {
		return lt.Add(-time.Duration(lt.Minute())*time.Minute - time.Duration(lt.Second())*time.Second).Truncate(time.Second)
	}
	y, m, d := lt.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// aggregate adds the 15-minute rows into the days, or with hour the hours,
// of loc and returns the buckets with transfers, the oldest first.
func aggregate(rows []models.UsageStat, loc *time.Location, hour bool) []StatsBucket {
	var out []StatsBucket
	index := map[int64]int{}
	for _, r := range rows {
		start := bucketStart(time.Unix(r.BucketStart, 0), loc, hour)
		i, ok := index[start.Unix()]
		if !ok {
			i = len(out)
			index[start.Unix()] = i
			out = append(out, StatsBucket{Start: i18n.NewUTCTime(start)})
		}
		out[i].add(totalsOf(r))
	}
	slices.SortFunc(out, func(a, b StatsBucket) int { return a.Start.Time().Compare(b.Start.Time()) })
	return slices.DeleteFunc(out, func(b StatsBucket) bool { return b.StatsTotals == StatsTotals{} })
}

// StatsQuery is the query of GET /system/stats: the period [From, To) and
// the granularity (StatsDay or StatsHour).
type StatsQuery struct {
	From, To    *time.Time
	Granularity string
}

// Stats is the answer of GET /system/stats: the buckets with transfers of
// the period in the time zone of the caller, the totals of the period and
// of all time, and the start of the earliest recorded bucket.
type Stats struct {
	Granularity     string        `json:"granularity"`
	Timezone        string        `json:"timezone"`
	Buckets         []StatsBucket `json:"buckets"`
	PeriodTotal     StatsTotals   `json:"period_total"`
	AllTimeTotal    StatsTotals   `json:"all_time_total"`
	CollectingSince *i18n.UTCTime `json:"collecting_since"`
}

// Stats returns the transfer statistics of q in the time zone of the actor
// (the owner of an API key). They are read from usage_stats only, so the
// counts of the last UsageSaveDelay may be missing. from and to are
// required, to after from and at most MaxStatsDays days later. Admins only.
func (p *StatusPage) Stats(ctx context.Context, actor *Actor, q StatsQuery) (Stats, error) {
	if err := RequireAdmin(actor); err != nil {
		return Stats{}, err
	}
	var errs []FieldError
	if q.From == nil {
		errs = append(errs, Field("from", RuleRequired))
	}
	if q.To == nil {
		errs = append(errs, Field("to", RuleRequired))
	}
	if q.From != nil && q.To != nil {
		switch {
		case !q.To.After(*q.From):
			errs = append(errs, Field("to", RuleOutOfRange))
		case q.To.Sub(*q.From) > MaxStatsDays*24*time.Hour:
			errs = append(errs, FieldLimit("to", RuleOutOfRange, MaxStatsDays))
		}
	}
	switch q.Granularity {
	case StatsDay, StatsHour:
	case "":
		errs = append(errs, Field("granularity", RuleRequired))
	default:
		errs = append(errs, Field("granularity", RuleInvalidFormat))
	}
	if len(errs) > 0 {
		return Stats{}, Invalid(errs...)
	}
	loc := userLocation(&actor.User)
	rows, err := models.ListUsageStats(ctx, p.db, q.From.Unix(), q.To.Unix())
	if err != nil {
		return Stats{}, err
	}
	all, first, err := models.SumUsageStats(ctx, p.db)
	if err != nil {
		return Stats{}, err
	}
	out := Stats{
		Granularity: q.Granularity, Timezone: loc.String(), Buckets: aggregate(rows, loc, q.Granularity == StatsHour),
		AllTimeTotal: totalsOf(all), CollectingSince: optionalUTCTime(first),
	}
	if out.Buckets == nil {
		out.Buckets = []StatsBucket{}
	}
	for _, r := range rows {
		out.PeriodTotal.add(totalsOf(r))
	}
	return out, nil
}
