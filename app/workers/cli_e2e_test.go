package workers

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"secure_hands/app/models"
	"secure_hands/app/modules"
)

// cliE2EScenario runs the end-to-end commands of the remote mode with the
// administrator runner r and a runner of the user: the keys of both, the
// encrypted uploads (own, to a group without a key, to a group the
// administrator does not belong to, without an owner copy), the downloads
// by ID and by the link with its key, the links of file url, the group
// keys and their handing over, the links with end-to-end encryption with
// the uploads of anyone who knows their URL, and the changes of owner.
// reauth are the re-authentication arguments.
func cliE2EScenario(t *testing.T, f *apiFixture, rt *recordingTransport, r *cliRunner, reauth ...string) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	expectExit := func(r *cliRunner, code int, args ...string) {
		t.Helper()
		if got := r.exitCode(args...); got != code {
			t.Errorf("%q = exit %d, want %d", args, got, code)
		}
	}
	withReauth := func(args ...string) []string { return append(args, reauth...) }
	idOf := func(id int64) string { return strconv.FormatInt(id, 10) }
	passA, passA2 := writeSecret(t, "admin passphrase one two"), writeSecret(t, "admin passphrase three four")
	passU := writeSecret(t, "user passphrase five six")
	ur := remoteRunner(t, rt, f.addKey(t, f.user, models.AllScopes...))
	vault := r.quietID(withReauth("group", "create", "Vault", "--member", f.admin.Email, "--member", f.user.Email)...)
	r.quietID(withReauth("group", "create", "Archive", "--member", f.admin.Email, "--member", f.user.Email)...)
	r.quietID(withReauth("group", "create", "Harbor", "--member", f.user.Email)...)

	// The key of the administrator: created with the recovery key in a
	// private file, its passphrase changed, a new recovery key, and the
	// unlocking with it.
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "me", "e2e", "status")); got != "none" {
		t.Errorf("me e2e status without a key = %q", got)
	}
	if out := r.must(modules.OutputQuiet, "file", "upload", write("x.txt", "x"), "--e2e", "--expires-in", "1d", "--downloads", "3"); !strings.Contains(out, "#k=") {
		t.Errorf("file upload --e2e without a key printed %q", out)
	}
	recovery := filepath.Join(dir, "recovery.txt")
	r.must(modules.OutputText, "me", "e2e", "init", "--passphrase-file", passA, "--recovery-key-out", recovery)
	if !strings.HasPrefix(read(recovery), "shr_") {
		t.Errorf("recovery key file = %q", read(recovery))
	}
	if info, err := os.Stat(recovery); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Errorf("mode of the recovery key file = %v %v", info.Mode(), err)
	}
	expectExit(r, modules.ExitArgument, "me", "e2e", "init", "--passphrase-file", passA)
	fingerprint := strings.TrimSpace(r.must(modules.OutputQuiet, "me", "e2e", "status"))
	r.must(modules.OutputText, "me", "e2e", "change-passphrase", "--passphrase-file", passA, "--new-passphrase-file", passA2)
	expectExit(r, modules.ExitArgument, "me", "e2e", "change-passphrase", "--passphrase-file", passA, "--new-passphrase-file", passA)
	var rotated struct {
		Fingerprint string `json:"fingerprint"`
		RecoveryKey string `json:"recovery_key"`
	}
	r.mustJSON(&rotated, withReauth("me", "e2e", "rotate-recovery-key", "--passphrase-file", passA2)...)
	if rotated.Fingerprint != fingerprint || !strings.HasPrefix(rotated.RecoveryKey, "shr_") {
		t.Errorf("me e2e rotate-recovery-key = %+v", rotated)
	}
	expectExit(r, modules.ExitArgument, "me", "e2e", "change-passphrase", "--recovery-key-file", recovery, "--new-passphrase-file", passA)
	r.must(modules.OutputText, "me", "e2e", "change-passphrase", "--recovery-key-file", writeSecret(t, rotated.RecoveryKey),
		"--new-passphrase-file", passA)

	// An upload of the administrator: the link carries the key, which
	// opens the file by the link and by its ID.
	content := strings.Repeat("end-to-end content\n", 5000)
	plain := write("plan.txt", content)
	upload := []string{"--e2e", "--expires-in", "1d", "--downloads", "9"}
	link := strings.TrimSpace(r.must(modules.OutputQuiet, append([]string{"file", "upload", plain, "--passphrase-file", passA}, upload...)...))
	page, key, ok := strings.Cut(link, "#k=")
	if !ok || !strings.HasPrefix(page, "https://files.example.org/s/") || len(key) != 43 {
		t.Fatalf("file upload --e2e printed %q", link)
	}
	var listed struct {
		Items []struct {
			ID  int64 `json:"id"`
			E2E bool  `json:"e2e"`
		} `json:"items"`
	}
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	if len(listed.Items) != 1 || !listed.Items[0].E2E {
		t.Fatalf("file list = %+v", listed)
	}
	own := idOf(listed.Items[0].ID)
	byLink := filepath.Join(dir, "by-link.txt")
	r.must(modules.OutputText, "file", "download", "--url-file", writeSecret(t, link), "-o", byLink)
	byID := filepath.Join(dir, "by-id")
	if err := os.Mkdir(byID, 0o700); err != nil {
		t.Fatal(err)
	}
	r.must(modules.OutputText, "file", "download", own, "-o", byID, "--passphrase-file", passA)
	if read(byLink) != content || read(filepath.Join(byID, "plan.txt")) != content {
		t.Error("the downloads do not give the content")
	}
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "url", own, "--passphrase-file", passA)); got != link {
		t.Errorf("file url = %q, want %q", got, link)
	}
	expectExit(r, modules.ExitArgument, "file", "download", link, "-o", filepath.Join(dir, "arg.txt"))
	expectExit(r, modules.ExitArgument, "file", "download", page, "-o", filepath.Join(dir, "nokey.txt"))
	wrong := page + "#k=" + strings.Repeat("A", 43)
	expectExit(r, modules.ExitArgument, "file", "download", "--url-file", writeSecret(t, wrong), "-o", filepath.Join(dir, "wrong.txt"))
	expectExit(r, modules.ExitArgument, "file", "download", own, "-o", filepath.Join(dir, "nopass.txt"))
	expectExit(r, modules.ExitArgument, "file", "download", own, "-o", filepath.Join(dir, "badpass.txt"), "--passphrase-file", passU)

	// The name of the file opens with the key of the owner, its search runs
	// on this device, and a new name is sealed before it is sent.
	var shown struct {
		Name string `json:"name"`
	}
	r.mustJSON(&shown, "file", "show", own, "--passphrase-file", passA)
	if shown.Name != "plan.txt" {
		t.Errorf("file show of the encrypted file = %+v", shown)
	}
	var found struct {
		E2EMatches []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"e2e_matches"`
	}
	r.mustJSON(&found, "file", "list", "--e2e-names", "--q", "PLAN", "--passphrase-file", passA)
	if len(found.E2EMatches) != 1 || idOf(found.E2EMatches[0].ID) != own || found.E2EMatches[0].Name != "plan.txt" {
		t.Errorf("file list --e2e-names --q = %+v", found)
	}
	setIntercept := func(fn func(*http.Request) *http.Response) {
		rt.mu.Lock()
		rt.intercept = fn
		rt.mu.Unlock()
	}
	var patched []string
	setIntercept(func(req *http.Request) *http.Response {
		if req.Method == http.MethodPatch && strings.HasSuffix(req.URL.Path, "/files/"+own) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Error(err)
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
			patched = append(patched, string(body))
		}
		return nil
	})
	r.mustJSON(&shown, "file", "edit", own, "--name", "secret plan.txt", "--passphrase-file", passA)
	setIntercept(nil)
	if len(patched) != 1 || strings.Contains(patched[0], `"name"`) || strings.Contains(patched[0], "secret") ||
		!strings.Contains(patched[0], `"e2e_meta"`) || shown.Name != "secret plan.txt" {
		t.Errorf("file edit --name sent %q and printed %+v", patched, shown)
	}

	// The local mode neither renames nor replaces an encrypted file.
	lr := localRunner(t, f)
	other := write("other.txt", "other content")
	expectExit(lr, modules.ExitArgument, "file", "edit", own, "--name", "plain.txt")
	expectExit(lr, modules.ExitArgument, "file", "replace", own, "--with-file", other)
	lr.mustJSON(&shown, "file", "show", own)
	if shown.Name != "" {
		t.Errorf("file show in the local mode = %+v", shown)
	}
	viaLink := func(link, want string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "via-link.txt")
		r.must(modules.OutputText, "file", "download", "--url-file", writeSecret(t, link), "-o", out)
		if got := read(out); got != want {
			t.Errorf("the link %.60s reads %.40q, want %.40q", link, got, want)
		}
	}
	viaLink(link, content)

	// A replacement keeps the file key and the link unless --new-key; the
	// key changes and the end-to-end encryption goes away only after a
	// confirmation.
	newer := strings.Repeat("replaced content\n", 4000)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", own, "--with-file", write("plan2.txt", newer),
		"--passphrase-file", passA)); got != link {
		t.Errorf("file replace of the encrypted file printed %q, want %q", got, link)
	}
	viaLink(link, newer)
	expectExit(r, modules.ExitArgument, "file", "replace", own, "--with-id", own)
	expectExit(r, modules.ExitArgument, "file", "replace", own, "--with-file", other, "--new-key", "--passphrase-file", passA)
	expectExit(r, modules.ExitArgument, "file", "replace", own, "--with-file", other, "--no-e2e")
	rekeyedLink := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", own, "--with-file", plain, "--new-key", "-y",
		"--passphrase-file", passA))
	if p, k, _ := strings.Cut(rekeyedLink, "#k="); p != page || len(k) != 43 || k == key {
		t.Errorf("file replace --new-key printed %q", rekeyedLink)
	}
	viaLink(rekeyedLink, content)
	expectExit(r, modules.ExitArgument, "file", "download", "--url-file", writeSecret(t, link), "-o", filepath.Join(dir, "old-key.txt"))
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", own, "--with-file", other, "--no-e2e", "-y")); got != page {
		t.Errorf("file replace --no-e2e printed %q", got)
	}
	r.must(modules.OutputText, "file", "download", page, "-o", filepath.Join(dir, "unencrypted.txt"))
	if read(filepath.Join(dir, "unencrypted.txt")) != "other content" {
		t.Error("the link without its key does not read the plain replacement")
	}
	encrypted := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", own, "--with-file", plain, "--e2e", "-y",
		"--passphrase-file", passA))
	if !strings.HasPrefix(encrypted, page+"#k=") {
		t.Errorf("file replace --e2e printed %q", encrypted)
	}
	viaLink(encrypted, content)

	// A replacement and a copy owned by a group without a key make its
	// first generation; the copy keeps the content under the same key.
	r.quietID(withReauth("group", "create", "Ledger", "--member", f.admin.Email)...)
	r.quietID(withReauth("group", "create", "Depot", "--member", f.admin.Email)...)
	r.must(modules.OutputQuiet, "file", "upload", other, "--owner-group", "Ledger", "--expires-in", "1d", "--downloads", "9")
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	ledger := idOf(listed.Items[0].ID)
	viaLink(strings.TrimSpace(r.must(modules.OutputQuiet, "file", "replace", ledger, "--with-file", plain, "--e2e", "-y",
		"--passphrase-file", passA)), content)
	var copied struct {
		ID     int64  `json:"id"`
		E2E    bool   `json:"e2e"`
		Name   string `json:"name"`
		KeyURL string `json:"key_url"`
	}
	r.mustJSON(&copied, "file", "duplicate", own, "--owner-group", "Depot", "--passphrase-file", passA)
	if !copied.E2E || copied.Name != "plan.txt" || !strings.Contains(copied.KeyURL, "#k=") {
		t.Errorf("file duplicate of the encrypted file = %+v", copied)
	}
	viaLink(copied.KeyURL, content)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "url", idOf(copied.ID), "--passphrase-file", passA)); got != copied.KeyURL {
		t.Errorf("file url of the copy = %q, want %q", got, copied.KeyURL)
	}

	// Without an owner copy the link is shown once only.
	once := strings.TrimSpace(r.must(modules.OutputQuiet, append([]string{"file", "upload", plain, "--no-owner-copy"}, upload...)...))
	if !strings.Contains(once, "#k=") {
		t.Errorf("file upload --no-owner-copy printed %q", once)
	}
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	expectExit(r, modules.ExitArgument, "file", "url", idOf(listed.Items[0].ID), "--passphrase-file", passA)

	// A group without a key gets its first generation from the upload of a
	// member; the links go to --url-out.
	urls := filepath.Join(dir, "urls.txt")
	r.must(modules.OutputText, append([]string{"file", "upload", plain, "--owner-group", "Vault", "--passphrase-file", passA,
		"--url-out", urls}, upload...)...)
	if !strings.Contains(read(urls), "#k=") {
		t.Errorf("--url-out = %q", read(urls))
	}
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	grouped := idOf(listed.Items[0].ID)
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "url", grouped, "--passphrase-file", passA)); got != strings.TrimSpace(read(urls)) {
		t.Errorf("file url of the group file = %q", got)
	}
	var state struct {
		GroupKeyID *int64 `json:"group_key_id"`
		Holders    int    `json:"holders"`
	}
	r.mustJSON(&state, "me", "group-key", "Vault")
	if state.GroupKeyID == nil || state.Holders != 1 {
		t.Errorf("me group-key = %+v", state)
	}
	r.mustJSON(&shown, "file", "edit", grouped, "--name", "vault plan.txt", "--passphrase-file", passA)
	if shown.Name != "vault plan.txt" {
		t.Errorf("file edit --name of the group file = %+v", shown)
	}
	r.mustJSON(&found, "file", "list", "--e2e-names", "--q", "vault", "--passphrase-file", passA)
	if len(found.E2EMatches) != 1 || idOf(found.E2EMatches[0].ID) != grouped {
		t.Errorf("file list --e2e-names --q vault = %+v", found)
	}

	// The user creates a key and waits for the keys of the groups and of
	// a link; me share-keys hands them over and makes the first
	// generation of the group without one.
	ur.must(modules.OutputText, "me", "e2e", "init", "--passphrase-file", passU)
	var inbox struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
		E2E bool   `json:"e2e"`
	}
	r.mustJSON(&inbox, "request", "create", "E2E inbox", "--e2e", "--expires-in", "7d", "--member", f.user.Email)
	if !inbox.E2E {
		t.Fatalf("request create --e2e = %+v", inbox)
	}
	var shared struct {
		GroupKeysCreated int `json:"group_keys_created"`
		GroupShares      int `json:"group_shares"`
		RequestShares    int `json:"request_shares"`
	}
	r.mustJSON(&shared, "me", "share-keys", "--passphrase-file", passA)
	if shared.GroupKeysCreated < 1 || shared.GroupShares < 1 || shared.RequestShares < 1 {
		t.Errorf("me share-keys = %+v", shared)
	}
	userCopy := filepath.Join(dir, "user-copy.txt")
	ur.must(modules.OutputText, "file", "download", grouped, "-o", userCopy, "--passphrase-file", passU)
	if read(userCopy) != content {
		t.Error("the member does not read the group file")
	}

	// Anyone who knows the URL of the link sends an encrypted file with an
	// encrypted comment, and later reads, renames and downloads it with
	// the key kept in the uploader token file.
	tokenFile := filepath.Join(dir, "uploader.json")
	sentID := strings.TrimSpace(r.must(modules.OutputQuiet, "file", "upload", plain, "--to-request", inbox.URL,
		"--comment", "for the archive", "--uploader-token-file", tokenFile))
	if !strings.Contains(read(tokenFile), `"keys"`) {
		t.Errorf("uploader token file = %s", read(tokenFile))
	}
	my := []string{"--uploader-token-file", tokenFile}
	if out := r.must(modules.OutputText, append([]string{"request", "my-files", "list", inbox.URL}, my...)...); !strings.Contains(out, "plan.txt") ||
		!strings.Contains(out, "for the archive") {
		t.Errorf("request my-files list = %s", out)
	}
	r.must(modules.OutputText, append([]string{"request", "my-files", "edit", inbox.URL, sentID, "--name", "renamed.txt", "--comment", "kept"}, my...)...)
	mine := filepath.Join(dir, "mine.txt")
	r.must(modules.OutputText, append([]string{"request", "my-files", "download", inbox.URL, sentID, "-o", mine}, my...)...)
	received := filepath.Join(dir, "received")
	if err := os.Mkdir(received, 0o700); err != nil {
		t.Fatal(err)
	}
	r.must(modules.OutputText, "file", "download", sentID, "-o", received, "--passphrase-file", passA)
	ur.must(modules.OutputText, "file", "download", sentID, "-o", filepath.Join(dir, "member.txt"), "--passphrase-file", passU)
	if read(mine) != content || read(filepath.Join(received, "renamed.txt")) != content || read(filepath.Join(dir, "member.txt")) != content {
		t.Error("the received file does not decrypt")
	}
	var inboxFiles struct {
		Items []struct {
			ID      int64   `json:"id"`
			Name    string  `json:"name"`
			Comment *string `json:"comment"`
		} `json:"items"`
		E2EMatches []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"e2e_matches"`
	}
	r.mustJSON(&inboxFiles, "request", "received", "--request", idOf(inbox.ID), "--e2e-names", "--passphrase-file", passA)
	if len(inboxFiles.Items) != 1 || inboxFiles.Items[0].Name != "renamed.txt" || inboxFiles.Items[0].Comment == nil ||
		*inboxFiles.Items[0].Comment != "kept" {
		t.Errorf("request received --e2e-names = %+v", inboxFiles)
	}
	for _, run := range []struct {
		r    *cliRunner
		args []string
	}{
		{r, []string{"request", "files", idOf(inbox.ID), "--e2e-names", "--q", "RENAMED", "--passphrase-file", passA}},
		{r, []string{"request", "received", "--e2e-names", "--q", "renamed", "--passphrase-file", passA}},
		{ur, []string{"request", "received", "--e2e-names", "--q", "renamed", "--passphrase-file", passU}},
	} {
		inboxFiles.E2EMatches = nil
		run.r.mustJSON(&inboxFiles, run.args...)
		if len(inboxFiles.E2EMatches) != 1 || idOf(inboxFiles.E2EMatches[0].ID) != sentID || inboxFiles.E2EMatches[0].Name != "renamed.txt" {
			t.Errorf("%q = %+v", run.args, inboxFiles)
		}
	}

	// Deleting the link moves its received file to the administrator with a
	// detached copy of the link key, which still opens it.
	r.must(modules.OutputText, "request", "delete", idOf(inbox.ID), "--received", "move", "-y")
	detached := filepath.Join(dir, "detached.txt")
	r.must(modules.OutputText, "file", "download", sentID, "-o", detached, "--passphrase-file", passA)
	if read(detached) != content {
		t.Error("the received file without a link does not decrypt")
	}
	r.mustJSON(&inboxFiles, "request", "received", "--unlinked", "--e2e-names", "--passphrase-file", passA)
	if !slices.ContainsFunc(inboxFiles.Items, func(i struct {
		ID      int64   `json:"id"`
		Name    string  `json:"name"`
		Comment *string `json:"comment"`
	}) bool {
		return idOf(i.ID) == sentID && i.Name == "renamed.txt"
	}) {
		t.Errorf("request received --unlinked --e2e-names = %+v", inboxFiles)
	}
	r.must(modules.OutputText, "file", "set-owner", sentID, "--owner-group", "Vault", "--passphrase-file", passA)
	ur.must(modules.OutputText, "file", "download", sentID, "-o", filepath.Join(dir, "vault-received.txt"), "--passphrase-file", passU)
	if read(filepath.Join(dir, "vault-received.txt")) != content {
		t.Error("the received file moved to the group does not decrypt")
	}

	// A link without end-to-end encryption turns it on with a new key; its
	// member waits for the key until request share-keys hands it over, and
	// waits again after request rekey. request recipients shows the same
	// states in both modes.
	var plainLink struct {
		ID  int64 `json:"id"`
		E2E bool  `json:"e2e"`
	}
	r.mustJSON(&plainLink, "request", "create", "Plain inbox", "--expires-in", "7d", "--member", f.user.Email)
	r.mustJSON(&plainLink, "request", "edit", idOf(plainLink.ID), "--e2e")
	if !plainLink.E2E {
		t.Errorf("request edit --e2e = %+v", plainLink)
	}
	local := localRunner(t, f)
	memberStatus := func(when string, want string) {
		t.Helper()
		for _, runner := range []*cliRunner{r, local} {
			var recipients struct {
				Items []struct {
					User *struct {
						ID int64 `json:"id"`
					} `json:"user"`
					E2EStatus string `json:"e2e_status"`
				} `json:"items"`
			}
			runner.mustJSON(&recipients, "request", "recipients", idOf(plainLink.ID))
			i := slices.IndexFunc(recipients.Items, func(item struct {
				User *struct {
					ID int64 `json:"id"`
				} `json:"user"`
				E2EStatus string `json:"e2e_status"`
			}) bool {
				return item.User != nil && item.User.ID == f.user.ID
			})
			switch {
			case i < 0:
				t.Errorf("request recipients %s (remote %t) = %+v", when, runner.remote, recipients)
			case recipients.Items[i].E2EStatus != want:
				t.Errorf("request recipients %s (remote %t): the member is %s, want %s", when, runner.remote,
					recipients.Items[i].E2EStatus, want)
			}
		}
	}
	memberStatus("after request edit --e2e", "awaiting_share")
	if got := strings.TrimSpace(r.must(modules.OutputQuiet, "request", "share-keys", idOf(plainLink.ID), "--passphrase-file", passA)); got != "1" {
		t.Errorf("request share-keys = %q", got)
	}
	memberStatus("after request share-keys", "ready")
	var rekeyed []struct {
		ID           int64 `json:"id"`
		RequestKeyID int64 `json:"request_key_id"`
	}
	r.mustJSON(&rekeyed, "request", "rekey", idOf(plainLink.ID))
	if len(rekeyed) != 1 || rekeyed[0].ID != plainLink.ID || rekeyed[0].RequestKeyID == 0 {
		t.Errorf("request rekey = %+v", rekeyed)
	}
	memberStatus("after request rekey", "awaiting_share")
	expectExit(r, modules.ExitArgument, "request", "rekey", "999999")

	// A group the administrator does not belong to: its member makes its
	// key, the administrator uploads to it and moves files into it with
	// envelopes of that key.
	ur.must(modules.OutputText, "me", "group-key", "Harbor", "--rekey", "--passphrase-file", passU)
	var harborLink struct {
		ID  int64 `json:"id"`
		E2E bool  `json:"e2e"`
	}
	r.must(modules.OutputQuiet, withReauth("group", "perm", "Harbor", "--grant", models.PermissionRequestsCreate)...)
	ur.mustJSON(&harborLink, "request", "create", "Harbor inbox", "--e2e", "--expires-in", "7d", "--owner-group", "Harbor")
	var added struct {
		Added         []struct{} `json:"added"`
		RequestShares int        `json:"request_shares"`
	}
	ur.mustJSON(&added, "request", "members", idOf(harborLink.ID), "--add", f.admin.Email, "--passphrase-file", passU)
	if !harborLink.E2E || len(added.Added) != 1 || added.RequestShares != 1 {
		t.Errorf("request members --add of %+v = %+v", harborLink, added)
	}
	ur.must(modules.OutputQuiet, "request", "rekey", idOf(harborLink.ID))
	if got := strings.TrimSpace(ur.must(modules.OutputQuiet, "request", "share-keys", idOf(harborLink.ID), "--passphrase-file", passU)); got != "1" {
		t.Errorf("request share-keys through the group = %q", got)
	}
	r.must(modules.OutputQuiet, append([]string{"file", "upload", plain, "--owner-group", "Harbor"}, upload...)...)
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	harbor := idOf(listed.Items[0].ID)
	r.must(modules.OutputText, "file", "set-owner", grouped, f.admin.Email, "--passphrase-file", passA, "--accept-e2e-loss")
	r.must(modules.OutputText, "file", "download", grouped, "-o", filepath.Join(dir, "moved.txt"), "--passphrase-file", passA)
	r.must(modules.OutputText, "file", "set-owner", grouped, "--owner-group", "Harbor", "--passphrase-file", passA)
	for _, id := range []string{harbor, grouped} {
		out := filepath.Join(dir, "harbor-"+id)
		ur.must(modules.OutputText, "file", "download", id, "-o", out, "--passphrase-file", passU)
		if read(out) != content {
			t.Errorf("file %s in the group of the user does not decrypt", id)
		}
	}

	// A new generation keeps the earlier files readable through the chain.
	r.must(modules.OutputQuiet, append([]string{"file", "upload", plain, "--owner-group", "Vault", "--passphrase-file", passA}, upload...)...)
	r.mustJSON(&listed, "file", "list", "--sort", "uploaded", "--order", "desc", "--limit", "1")
	older := idOf(listed.Items[0].ID)
	r.must(modules.OutputText, "me", "group-key", vault, "--rekey", "--passphrase-file", passA)
	chained := filepath.Join(dir, "chained.txt")
	ur.must(modules.OutputText, "file", "download", older, "-o", chained, "--passphrase-file", passU)
	if !bytes.Equal([]byte(read(chained)), []byte(content)) {
		t.Error("an earlier generation does not open after the rekey")
	}

	// The user revokes the key.
	expectExit(ur, modules.ExitArgument, "me", "e2e", "reset")
	ur.must(modules.OutputText, withReauth("me", "e2e", "reset", "-y")...)
	if got := strings.TrimSpace(ur.must(modules.OutputQuiet, "me", "e2e", "status")); got != "none" {
		t.Errorf("me e2e status after the reset = %q", got)
	}
}
