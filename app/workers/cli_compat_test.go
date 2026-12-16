package workers

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// TestCLICompatLocal checks compat status, enable, disable and links in the
// local mode.
func TestCLICompatLocal(t *testing.T) {
	f := newCompatFixture(t, "https://files.example.org")
	ctx := context.Background()
	r := localRunner(t, f.apiFixture)

	if got := r.must(modules.OutputQuiet, "compat", "status"); got != "disabled\n" {
		t.Errorf("compat status -q = %q", got)
	}
	out := r.must(modules.OutputText, "compat", "status")
	for _, want := range []string{"Forwarding of imported links: disabled.", "2 download links and 1 hotlinks; 0 of them"} {
		if !strings.Contains(out, want) {
			t.Errorf("compat status printed %q, without %q", out, want)
		}
	}
	if got := r.must(modules.OutputQuiet, "compat", "enable"); got != "enabled\n" {
		t.Errorf("compat enable -q = %q", got)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	forwards(t, "after compat enable", f.fresh(http.MethodGet, "/d/Doc"), f.base+"/s/"+f.share)
	var status services.CompatStatus
	r.mustJSON(&status, "compat", "enable")
	if !status.Enabled || status.Links == nil || *status.Links != (services.CompatLinkCounts{Download: 2, Hotlink: 1}) {
		t.Errorf("compat enable --json = %+v", status)
	}

	// The links, with "-" for a link whose file is gone.
	if err := models.ClearLegacyLinks(ctx, f.c.db, f.pic, models.LegacyLinkHotlink); err != nil {
		t.Fatal(err)
	}
	table := r.must(modules.OutputText, "compat", "links", "--show-ids")
	lines := strings.Split(strings.TrimSpace(table), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "KIND") || !strings.Contains(lines[1], "Doc") ||
		!strings.Contains(lines[1], strconv.FormatInt(f.doc, 10)) || !strings.Contains(lines[3], "hotlink") ||
		!strings.Contains(lines[3], " - ") {
		t.Errorf("compat links --show-ids printed %q", table)
	}
	if got := r.must(modules.OutputQuiet, "compat", "links", "--kind", "download", "--show-ids"); got != "Doc\nPic\n" {
		t.Errorf("compat links --kind download --show-ids -q = %q", got)
	}
	var links services.CompatLinks
	r.mustJSON(&links, "compat", "links", "--kind", "hotlink", "--show-ids")
	if len(links.Items) != 1 || links.Items[0].LegacyID != "Pic" || links.Items[0].FileID != nil {
		t.Errorf("compat links --kind hotlink --show-ids --json = %+v", links)
	}

	// Without --show-ids every output shortens the IDs, since an imported
	// URL opens its file with its ID alone.
	if table := r.must(modules.OutputText, "compat", "links"); strings.Contains(table, "Doc") ||
		!strings.Contains(table, "D\u2026") || !strings.Contains(table, "P\u2026") {
		t.Errorf("compat links printed %q", table)
	}
	if got := r.must(modules.OutputQuiet, "compat", "links", "--kind", "download"); got != "D\u2026\nP\u2026\n" {
		t.Errorf("compat links --kind download -q = %q", got)
	}
	r.mustJSON(&links, "compat", "links", "--kind", "hotlink")
	if len(links.Items) != 1 || links.Items[0].LegacyID != "P\u2026" {
		t.Errorf("compat links --kind hotlink --json = %+v", links)
	}

	if got := r.must(modules.OutputQuiet, "compat", "disable"); got != "disabled\n" {
		t.Errorf("compat disable -q = %q", got)
	}
	if err := f.c.settings.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, "after compat disable", f.fresh(http.MethodGet, "/d/Doc"), 404, "Not Found\n")
	if _, err := f.c.db.Exec(`DELETE FROM legacy_links`); err != nil {
		t.Fatal(err)
	}
	if out := r.must(modules.OutputText, "compat", "links"); !strings.Contains(out, "No imported links.") {
		t.Errorf("compat links without links printed %q", out)
	}
}

// TestCLICompatRemote checks compat status, enable and disable in the
// remote mode, which read and save compat.enabled through GET and PATCH
// /settings, against a recorded answer and against the server, and that
// compat links is of the local mode only.
func TestCLICompatRemote(t *testing.T) {
	f := newAPIFixture(t)
	rt := newRecordingTransport(f)
	r := remoteRunner(t, rt, f.addKey(t, f.admin, models.AllScopes...))
	pw := writeSecret(t, apiPassword)
	enabled := false
	var patches []map[string]any
	rt.intercept = func(req *http.Request) *http.Response {
		if req.URL.Path != "/api/v1/settings" {
			return nil
		}
		if req.Method == http.MethodPatch {
			var body map[string]any
			raw, _ := io.ReadAll(req.Body)
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("PATCH /settings body %q: %v", raw, err)
			}
			patches = append(patches, body)
			if v, ok := body["compat.enabled"].(bool); ok {
				enabled = v
			}
		}
		answer := `{"revision":3,"values":{"site.name":"SecureHands","compat.enabled":` + strconv.FormatBool(enabled) + `}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(answer)), ContentLength: int64(len(answer)), Request: req}
	}

	if out := r.must(modules.OutputText, "compat", "status"); strings.TrimSpace(out) != "Forwarding of imported links: disabled." {
		t.Errorf("compat status printed %q", out)
	}
	if _, err := r.run(modules.OutputText, "compat", "enable"); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "--reauth-password-file") {
		t.Errorf("compat enable without the re-authentication = %v", err)
	}
	if got := r.must(modules.OutputQuiet, "compat", "enable", "--reauth-password-file", pw); got != "enabled\n" {
		t.Errorf("compat enable -q = %q", got)
	}
	var status services.CompatStatus
	r.mustJSON(&status, "compat", "disable", "--reauth-password-file", pw)
	if status.Enabled || status.Links != nil {
		t.Errorf("compat disable --json = %+v", status)
	}
	if len(patches) != 2 {
		t.Fatalf("PATCH /settings bodies %v", patches)
	}
	for i, want := range []bool{true, false} {
		reauth, _ := patches[i]["reauth"].(map[string]any)
		if len(patches[i]) != 2 || patches[i]["compat.enabled"] != want || reauth["password"] != apiPassword {
			t.Errorf("PATCH /settings body %v", patches[i])
		}
	}

	// An answer without compat.enabled is an error.
	rt.intercept = func(req *http.Request) *http.Response {
		if req.URL.Path != "/api/v1/settings" {
			return nil
		}
		answer := `{"revision":3,"values":{}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(answer)), ContentLength: int64(len(answer)), Request: req}
	}
	if _, err := r.run(modules.OutputText, "compat", "status"); err == nil || !strings.Contains(err.Error(), "compat.enabled") {
		t.Errorf("compat status without the setting = %v", err)
	}
	// Against the server: the setting is saved and audited as compat.enable.
	rt.intercept = nil
	if got := r.must(modules.OutputQuiet, "compat", "status"); got != "disabled\n" {
		t.Errorf("compat status -q against the server = %q", got)
	}
	if got := r.must(modules.OutputQuiet, "compat", "enable", "--reauth-password-file", pw); got != "enabled\n" {
		t.Errorf("compat enable -q against the server = %q", got)
	}
	rows, err := models.ListAuditLogs(context.Background(), f.c.db, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0].Action != services.ActionCompatEnable || rows[0].ActorType != models.ActorAPIKey {
		t.Errorf("audit rows after compat enable %+v", rows)
	}
	if _, err := r.run(modules.OutputText, "compat", "links"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("compat links in the remote mode = %v", err)
	}
	if _, err := r.run(modules.OutputText, "storage", "move", "--dry-run"); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("storage move in the remote mode = %v", err)
	}
}

// TestCLIStorageMove checks storage move in the local mode: the argument
// errors, the stop for the free space of the data directory, the dry run,
// the move to the upload target and back, and that the files stay readable.
func TestCLIStorageMove(t *testing.T) {
	f := newAPIFixture(t)
	r := localRunner(t, f)
	dir := t.TempDir()
	plain := writeScenarioFile(t, dir, "plain.txt", []byte("moved between the storages\n"))
	var ids []string
	for range 2 {
		var up []cliFile
		r.mustJSON(&up, "file", "upload", plain, "--owner", f.admin.Email, "--expires-in", "1d", "--unlimited")
		ids = append(ids, strconv.FormatInt(up[0].ID, 10))
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--to", "x"}, `invalid --to "x"`},
		{[]string{"--from", "0"}, `invalid --from "0"`},
		{[]string{"--to", "99"}, "invalid --to: no storage has this ID"},
		{[]string{"--from", "1"}, "invalid --from: no storage has this ID, or it is the storage moved to"},
		{[]string{"--to", "1", "--from", "99"}, "invalid --from"},
	} {
		_, err := r.run(modules.OutputText, append([]string{"storage", "move"}, c.args...)...)
		if modules.ExitCodeOf(err) != modules.ExitArgument || !strings.Contains(err.Error(), c.want) {
			t.Errorf("storage move %q = %v, want %q", c.args, err, c.want)
		}
	}
	if got := r.must(modules.OutputQuiet, "storage", "move"); got != "0\n" {
		t.Errorf("storage move with every file in place -q = %q", got)
	}

	// An open local upload that expects more bytes than any disk has leaves
	// no room for the temporary copies: the run stops before writing.
	open, err := f.c.files.CreateUpload(context.Background(), services.LocalActor(), services.UploadCreate{
		Name: services.Value("open.bin"), Size: services.Value[int64](1), Shared: services.Value(true),
		FileLimits: services.FileLimits{ExpiresIn: services.Value[int64](3600), UnlimitedDownloads: services.Value(true)}})
	if err != nil {
		t.Fatal(err)
	}
	setDeclared := func(size int64) {
		t.Helper()
		if _, err := f.c.db.Exec(`UPDATE upload_sessions SET declared_size = ? WHERE public_id = ?`, size, open.ID); err != nil {
			t.Fatal(err)
		}
	}
	setDeclared(1 << 60)
	s3ID := r.quietID(append([]string{"storage", "set"}, cliS3(t, "move")...)...)
	if _, err := r.run(modules.OutputText, "storage", "move"); modules.ExitCodeOf(err) != modules.ExitFileIO ||
		!strings.Contains(err.Error(), "stopped after moving 0 files: not enough free space in the data directory") ||
		!strings.Contains(err.Error(), "run storage move again to continue") {
		t.Errorf("storage move without free space = %v", err)
	}
	setDeclared(1)
	if got := r.must(modules.OutputQuiet, "storage", "move", "--dry-run"); got != "2\n" {
		t.Errorf("storage move --dry-run -q = %q", got)
	}
	if out := r.must(modules.OutputText, "storage", "move", "--dry-run"); !strings.Contains(out, "2 files") ||
		!strings.Contains(out, "would move to the storage "+s3ID) {
		t.Errorf("storage move --dry-run printed %q", out)
	}
	var result services.StorageMoveResult
	r.mustJSON(&result, "storage", "move")
	if strconv.FormatInt(result.To, 10) != s3ID || result.Blobs != 2 || result.Failed != 0 || result.Bytes == 0 {
		t.Errorf("storage move = %+v", result)
	}
	for _, id := range ids {
		var stored string
		if err := f.c.db.QueryRow(`SELECT b.storage_backend_id FROM files f JOIN blobs b ON b.id = f.blob_id WHERE f.id = ?`,
			id).Scan(&stored); err != nil || stored != s3ID {
			t.Errorf("file %s is in the storage %s, %v", id, stored, err)
		}
		r.must(modules.OutputText, "file", "download", id, "-o", dir+"/out-"+id+".txt")
	}

	// Moving back to the local storage.
	r.quietID("storage", "set", "--storage", "local")
	if out := r.must(modules.OutputText, "storage", "move", "--from", s3ID); !strings.Contains(out, "Moved 2 files") ||
		!strings.Contains(out, "2 of 2 files") {
		t.Errorf("storage move --from printed %q", out)
	}
	if got := r.must(modules.OutputQuiet, "storage", "move", "--to", "1", "--dry-run"); got != "0\n" {
		t.Errorf("storage move --dry-run after the move back -q = %q", got)
	}
}
