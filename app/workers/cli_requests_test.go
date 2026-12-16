package workers

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
	"secure_hands/app/modules/services"
)

// cliRequest is the part of a link of the CLI output that the scenario
// reads.
type cliRequest struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	OwnerKind   string `json:"owner_kind"`
	HasPassword bool   `json:"has_password"`
	MaxFiles    *int64 `json:"max_files"`
}

// cliMyFile is the part of a file sent to a link of the CLI output that the
// scenario reads.
type cliMyFile struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Comment   string  `json:"comment"`
	DeletedAt *string `json:"deleted_at"`
}

// zipEntries returns the names of the entries of the ZIP archive at path.
func zipEntries(t *testing.T, path string) []string {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	slices.Sort(names)
	return names
}

// cliRequestScenario runs the request commands, the uploads to a link and
// the commands of the person who sent files, and the deletion of a user
// and a group that own links; reauth are the re-authentication arguments
// of the mode.
func cliRequestScenario(t *testing.T, f *apiFixture, r *cliRunner, reauth ...string) {
	mode := "local"
	var owner, receiver []string
	if r.remote {
		mode = "remote"
	} else {
		owner = []string{"--owner", f.admin.Email}
		receiver = []string{"--to-user", f.admin.Email}
	}
	with := func(args ...string) []string { return append(args, owner...) }
	withReauth := func(args ...string) []string { return append(args, reauth...) }
	expectExit := func(code int, args ...string) {
		t.Helper()
		if got := r.exitCode(args...); got != code {
			t.Errorf("%s: %q = exit %d, want %d", mode, args, got, code)
		}
	}
	dir := t.TempDir()
	member := f.addUser(t, mode+"-member@example.test", models.RoleUser)
	group := mode + " receivers"
	gid := r.quietID(withReauth("group", "create", group)...)

	// A link with an access password, limits and members.
	pw := writeSecret(t, "link pass 1")
	var a cliRequest
	r.mustJSON(&a, with("request", "create", mode+" invoices", "--note", "PDF only", "--expires-in", "7d", "--max-files", "5",
		"--max-file-size", "1MiB", "--password-file", pw, "--member", "user@example.test", "--member-group", group)...)
	if a.ID == 0 || !strings.HasPrefix(a.URL, "https://files.example.org/r/") || !a.HasPassword || a.OwnerKind != "user" {
		t.Fatalf("%s: request create = %+v", mode, a)
	}
	aID := strconv.FormatInt(a.ID, 10)
	expectExit(modules.ExitArgument, with("request", "create", "x", "--max-files", "3", "--unlimited-files")...)
	expectExit(modules.ExitArgument, with("request", "create", "x", "--expires-in", "1d", "--no-expiry")...)
	expectExit(modules.ExitArgument, "request", "edit", aID)
	expectExit(modules.ExitArgument, "request", "set-owner", aID)
	expectExit(modules.ExitArgument, "request", "set-owner", aID, f.admin.Email, "--owner-group", group)
	if r.remote {
		expectExit(modules.ExitArgument, "request", "create", "x", "--owner", f.admin.Email)
		expectExit(modules.ExitArgument, "request", "reissue-links", "--all", "-y")
		expectExit(modules.ExitArgument, "request", "delete", aID, "--received", "move", "--to-user", f.admin.Email, "-y")
	} else {
		expectExit(modules.ExitArgument, "request", "create", "x")
		expectExit(modules.ExitArgument, "request", "create", "x", "--e2e", "--owner", f.admin.Email)
		expectExit(modules.ExitArgument, "request", "list", "--scope", "mine")
		expectExit(modules.ExitArgument, "request", "delete", aID, "--received", "move", "-y")
	}

	// Lists, details and changes.
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "list", "--sort", "title", "--order", "asc")); !slices.Contains(got, aID) {
		t.Errorf("%s: request list = %q", mode, got)
	}
	if out := r.must(modules.OutputText, "request", "list"); !strings.Contains(out, mode+" invoices") || !strings.Contains(out, "RECEIVED") {
		t.Errorf("%s: request list printed %q", mode, out)
	}
	r.must(modules.OutputText, "request", "show", aID)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "request", "url", aID)); got != a.URL {
		t.Errorf("%s: request url = %q, want %q", mode, got, a.URL)
	}
	var edited cliRequest
	r.mustJSON(&edited, "request", "edit", aID, "--title", mode+" invoices 2026", "--max-files", "4", "--note", "")
	if edited.Title != mode+" invoices 2026" || edited.MaxFiles == nil || *edited.MaxFiles != 4 {
		t.Errorf("%s: request edit = %+v", mode, edited)
	}

	// Members.
	userRef := "user:" + strconv.FormatInt(f.user.ID, 10)
	memberRef := "user:" + strconv.FormatInt(member.ID, 10)
	groupRef := "group:" + gid
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "members", aID)); !slices.Contains(got, userRef) || !slices.Contains(got, groupRef) {
		t.Errorf("%s: request members = %q", mode, got)
	}
	r.must(modules.OutputText, "request", "members", aID)
	r.must(modules.OutputText, "request", "members", aID, "--add", member.Email, "--remove", "user@example.test", "--remove-group", group)
	r.must(modules.OutputText, "request", "members", aID, "--add-group", gid, "--remove", strconv.FormatInt(member.ID, 10))
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "members", aID)); !slices.Equal(got, []string{groupRef}) {
		t.Errorf("%s: request members after the changes = %q, want %s (not %s or %s)", mode, got, groupRef, userRef, memberRef)
	}

	// Uploads to the link, as anyone who knows its URL.
	alpha := writeScenarioFile(t, dir, "alpha.txt", []byte("alpha for the link\n"))
	beta := writeScenarioFile(t, dir, "beta.txt", []byte("beta for the link\n"))
	tokenFile := filepath.Join(dir, "uploader.json")
	expectExit(modules.ExitArgument, "file", "upload", alpha, "--to-request", a.URL, "--uploader-token-file", tokenFile)
	expectExit(modules.ExitArgument, "file", "upload", alpha, "--to-request", a.URL, "--request-password-file", pw, "--expires-in", "1d")
	expectExit(modules.ExitArgument, "file", "upload", alpha, "--to-request", a.URL, "--request-password-file", pw, "--owner", f.admin.Email)
	expectExit(modules.ExitArgument, "file", "upload", alpha, "--comment", "x", "--no-expiry", "--unlimited")
	expectExit(modules.ExitArgument, "file", "upload", alpha, "--to-request", "https://files.example.org/s/"+strings.Repeat("a", 26))
	if _, err := os.Stat(tokenFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: a failed upload wrote the token file: %v", mode, err)
	}
	var sent []cliMyFile
	r.mustJSON(&sent, "file", "upload", alpha, beta, "--to-request", a.URL, "--request-password-file", pw,
		"--comment", "Invoice of May\nsecond line", "--uploader-token-file", tokenFile)
	if len(sent) != 2 || sent[0].Name != "alpha.txt" || sent[1].Name != "beta.txt" || sent[1].Comment != "Invoice of May\nsecond line" {
		t.Fatalf("%s: file upload --to-request = %+v", mode, sent)
	}
	if info, err := os.Stat(tokenFile); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("%s: token file = %v %v", mode, info, err)
	}
	alphaID, betaID := strconv.FormatInt(sent[0].ID, 10), strconv.FormatInt(sent[1].ID, 10)
	big := writeScenarioFile(t, dir, "big.bin", bytes.Repeat([]byte("x"), 1<<20+1))
	expectExit(modules.ExitArgument, "file", "upload", big, "--to-request", a.URL, "--request-password-file", pw)

	// A chunk that fails for good cancels the upload; a completion that the
	// server is finishing is checked until it ends.
	pub := r.public.(*recordingTransport)
	setIntercept := func(fn func(*http.Request) *http.Response) {
		pub.mu.Lock()
		pub.intercept = fn
		pub.mu.Unlock()
	}
	gamma := writeScenarioFile(t, dir, "gamma.txt", []byte("gamma for the link\n"))
	setIntercept(func(req *http.Request) *http.Response {
		if req.Method == http.MethodPut && strings.Contains(req.URL.Path, "/chunks/") {
			return apiAnswer(req, http.StatusInsufficientStorage, services.CodeInsufficientStorage, "")
		}
		return nil
	})
	expectExit(modules.ExitExec, "file", "upload", gamma, "--to-request", a.URL, "--request-password-file", pw, "--uploader-token-file", tokenFile)
	var answered atomic.Bool
	setIntercept(func(req *http.Request) *http.Response {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/complete") && answered.CompareAndSwap(false, true) {
			return apiAnswer(req, http.StatusConflict, services.CodeStateConflict, services.ReasonUploadFinalizing)
		}
		return nil
	})
	gammaID := r.quietID("file", "upload", gamma, "--to-request", a.URL, "--request-password-file", pw, "--uploader-token-file", tokenFile)
	setIntercept(nil)
	expectExit(modules.ExitArgument, "file", "upload", alpha, beta, "--to-request", a.URL, "--request-password-file", pw)

	// The files of the person who sent them.
	my := func(args ...string) []string {
		return append(append([]string{"request", "my-files"}, args...), "--uploader-token-file", tokenFile, "--request-password-file", pw)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, my("list", a.URL)...)); !slices.Equal(got, []string{gammaID, betaID, alphaID}) &&
		!slices.Equal(got, []string{alphaID, betaID, gammaID}) {
		t.Errorf("%s: request my-files list = %q", mode, got)
	}
	if out := r.must(modules.OutputText, my("list", a.URL)...); !strings.Contains(out, "Invoice of May second line") {
		t.Errorf("%s: request my-files list printed %q", mode, out)
	}
	got := filepath.Join(dir, "got.txt")
	r.must(modules.OutputText, my("download", a.URL, alphaID, "-o", got)...)
	if content, err := os.ReadFile(got); err != nil || string(content) != "alpha for the link\n" {
		t.Errorf("%s: request my-files download wrote %q %v", mode, content, err)
	}
	var changed cliMyFile
	r.mustJSON(&changed, my("edit", a.URL, alphaID, "--name", "alpha-renamed.txt", "--comment", "renamed")...)
	if changed.Name != "alpha-renamed.txt" || changed.Comment != "renamed" {
		t.Errorf("%s: request my-files edit = %+v", mode, changed)
	}
	r.must(modules.OutputText, my("delete", a.URL, betaID, "-y")...)
	var listed struct {
		Items []cliMyFile `json:"items"`
	}
	r.mustJSON(&listed, my("list", a.URL)...)
	if i := slices.IndexFunc(listed.Items, func(m cliMyFile) bool { return m.ID == sent[1].ID }); i < 0 || listed.Items[i].DeletedAt == nil {
		t.Errorf("%s: request my-files list after the deletion = %+v", mode, listed)
	}
	r.must(modules.OutputText, my("restore", a.URL, betaID)...)
	expectExit(modules.ExitArgument, my("list", a.URL, alphaID)...)
	expectExit(modules.ExitArgument, my("download", a.URL)...)
	expectExit(modules.ExitArgument, my("list", a.URL, "-y")...)
	expectExit(modules.ExitArgument, my("edit", a.URL, alphaID)...)
	expectExit(modules.ExitArgument, my("download", a.URL, "999999", "-o", filepath.Join(dir, "none"))...)
	expectExit(modules.ExitArgument, "request", "my-files", "list", a.URL, "--uploader-token-file", filepath.Join(dir, "missing.json"),
		"--request-password-file", pw)

	// The received files.
	received := []string{alphaID, betaID, gammaID}
	slices.Sort(received)
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "files", aID)); !slices.Equal(sortedCopy(got), received) {
		t.Errorf("%s: request files = %q", mode, got)
	}
	if out := r.must(modules.OutputText, "request", "files", aID, "--sort", "name", "--order", "asc"); !strings.Contains(out, "Invoice of May second line") {
		t.Errorf("%s: request files printed %q", mode, out)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "received", "--request", aID)); !slices.Equal(sortedCopy(got), received) {
		t.Errorf("%s: request received --request = %q", mode, got)
	}
	r.must(modules.OutputText, "request", "received", "--owner-group", group)
	expectExit(modules.ExitArgument, "request", "received", "--request", aID, "--unlinked")
	archive := filepath.Join(dir, "received.zip")
	r.must(modules.OutputText, "request", "zip", aID, "-o", archive)
	if names := zipEntries(t, archive); !slices.Equal(names, []string{"alpha-renamed.txt", "beta.txt", "gamma.txt"}) {
		t.Errorf("%s: request zip = %q", mode, names)
	}
	expectExit(modules.ExitArgument, "request", "zip", aID, "-o", archive)
	r.must(modules.OutputText, "request", "zip", aID, "--file", alphaID, "-o", archive, "--force")
	if names := zipEntries(t, archive); !slices.Equal(names, []string{"alpha-renamed.txt"}) {
		t.Errorf("%s: request zip --file = %q", mode, names)
	}

	// A new URL: the token file of the replaced URL belongs to another link.
	newURL := strings.TrimSpace(r.must(modules.OutputQuiet, "request", "regenerate-link", aID))
	if newURL == a.URL || !strings.HasPrefix(newURL, "https://files.example.org/r/") {
		t.Errorf("%s: request regenerate-link = %q", mode, newURL)
	}
	expectExit(modules.ExitArgument, my("list", newURL)...)
	if !r.remote {
		if got := strings.TrimSpace(r.must(modules.OutputQuiet, "request", "reissue-links", "--user", f.admin.Email, "-y")); got == "0" {
			t.Errorf("local: request reissue-links --user printed %q", got)
		}
		expectExit(modules.ExitArgument, "request", "reissue-links", "--all", "--shared", "-y")
	}

	// Owners.
	var moved cliRequest
	r.mustJSON(&moved, "request", "move-to-shared", aID)
	if moved.OwnerKind != "shared" {
		t.Errorf("%s: request move-to-shared = %+v", mode, moved)
	}
	r.mustJSON(&moved, "request", "set-owner", aID, "--owner-group", group)
	if moved.OwnerKind != "group" {
		t.Errorf("%s: request set-owner --owner-group = %+v", mode, moved)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "list", "--scope", "group", "--owner-group", group)); !slices.Equal(got, []string{aID}) {
		t.Errorf("%s: request list --owner-group = %q", mode, got)
	}
	r.mustJSON(&moved, "request", "set-owner", aID, f.admin.Email)
	if moved.OwnerKind != "user" {
		t.Errorf("%s: request set-owner USER = %+v", mode, moved)
	}

	// Deleting a link with received files, and restoring it.
	expectExit(modules.ExitArgument, "request", "delete", aID, "-y")
	r.must(modules.OutputText, append([]string{"request", "delete", aID, "--received", "move", "-y"}, receiver...)...)
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "received", "--unlinked")); !slices.Equal(sortedCopy(got), received) {
		t.Errorf("%s: request received --unlinked = %q", mode, got)
	}
	if r.remote {
		// others.view lists the received files of another user without
		// their comments.
		viewer := f.addUser(t, "remote-viewer@example.test", models.RoleUser)
		if err := models.GrantUserPermission(context.Background(), f.c.db, viewer.ID, models.PermissionOthersView, f.admin.ID); err != nil {
			t.Fatal(err)
		}
		vr := remoteRunner(t, r.rt, f.addKey(t, viewer, models.ScopeRequestsRead))
		if out := vr.must(modules.OutputText, "request", "received", "--unlinked"); !strings.Contains(out, "beta.txt") ||
			strings.Contains(out, "Invoice of May") {
			t.Errorf("remote: request received --unlinked of others.view printed %q", out)
		}
	}
	r.must(modules.OutputText, "request", "restore", aID)
	shared := r.quietID("request", "create", mode+" shared box", "--shared", "--unlimited-files", "--unlimited-file-size")
	r.must(modules.OutputText, "request", "delete", shared, "-y")
	r.must(modules.OutputText, "request", "restore", shared)
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "list", "--scope", "shared")); !slices.Contains(got, shared) {
		t.Errorf("%s: request list --scope shared = %q", mode, got)
	}

	// A user and a group that own links with received files.
	leaver := f.addUser(t, mode+"-leaver@example.test", models.RoleUser)
	var box cliRequest
	if r.remote {
		r.mustJSON(&box, "request", "create", mode+" leaver box")
		r.mustJSON(&box, "request", "set-owner", strconv.FormatInt(box.ID, 10), leaver.Email)
	} else {
		r.mustJSON(&box, "request", "create", mode+" leaver box", "--owner", leaver.Email)
	}
	kept := r.quietID("file", "upload", alpha, "--to-request", box.URL, "--name", "from-leaver.txt", "--parallel", "1")
	if !r.remote {
		expectExit(modules.ExitArgument, "user", "delete", leaver.Email, "--files", "delete", "--received", "move", "-y")
	}
	r.must(modules.OutputText, withReauth(append([]string{"user", "delete", leaver.Email, "--files", "delete", "--received", "move", "-y"},
		receiver...)...)...)
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "received", "--unlinked")); !slices.Contains(got, kept) {
		t.Errorf("%s: request received --unlinked after user delete = %q, want %s", mode, got, kept)
	}
	leaving := mode + " leaving group"
	r.quietID(withReauth("group", "create", leaving)...)
	groupBox := r.quietID("request", "create", mode+" group box", "--owner-group", leaving)
	if !r.remote {
		expectExit(modules.ExitArgument, "group", "delete", leaving, "--items", "move-to-shared", "-y")
	}
	r.must(modules.OutputText, withReauth(append([]string{"group", "delete", leaving, "--items", "move-to-shared", "-y"}, receiver...)...)...)
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "list", "--scope", "shared")); !slices.Contains(got, groupBox) {
		t.Errorf("%s: request list --scope shared after group delete = %q, want %s", mode, got, groupBox)
	}
	if got := strings.Fields(r.must(modules.OutputQuiet, "request", "members", groupBox)); len(got) != 0 {
		t.Errorf("%s: request members after group delete = %q, want none", mode, got)
	}
}

// sortedCopy returns the values of s in order.
func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}
