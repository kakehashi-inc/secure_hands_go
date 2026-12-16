package cli

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"secure_hands/app/modules"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// notRunningValue is the value of a row of stats show that only a running
// server knows, in the local mode without one.
const notRunningValue = "not running"

// StatsCmd groups the commands on the status and the statistics of the
// server.
type StatsCmd struct {
	Show  StatsShowCmd  `cmd:"" help:"Show the status of the server: version, memory, disk, storage, counts, mail, log files, transfers and warnings"`
	Usage StatsUsageCmd `cmd:"" help:"Show the downloads and the uploads of a period by day or by hour"`
}

// statusServerJSON is the server member of stats show --json: started_at
// and uptime_seconds are null when the server does not run.
type statusServerJSON struct {
	Version       string        `json:"version"`
	GoVersion     string        `json:"go_version"`
	SQLiteVersion string        `json:"sqlite_version"`
	OS            string        `json:"os"`
	Arch          string        `json:"arch"`
	StartedAt     *i18n.UTCTime `json:"started_at"`
	UptimeSeconds *int64        `json:"uptime_seconds"`
}

// statusMailJSON is the mail member of stats show --json: the counters
// are null when the server does not run.
type statusMailJSON struct {
	Configured      bool          `json:"configured"`
	Sent            *int64        `json:"sent"`
	Failed          *int64        `json:"failed"`
	LastFailureAt   *i18n.UTCTime `json:"last_failure_at"`
	LastFailureStep *string       `json:"last_failure_step"`
}

// statusJSON is the answer of stats show --json: GET /system/status with
// running, and null for the values that only a running server knows when
// it does not run.
type statusJSON struct {
	Running     bool                      `json:"running"`
	CollectedAt i18n.UTCTime              `json:"collected_at"`
	Server      statusServerJSON          `json:"server"`
	Memory      *services.StatusMemory    `json:"memory"`
	Disk        services.StatusDisk       `json:"disk"`
	Storage     []services.StorageBackend `json:"storage"`
	Counts      services.StatusCounts     `json:"counts"`
	Mail        statusMailJSON            `json:"mail"`
	LogFiles    *services.StatusLogFiles  `json:"log_files"`
	Transfer    services.StatusTransfer   `json:"transfer"`
	Warnings    []services.StatusWarning  `json:"warnings"`
}

// newStatusJSON returns st as the answer of stats show --json.
func newStatusJSON(st serverStatus) statusJSON {
	s := st.SystemStatus
	out := statusJSON{
		Running: st.Running, CollectedAt: s.CollectedAt,
		Server: statusServerJSON{
			Version: s.Server.Version, GoVersion: s.Server.GoVersion, SQLiteVersion: s.Server.SQLiteVersion,
			OS: s.Server.OS, Arch: s.Server.Arch,
		},
		Disk: s.Disk, Storage: s.Storage, Counts: s.Counts, Mail: statusMailJSON{Configured: s.Mail.Configured},
		Transfer: s.Transfer, Warnings: s.Warnings,
	}
	if out.Storage == nil {
		out.Storage = []services.StorageBackend{}
	}
	if out.Warnings == nil {
		out.Warnings = []services.StatusWarning{}
	}
	if !st.Running {
		return out
	}
	out.Server.StartedAt, out.Server.UptimeSeconds = &s.Server.StartedAt, &s.Server.UptimeSeconds
	out.Memory, out.LogFiles = &s.Memory, &s.LogFiles
	out.Mail.Sent, out.Mail.Failed = &s.Mail.Sent, &s.Mail.Failed
	out.Mail.LastFailureAt, out.Mail.LastFailureStep = s.Mail.LastFailureAt, s.Mail.LastFailureStep
	return out
}

// sizeText renders a size in bytes that the API gives as a signed number.
func sizeText(n int64) string {
	return formatBytes(uint64(max(n, 0)))
}

// totalsText renders transfer totals as one line.
func totalsText(t services.StatsTotals) string {
	return fmt.Sprintf("downloads %d (%s), uploads %d (%s), request uploads %d",
		t.Downloads, sizeText(t.BytesSent), t.Uploads, sizeText(t.BytesReceived), t.RequestUploads)
}

// warningText renders a warning of the status as its code with its values,
// such as "low_disk (free_bytes=1024)".
func warningText(w services.StatusWarning) string {
	if len(w.Params) == 0 {
		return w.Code
	}
	keys := make([]string, 0, len(w.Params))
	for k := range w.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		v := w.Params[k]
		switch x := v.(type) {
		case []string:
			v = strings.Join(x, ",")
		case []any:
			s := make([]string, len(x))
			for j, e := range x {
				s[j] = fmt.Sprint(e)
			}
			v = strings.Join(s, ",")
		}
		parts[i] = fmt.Sprintf("%s=%v", k, v)
	}
	return w.Code + " (" + strings.Join(parts, ", ") + ")"
}

// statusPairs returns the rows of stats show, the times in loc. The rows
// that only a running server knows read notRunningValue when it does not
// run.
func statusPairs(st serverStatus, loc *time.Location) [][2]string {
	s := st.SystemStatus
	when := func(t *i18n.UTCTime) string {
		if t == nil {
			return "-"
		}
		return i18n.FormatTableTime(t.Time(), loc)
	}
	rows := [][2]string{
		{"Collected at", when(&s.CollectedAt)},
		{"Version", fmt.Sprintf("%s (Go %s, SQLite %s, %s/%s)", s.Server.Version, s.Server.GoVersion,
			s.Server.SQLiteVersion, s.Server.OS, s.Server.Arch)},
	}
	if st.Running {
		rows = append(rows,
			[2]string{"Started at", when(&s.Server.StartedAt)},
			[2]string{"Uptime", formatUptime(s.Server.UptimeSeconds)},
			[2]string{"Memory", fmt.Sprintf("total %s, heap objects %s",
				formatBytes(s.Memory.TotalBytes), formatBytes(s.Memory.HeapObjectsBytes))})
	} else {
		rows = append(rows, [2]string{"Started at", notRunningValue}, [2]string{"Uptime", notRunningValue},
			[2]string{"Memory", notRunningValue})
	}
	rows = append(rows,
		[2]string{"Disk", fmt.Sprintf("free %s of %s (keeps %s free)", formatBytes(s.Disk.FreeBytes),
			formatBytes(s.Disk.TotalBytes), sizeText(s.Disk.MinFreeBytes))},
		[2]string{"Database", sizeText(s.Disk.DBBytes)})
	for _, b := range s.Storage {
		v := b.Kind + " " + b.Name
		if b.IsUploadTarget {
			v += ", upload target"
		}
		v += fmt.Sprintf(", %d blobs, %s", b.BlobCount, sizeText(b.StoredBytes))
		rows = append(rows, [2]string{"Storage " + idText(b.ID), v})
	}
	c := s.Counts
	rows = append(rows,
		[2]string{"Users", strconv.FormatInt(c.Users, 10)},
		[2]string{"Groups", strconv.FormatInt(c.Groups, 10)},
		[2]string{"Files", fmt.Sprintf("user %d, group %d, shared %d, received %d, %s in total",
			c.UserFiles, c.GroupFiles, c.SharedFiles, c.ReceivedFiles, sizeText(c.TotalFileBytes))},
		[2]string{"File requests", fmt.Sprintf("accepting %d, stopped %d", c.RequestsAccepting, c.RequestsStopped)},
		[2]string{"Unencrypted blobs", strconv.FormatInt(c.PlainBlobs, 10)},
		[2]string{"Blobs to delete", fmt.Sprintf("%d, failing %d", c.Garbage, c.GarbageFailing)})
	mail := "not configured"
	switch {
	case s.Mail.Configured && !st.Running:
		mail = "configured (counters: " + notRunningValue + ")"
	case s.Mail.Configured:
		mail = fmt.Sprintf("sent %d, failed %d", s.Mail.Sent, s.Mail.Failed)
		if s.Mail.LastFailureAt != nil {
			mail += ", last failure " + when(s.Mail.LastFailureAt)
			if s.Mail.LastFailureStep != nil {
				mail += " at " + *s.Mail.LastFailureStep
			}
		}
	}
	rows = append(rows, [2]string{"Mail", mail})
	logRow := func(name string, l services.StatusLogFile) [2]string {
		if !st.Running {
			return [2]string{"Log " + name, notRunningValue}
		}
		v := fmt.Sprintf("dropped %d", l.Dropped)
		if l.LastFailureAt != nil {
			v += ", last failure " + when(l.LastFailureAt)
		}
		return [2]string{"Log " + name, v}
	}
	l := s.LogFiles
	rows = append(rows, logRow("app", l.App), logRow("error", l.Error), logRow("auth", l.Auth),
		logRow("access", l.Access), logRow("audit", l.Audit))
	var last30 services.StatsTotals
	for _, b := range s.Transfer.Last30Days {
		last30.Downloads += b.Downloads
		last30.BytesSent += b.BytesSent
		last30.Uploads += b.Uploads
		last30.BytesReceived += b.BytesReceived
		last30.RequestUploads += b.RequestUploads
	}
	rows = append(rows,
		[2]string{"Transfers (all time)", totalsText(s.Transfer.AllTime)},
		[2]string{fmt.Sprintf("Transfers (last %d days)", services.StatusTransferDays), totalsText(last30)})
	for _, w := range s.Warnings {
		rows = append(rows, [2]string{"Warning", warningText(w)})
	}
	return rows
}

// StatsShowCmd shows the status of the server.
type StatsShowCmd struct{}

// Run prints the status of the server, the times in the time zone of the
// command. In the local mode the status is read from the data directory,
// and the uptime, the memory, the mail counters and the log files from the
// running server; without one they read "not running". -q prints the code
// of each warning on a line.
func (c *StatsShowCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	st, err := b.ServerStatus(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputQuiet {
		for _, w := range st.Warnings {
			env.Quiet(w.Code)
		}
		return nil
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(newStatusJSON(st), loc)
	}
	env.Pairs(statusPairs(st, loc))
	return nil
}

// StatsUsageCmd shows the transfer statistics of a period.
type StatsUsageCmd struct {
	From        string `required:"" placeholder:"DATE" help:"Start of the period, included: RFC 3339, YYYY-MM-DDTHH:MM or YYYY-MM-DD (from 00:00:00 of that day)"`
	To          string `required:"" placeholder:"DATE" help:"End of the period, at most 400 days after --from: RFC 3339 (not included), YYYY-MM-DDTHH:MM (to the end of that minute) or YYYY-MM-DD (to the end of that day)"`
	Granularity string `required:"" placeholder:"day|hour" enum:"day,hour" help:"Count by day or by hour, in the time zone of the command"`
}

// Help explains where the statistics come from.
func (c *StatsUsageCmd) Help() string {
	return "The statistics are saved every few minutes, so the latest minutes may be missing. " +
		"Days and hours without transfers are left out of the table."
}

// bucketText renders the start of a bucket in loc: the date for days and
// the date with the hour for hours.
func bucketText(t time.Time, loc *time.Location, hour bool) string {
	if hour {
		return i18n.FormatTableHour(t, loc)
	}
	return i18n.FormatTableDate(t, loc)
}

// totalsRow returns the columns of totals t after the first column first.
func totalsRow(first string, t services.StatsTotals) []string {
	return []string{first, strconv.FormatInt(t.Downloads, 10), sizeText(t.BytesSent),
		strconv.FormatInt(t.Uploads, 10), sizeText(t.BytesReceived), strconv.FormatInt(t.RequestUploads, 10)}
}

// Run prints a row for each day or hour with transfers, the total of the
// period and of all time, and the start of the records; -q prints the
// total of the period as <name>=<number> lines.
func (c *StatsUsageCmd) Run(env *Env) error {
	ctx := context.Background()
	b, err := env.Backend(nil)
	if err != nil {
		return err
	}
	loc, err := env.Location(ctx)
	if err != nil {
		return err
	}
	from, err := parsePeriodTime("--from", c.From, loc, 0, 0)
	if err != nil {
		return err
	}
	to, err := parsePeriodTime("--to", c.To, loc, time.Minute, 24*time.Hour)
	if err != nil {
		return err
	}
	if !to.After(from) {
		return argumentErrorf("--to must be after --from")
	}
	st, err := b.Stats(ctx, services.StatsQuery{From: &from, To: &to, Granularity: c.Granularity})
	if err != nil {
		return err
	}
	p := st.PeriodTotal
	env.Quiet("downloads=" + strconv.FormatInt(p.Downloads, 10))
	env.Quiet("bytes_sent=" + strconv.FormatInt(p.BytesSent, 10))
	env.Quiet("uploads=" + strconv.FormatInt(p.Uploads, 10))
	env.Quiet("bytes_received=" + strconv.FormatInt(p.BytesReceived, 10))
	env.Quiet("request_uploads=" + strconv.FormatInt(p.RequestUploads, 10))
	if env.Mode == modules.OutputJSON {
		return env.JSONAt(st, loc)
	}
	bucketLoc := loc
	if l, err := time.LoadLocation(st.Timezone); err == nil {
		bucketLoc = l
	}
	rows := [][]string{{"START", "DOWNLOADS", "BYTES SENT", "UPLOADS", "BYTES RECEIVED", "REQUEST UPLOADS"}}
	for _, bk := range st.Buckets {
		rows = append(rows, totalsRow(bucketText(bk.Start.Time(), bucketLoc, c.Granularity == services.StatsHour), bk.StatsTotals))
	}
	rows = append(rows, totalsRow("total", p), totalsRow("all time", st.AllTimeTotal))
	env.Table(rows)
	since := "no records"
	if st.CollectingSince != nil {
		since = i18n.FormatTableTime(st.CollectingSince.Time(), loc)
	}
	tz := st.Timezone
	if bucketLoc == time.Local {
		tz = "the OS time zone (" + i18n.FormatUTCOffset(time.Now(), time.Local) + ")"
	}
	env.Text("time zone: %s", tz)
	env.Text("records since: %s", since)
	return nil
}
