package cli

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"secure_hands/app/modules/control"
	"secure_hands/app/modules/i18n"
	"secure_hands/app/modules/services"
)

// testStatus returns a status with a dropped line in the audit log and a
// mail failure.
func testStatus(running bool) serverStatus {
	at := i18n.NewUTCTime(time.Date(2026, 12, 1, 3, 4, 5, 0, time.UTC))
	step := "connect"
	s := services.SystemStatus{
		CollectedAt: at,
		Server:      services.StatusServer{Version: "1.0.0", GoVersion: "go1.26", SQLiteVersion: "3.50", OS: "linux", Arch: "amd64", StartedAt: at, UptimeSeconds: 3725},
		Memory:      services.StatusMemory{TotalBytes: 2 << 20, HeapObjectsBytes: 1 << 20},
		Disk:        services.StatusDisk{FreeBytes: 10 << 30, TotalBytes: 20 << 30, DBBytes: 4096, MinFreeBytes: 1 << 30},
		Storage:     []services.StorageBackend{{ID: 1, Kind: "local", Name: "Disk", IsUploadTarget: true, BlobCount: 3, StoredBytes: 2048}},
		Mail:        services.StatusMail{Configured: true, Sent: 4, Failed: 1, LastFailureAt: &at, LastFailureStep: &step},
		LogFiles:    services.StatusLogFiles{Audit: services.StatusLogFile{Dropped: 2, LastFailureAt: &at}},
		Transfer: services.StatusTransfer{AllTime: services.StatsTotals{Downloads: 9, BytesSent: 1024},
			Last30Days: []services.StatsBucket{{StatsTotals: services.StatsTotals{Downloads: 1}}, {StatsTotals: services.StatsTotals{Downloads: 2, Uploads: 1}}}},
		Warnings: []services.StatusWarning{{Code: services.WarningLogWriteFailed, Params: map[string]any{"kinds": []string{"audit"}}}},
	}
	return serverStatus{SystemStatus: s, Running: running}
}

func TestStatusPairs(t *testing.T) {
	text := func(rows [][2]string) map[string]string {
		m := map[string]string{}
		for _, r := range rows {
			m[r[0]] = r[1]
		}
		return m
	}
	got := text(statusPairs(testStatus(true), time.UTC))
	for k, want := range map[string]string{
		"Uptime":                   "1h 2m 5s",
		"Memory":                   "total 2.0 MiB, heap objects 1.0 MiB",
		"Storage 1":                "local Disk, upload target, 3 blobs, 2.0 KiB",
		"Mail":                     "sent 4, failed 1, last failure 2026-12-01 03:04:05 +00:00 at connect",
		"Log audit":                "dropped 2, last failure 2026-12-01 03:04:05 +00:00",
		"Log app":                  "dropped 0",
		"Transfers (last 30 days)": "downloads 3 (0 B), uploads 1 (0 B), request uploads 0",
		"Warning":                  "log_write_failed (kinds=audit)",
	} {
		if got[k] != want {
			t.Errorf("running: %s = %q, want %q", k, got[k], want)
		}
	}
	got = text(statusPairs(testStatus(false), time.UTC))
	for _, k := range []string{"Started at", "Uptime", "Memory", "Log app", "Log audit"} {
		if got[k] != notRunningValue {
			t.Errorf("not running: %s = %q", k, got[k])
		}
	}
	if got["Mail"] != "configured (counters: not running)" {
		t.Errorf("not running: Mail = %q", got["Mail"])
	}
}

func TestStatusJSON(t *testing.T) {
	raw, err := json.Marshal(newStatusJSON(testStatus(false)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"running":false`, `"memory":null`, `"log_files":null`, `"uptime_seconds":null`, `"started_at":null`,
		`"sent":null`, `"configured":true`, `"version":"1.0.0"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("not running: %s lacks %s", raw, want)
		}
	}
	raw, err = json.Marshal(newStatusJSON(testStatus(true)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"running":true`, `"audit":{"dropped":2`, `"uptime_seconds":3725`, `"sent":4`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("running: %s lacks %s", raw, want)
		}
	}
}

func TestServiceStatusDroppedLines(t *testing.T) {
	at := i18n.NewUTCTime(time.Date(2026, 12, 1, 3, 4, 5, 0, time.UTC))
	st := &control.Status{StartedAt: at, LogFiles: control.LogFilesStatus{Access: control.LogFileStatus{Dropped: 7, LastFailureAt: &at}}}
	var access string
	for _, row := range statusRows(st) {
		if row[0] == "log access" {
			access = row[1]
		}
	}
	if !strings.HasPrefix(access, "dropped 7, last failure ") {
		t.Errorf("log access row = %q", access)
	}
	if got := localStatus(st)["log_files"].(map[string]any)["access"].(map[string]any)["dropped"]; got != int64(7) {
		t.Errorf("log_files.access.dropped = %v", got)
	}
}

func TestBucketText(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	if got := bucketText(at, tokyo, false); got != "2026-12-02" {
		t.Errorf("day = %q", got)
	}
	if got := bucketText(at, tokyo, true); got != "2026-12-02 00:00" {
		t.Errorf("hour = %q", got)
	}
}
