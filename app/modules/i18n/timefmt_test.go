package i18n

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"testing"
	"time"
)

func TestFormatTimes(t *testing.T) {
	ts := time.Date(2026, 12, 15, 1, 2, 3, 900_000_000, time.UTC)
	tokyo := time.FixedZone("JST", 9*3600)
	if got, want := FormatTableTime(ts, tokyo), "2026-12-15 10:02:03 +09:00"; got != want {
		t.Errorf("FormatTableTime = %q, want %q", got, want)
	}
	if got, want := FormatTableTime(ts, time.UTC), "2026-12-15 01:02:03 +00:00"; got != want {
		t.Errorf("FormatTableTime UTC = %q, want %q", got, want)
	}
	if got, want := FormatRFC3339(ts, tokyo), "2026-12-15T10:02:03+09:00"; got != want {
		t.Errorf("FormatRFC3339 = %q, want %q", got, want)
	}
	if got, want := FormatRFC3339(ts, time.UTC), "2026-12-15T01:02:03+00:00"; got != want {
		t.Errorf("FormatRFC3339 UTC = %q, want %q", got, want)
	}
	if got, want := FileStampUTC(ts.In(tokyo)), "20261215T010203Z"; got != want {
		t.Errorf("FileStampUTC = %q, want %q", got, want)
	}
	if got, want := MailTime(ts, tokyo), "2026-12-15 10:02 (UTC+09:00)"; got != want {
		t.Errorf("MailTime = %q, want %q", got, want)
	}
	if got, want := MailTime(ts, time.UTC), "2026-12-15 01:02 (UTC+00:00)"; got != want {
		t.Errorf("MailTime UTC = %q, want %q", got, want)
	}
	if got, want := MailTime(ts, time.FixedZone("", -(3*3600+1800))), "2026-12-14 21:32 (UTC-03:30)"; got != want {
		t.Errorf("MailTime negative offset = %q, want %q", got, want)
	}
	if got, want := MailDateHeader(ts.In(tokyo)), "Tue, 15 Dec 2026 01:02:03 +0000"; got != want {
		t.Errorf("MailDateHeader = %q, want %q", got, want)
	}
	if got, want := FormatTableDate(ts.Add(15*time.Hour), tokyo), "2026-12-16"; got != want {
		t.Errorf("FormatTableDate = %q, want %q", got, want)
	}
	if got, want := FormatTableHour(ts, tokyo), "2026-12-15 10:00"; got != want {
		t.Errorf("FormatTableHour = %q, want %q", got, want)
	}
	if got, want := FormatUTCOffset(ts, tokyo), "UTC+09:00"; got != want {
		t.Errorf("FormatUTCOffset = %q, want %q", got, want)
	}
	if got, want := FormatUTCOffset(ts, time.UTC), "UTC+00:00"; got != want {
		t.Errorf("FormatUTCOffset UTC = %q, want %q", got, want)
	}
}

// utcDoc holds the three shapes a UTCTime takes in a JSON document.
type utcDoc struct {
	At       UTCTime  `json:"at"`
	Optional *UTCTime `json:"optional"`
	Missing  *UTCTime `json:"missing"`
}

func TestUTCTimeJSON(t *testing.T) {
	local := time.Date(2026, 12, 15, 9, 30, 45, 999_000_000, time.FixedZone("JST", 9*3600))
	doc := utcDoc{At: NewUTCTime(local), Optional: OptionalUTCTime(local)}
	const want = `{"at":"2026-12-15T00:30:45Z","optional":"2026-12-15T00:30:45Z","missing":null}`
	// Both the v2 API and the v1 API (built on v2) use the same methods.
	for name, marshal := range map[string]func(any) ([]byte, error){
		"v2": func(v any) ([]byte, error) { return jsonv2.Marshal(v) },
		"v1": json.Marshal,
	} {
		b, err := marshal(doc)
		if err != nil || string(b) != want {
			t.Errorf("%s marshal = %s %v, want %s", name, b, err, want)
		}
	}
	if OptionalUTCTime(time.Time{}) != nil {
		t.Error("OptionalUTCTime of the zero time is not nil")
	}
	if got := NewUTCTime(local).Time(); !got.Equal(local.Truncate(time.Second)) || got.Location() != time.UTC {
		t.Errorf("Time() = %v", got)
	}

	var got utcDoc
	in := `{"at":"2026-12-15T09:30:45.5+09:00","optional":"2026-12-15T00:30:45Z","missing":null}`
	if err := jsonv2.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	wantAt := time.Date(2026, 12, 15, 0, 30, 45, 500_000_000, time.UTC)
	if got.At.Time() != wantAt || got.Optional == nil || got.Optional.Time() != wantAt.Truncate(time.Second) || got.Missing != nil {
		t.Errorf("unmarshal = %+v", got)
	}
	for _, bad := range []string{
		`{"at":"2026-12-15T09:30:45"}`, // no offset
		`{"at":"2026-12-15"}`,
		`{"at":1765758645}`,
		`{"at":"yesterday"}`,
	} {
		var d utcDoc
		if err := jsonv2.Unmarshal([]byte(bad), &d); err == nil {
			t.Errorf("unmarshal %s: no error", bad)
		}
		if err := json.Unmarshal([]byte(bad), &d); err == nil {
			t.Errorf("v1 unmarshal %s: no error", bad)
		}
	}
}
