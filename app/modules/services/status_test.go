package services

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/settings"
)

// statusFixture runs the status page over the files fixture, at 13:46:40
// UTC on 10 March 2026, one hour after the start of the server.
type statusFixture struct {
	*filesFixture
	page *StatusPage
}

func newStatusFixture(t *testing.T) *statusFixture {
	t.Helper()
	f := newFilesFixture(t)
	f.clock.t = time.Date(2026, 3, 10, 13, 46, 40, 0, time.UTC)
	p := NewStatusPage(f.users, NewStorage(f.files), f.dir, "http://files.example.org", f.clock.t.Add(-time.Hour))
	p.now = f.clock.now
	return &statusFixture{filesFixture: f, page: p}
}

// addUsage adds downloads and bytes sent to the bucket that starts at
// start.
func (f *statusFixture) addUsage(t *testing.T, start time.Time, downloads, bytes int64) {
	t.Helper()
	if err := models.AddUsageStat(context.Background(), f.db, models.UsageStat{
		BucketStart: start.Unix(), Downloads: downloads, BytesSent: bytes,
	}); err != nil {
		t.Fatal(err)
	}
}

// utc returns the time of the date and the time of day in UTC.
func utc(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
}

func TestCollectStatus(t *testing.T) {
	f := newStatusFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.UploadMinFreeBytes, "0")
	admin := f.session(t, f.admin)
	f.upload(t, admin, "a.txt", "hello", UploadOptions{})
	f.addUsage(t, utc(3, 10, 13, 30), 2, 200)
	f.addUsage(t, utc(3, 8, 10, 0), 1, 100)
	f.addUsage(t, utc(1, 1, 0, 0), 5, 500)
	f.page.Mail = func() MailCounters {
		return MailCounters{Sent: 3, Failed: 1, LastFailureAt: f.clock.t, LastFailureStep: "auth"}
	}
	f.page.RestartPending = func() []string { return []string{settings.ServerPort} }

	s, err := f.page.Collect(ctx, admin)
	if err != nil {
		t.Fatalf("Collect = %v", err)
	}
	if s.Server.Version != modules.AppVersion || s.Server.UptimeSeconds != 3600 || s.Server.SQLiteVersion == "" ||
		s.CollectedAt.Time() != f.clock.t {
		t.Errorf("server = %+v at %v", s.Server, s.CollectedAt)
	}
	if s.Memory.TotalBytes == 0 || s.Disk.TotalBytes == 0 || s.Disk.DBBytes == 0 || s.Disk.MinFreeBytes != 0 {
		t.Errorf("memory %+v disk %+v", s.Memory, s.Disk)
	}
	if len(s.Storage) == 0 {
		t.Error("no storage backend")
	}
	if s.Counts.Users != 1 || s.Counts.UserFiles != 1 || s.Counts.TotalFileBytes != 5 || s.Counts.ReceivedFiles != 0 {
		t.Errorf("counts = %+v", s.Counts)
	}
	if s.Mail.Configured || s.Mail.Sent != 3 || s.Mail.Failed != 1 || s.Mail.LastFailureStep == nil ||
		*s.Mail.LastFailureStep != "auth" || s.Mail.LastFailureAt == nil || s.Mail.LastFailureAt.Time() != f.clock.t {
		t.Errorf("mail = %+v", s.Mail)
	}
	days := s.Transfer.Last30Days
	if len(days) != StatusTransferDays || days[0].Start.Time() != utc(2, 9, 0, 0) || days[29].Start.Time() != utc(3, 10, 0, 0) ||
		days[29].Downloads != 2 || days[27].BytesSent != 100 || days[28].Downloads != 0 {
		t.Errorf("last 30 days = %+v", days)
	}
	if s.Transfer.AllTime.Downloads != 8 || s.Transfer.AllTime.BytesSent != 800 {
		t.Errorf("all time = %+v", s.Transfer.AllTime)
	}
	var codes []string
	for _, w := range s.Warnings {
		codes = append(codes, w.Code)
	}
	if !slices.Equal(codes, []string{WarningRestartPending, WarningPublicURLNotHTTPS}) ||
		!reflect.DeepEqual(s.Warnings[0].Params, map[string]any{"keys": []string{settings.ServerPort}}) {
		t.Errorf("warnings = %+v", s.Warnings)
	}

	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.page.Collect(ctx, user); errCode(err) != CodeForbidden {
		t.Errorf("Collect by a user = %v", err)
	}
}

func TestStatusWarnings(t *testing.T) {
	p := &StatusPage{publicURL: "https://files.example.org"}
	snap := settings.Defaults()
	s := &SystemStatus{
		Disk:   StatusDisk{FreeBytes: 109, MinFreeBytes: 100},
		Counts: StatusCounts{PlainBlobs: 2, GarbageFailing: 1},
	}
	got := p.statusWarnings(snap, s, 4, 0)
	want := []StatusWarning{
		{Code: WarningLowDisk, Params: map[string]any{"free_bytes": uint64(109), "min_free_bytes": int64(100)}},
		{Code: WarningPlainBlobs, Params: map[string]any{"count": int64(2)}},
		{Code: WarningGarbageFailing, Params: map[string]any{"count": int64(1)}},
		{Code: WarningRequestsStoppedByPolicy, Params: map[string]any{"count": int64(4)}},
		{Code: WarningNoActiveAdmin, Params: map[string]any{"command": modules.CreateAdminCommand}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("warnings =\n%+v\nwant\n%+v", got, want)
	}
	s.Disk.FreeBytes = 110
	if got := p.statusWarnings(snap, s, 0, 1); len(got) != 2 || got[0].Code != WarningPlainBlobs {
		t.Errorf("at the margin = %+v", got)
	}
}

func TestStats(t *testing.T) {
	f := newStatusFixture(t)
	ctx := context.Background()
	f.addUsage(t, utc(3, 10, 13, 30), 2, 200)
	f.addUsage(t, utc(3, 10, 13, 45), 1, 50)
	f.addUsage(t, utc(3, 8, 10, 0), 1, 100)
	f.addUsage(t, utc(1, 1, 0, 0), 5, 500)
	admin := f.session(t, f.admin)
	from, to := utc(3, 8, 0, 0), utc(3, 11, 0, 0)

	starts := func(s Stats) []time.Time {
		var out []time.Time
		for _, b := range s.Buckets {
			out = append(out, b.Start.Time())
		}
		return out
	}
	day, err := f.page.Stats(ctx, admin, StatsQuery{From: &from, To: &to, Granularity: StatsDay})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(starts(day), []time.Time{utc(3, 8, 0, 0), utc(3, 10, 0, 0)}) || day.Buckets[1].Downloads != 3 ||
		day.PeriodTotal.BytesSent != 350 || day.AllTimeTotal.Downloads != 9 || day.Timezone != "UTC" ||
		day.CollectingSince.Time() != utc(1, 1, 0, 0) {
		t.Errorf("days = %+v", day)
	}
	hour, err := f.page.Stats(ctx, admin, StatsQuery{From: &from, To: &to, Granularity: StatsHour})
	if err != nil || !slices.Equal(starts(hour), []time.Time{utc(3, 8, 10, 0), utc(3, 10, 13, 0)}) || hour.Buckets[1].BytesSent != 250 {
		t.Errorf("hours = %+v %v", hour, err)
	}
	later := to.Add(time.Hour)
	empty, err := f.page.Stats(ctx, admin, StatsQuery{From: &to, To: &later, Granularity: StatsDay})
	if err != nil || empty.Buckets == nil || len(empty.Buckets) != 0 || empty.PeriodTotal != (StatsTotals{}) {
		t.Errorf("empty period = %+v %v", empty, err)
	}

	// The days are those of the time zone of the actor.
	if _, err := f.db.Exec(`UPDATE users SET timezone = 'Asia/Tokyo' WHERE id = ?`, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	tokyo, err := f.page.Stats(ctx, f.session(t, f.admin), StatsQuery{From: &from, To: &to, Granularity: StatsDay})
	if err != nil || tokyo.Timezone != "Asia/Tokyo" || !slices.Equal(starts(tokyo), []time.Time{utc(3, 7, 15, 0), utc(3, 9, 15, 0)}) {
		t.Errorf("Tokyo = %+v %v", tokyo, err)
	}

	long := from.AddDate(0, 0, MaxStatsDays+1)
	for _, c := range []struct {
		q    StatsQuery
		want []string
	}{
		{StatsQuery{}, []string{"from:required", "to:required", "granularity:required"}},
		{StatsQuery{From: &from, To: &from, Granularity: "week"}, []string{"to:out_of_range", "granularity:invalid_format"}},
		{StatsQuery{From: &from, To: &long, Granularity: StatsDay}, []string{"to:out_of_range"}},
	} {
		if _, err := f.page.Stats(ctx, admin, c.q); !reflect.DeepEqual(fieldRules(err), c.want) {
			t.Errorf("Stats(%+v) = %v, want %v", c.q, err, c.want)
		}
	}
	user := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	if _, err := f.page.Stats(ctx, user, StatsQuery{From: &from, To: &to, Granularity: StatsDay}); errCode(err) != CodeForbidden {
		t.Errorf("Stats by a user = %v", err)
	}
}
