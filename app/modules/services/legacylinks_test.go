package services

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"secure_hands/app/models"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/settings"
)

// pngContent returns a small PNG image.
func pngContent(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// addLegacyLink registers the imported link of kind with id for the file
// fileID.
func addLegacyLink(t *testing.T, f *filesFixture, kind, id string, fileID int64) {
	t.Helper()
	if err := models.InsertLegacyLink(context.Background(), f.db,
		models.LegacyLink{Kind: kind, LegacyID: id, FileID: &fileID, ImportedAt: 1}); err != nil {
		t.Fatal(err)
	}
}

// legacyLinkFixture is a files fixture with the public URL
// https://files.example.org/share, a text file and an image with a hotlink,
// and imported links to them.
type legacyLinkFixture struct {
	*filesFixture
	actor        *Actor
	doc, pic     File
	share, image string // the share token of doc and the hotlink URL of pic
}

// Imported link IDs of the legacy link fixture.
var (
	legacyOne  = "x"
	legacyLong = strings.Repeat("Ab9-._~", 19)[:models.MaxLegacyIDLength]
)

func newLegacyLinkFixture(t *testing.T) *legacyLinkFixture {
	t.Helper()
	f := &legacyLinkFixture{filesFixture: newFilesFixture(t)}
	ctx := context.Background()
	f.setSetting(t, settings.ServerPublicURL, "https://files.example.org/share")
	f.actor = f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	f.doc = f.upload(t, f.actor, "a.txt", "hello", UploadOptions{})
	f.pic = f.upload(t, f.actor, "p.png", pngContent(t), UploadOptions{})
	h, err := f.files.CreateHotlink(ctx, f.actor, f.pic.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.share, f.image = *mustFile(t, f.filesFixture, f.doc.ID).ShareToken, h.HotlinkURL
	for _, id := range []string{"Doc", legacyOne, legacyLong} {
		addLegacyLink(t, f.filesFixture, models.LegacyLinkDownload, id, f.doc.ID)
	}
	addLegacyLink(t, f.filesFixture, models.LegacyLinkHotlink, "Pic", f.pic.ID)
	addLegacyLink(t, f.filesFixture, models.LegacyLinkDownload, "Pic", f.pic.ID)
	return f
}

func TestResolveLegacyLink(t *testing.T) {
	f := newLegacyLinkFixture(t)
	ctx := context.Background()
	ip := netip.MustParseAddr("198.51.100.7")
	resolve := func(target LegacyTarget, id string) (string, error) {
		return f.files.ResolveLegacyLink(ctx, target, id, ip)
	}
	notFound := func(what string, target LegacyTarget, id string) {
		t.Helper()
		if got, err := resolve(target, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %q, %v, want not found", what, got, err)
		}
	}
	forwards := func(what string, target LegacyTarget, id, want string) {
		t.Helper()
		if got, err := resolve(target, id); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", what, got, err, want)
		}
	}

	notFound("forwarding off by default", LegacyToPage, "Doc")
	f.setSetting(t, settings.CompatEnabled, "true")
	page := "https://files.example.org/share/s/" + f.share
	forwards("download page", LegacyToPage, "Doc", page)
	forwards("direct download", LegacyToDownload, "Doc", "https://files.example.org/share/dl/"+f.share)
	forwards("hotlink", LegacyToHotlink, "Pic", f.image)
	forwards("ID of one character", LegacyToPage, legacyOne, page)
	forwards("ID of 128 characters", LegacyToPage, legacyLong, page)
	notFound("ID in another case", LegacyToPage, "doc")
	notFound("download ID as a hotlink", LegacyToHotlink, "Doc")
	notFound("unknown ID", LegacyToPage, "Nothing")

	// IDs out of the form are refused without reading the database: with
	// the table out of the way, a lookup would fail.
	if _, err := f.db.Exec(`ALTER TABLE legacy_links RENAME TO legacy_links_hidden`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{legacyLong + "A", "a/b", "a b", "a%41", "\u00e9", "a\x00", ".", "..", ""} {
		notFound("ID out of the form "+id, LegacyToPage, id)
	}
	if _, err := resolve(LegacyToPage, "Doc"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("an ID of the form is looked up: %v", err)
	}
	if _, err := f.db.Exec(`ALTER TABLE legacy_links_hidden RENAME TO legacy_links`); err != nil {
		t.Fatal(err)
	}

	// A deleted file does not forward until it is restored.
	if err := f.files.DeleteFile(ctx, f.actor, f.doc.ID, ""); err != nil {
		t.Fatal(err)
	}
	notFound("deleted file", LegacyToPage, "Doc")
	if _, err := f.files.RestoreFile(ctx, f.actor, f.doc.ID); err != nil {
		t.Fatal(err)
	}
	forwards("restored file", LegacyToPage, "Doc", page)

	// Turning the forwarding off takes effect on the next request.
	f.setSetting(t, settings.CompatEnabled, "false")
	notFound("forwarding turned off", LegacyToPage, "Doc")
	f.setSetting(t, settings.CompatEnabled, "true")

	// A link whose file is gone does not forward.
	if err := models.ClearLegacyLinks(ctx, f.db, f.doc.ID, models.LegacyLinkDownload); err != nil {
		t.Fatal(err)
	}
	notFound("link without a file", LegacyToPage, "Doc")
}

func TestLegacyLinkMisses(t *testing.T) {
	f := newLegacyLinkFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.CompatEnabled, "true")
	ip := netip.MustParseAddr("2001:db8::1")
	neighbour := netip.MustParseAddr("2001:db8::ffff")
	// More than 30 unknown tokens within a minute block the IP (its /64 for
	// IPv6) for 5 minutes; a forwarded link is not counted.
	for i := range 30 {
		addr := ip
		if i%2 == 1 {
			addr = neighbour
		}
		if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "Missing", addr); !errors.Is(err, ErrNotFound) {
			t.Fatalf("miss %d = %v", i, err)
		}
		if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "Doc", ip); err != nil {
			t.Fatalf("forward after miss %d = %v", i, err)
		}
	}
	if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "..", ip); !errors.Is(err, ErrNotFound) {
		t.Fatalf("31st miss = %v", err)
	}
	for _, id := range []string{"Doc", "Missing"} {
		_, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, id, neighbour)
		var se *Error
		if !errors.As(err, &se) || se.Code != CodeRateLimited || se.RetryAfter != 300 {
			t.Errorf("%s while blocked = %v", id, err)
		}
	}
	// The block covers the other public routes.
	if _, err := f.files.SharePage(ctx, PublicRequest{Token: f.share, IP: ip}); errCode(err) != CodeRateLimited {
		t.Errorf("download page while blocked = %v", err)
	}
	f.clock.t = f.clock.t.Add(5*time.Minute + time.Second)
	if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "Doc", ip); err != nil {
		t.Errorf("after the block = %v", err)
	}
}

func TestLegacyLinksDetached(t *testing.T) {
	f := newLegacyLinkFixture(t)
	ctx := context.Background()
	f.setSetting(t, settings.CompatEnabled, "true")
	ip := netip.MustParseAddr("198.51.100.8")
	detached := func(what string, kind, id string) {
		t.Helper()
		link, err := models.GetLegacyLink(ctx, f.db, kind, id)
		if err != nil || link.FileID != nil {
			t.Errorf("%s: link %+v, %v", what, link, err)
		}
		target := LegacyToPage
		if kind == models.LegacyLinkHotlink {
			target = LegacyToHotlink
		}
		if _, err := f.files.ResolveLegacyLink(ctx, target, id, ip); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: resolve = %v", what, err)
		}
	}

	// Issuing the hotlink again stops the imported hotlink only.
	if _, err := f.files.RegenerateLinks(ctx, f.actor, f.pic.ID, RegenerateLinks{Share: Value(false), Hotlink: Value(true)}); err != nil {
		t.Fatal(err)
	}
	detached("hotlink issued again", models.LegacyLinkHotlink, "Pic")
	if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "Pic", ip); err != nil {
		t.Errorf("download link after a new hotlink = %v", err)
	}
	// Issuing the share link again stops the imported download links.
	if _, err := f.files.RegenerateLinks(ctx, f.actor, f.doc.ID, RegenerateLinks{}); err != nil {
		t.Fatal(err)
	}
	detached("share link issued again", models.LegacyLinkDownload, "Doc")
	detached("share link issued again", models.LegacyLinkDownload, legacyOne)

	// A hotlink that stops meeting its conditions takes the imported
	// hotlinks with it, and a new hotlink does not bring them back.
	other := f.upload(t, f.actor, "q.png", pngContent(t), UploadOptions{})
	if _, err := f.files.CreateHotlink(ctx, f.actor, other.ID); err != nil {
		t.Fatal(err)
	}
	addLegacyLink(t, f.filesFixture, models.LegacyLinkHotlink, "Other", other.ID)
	if _, err := f.files.ResolveLegacyLink(ctx, LegacyToHotlink, "Other", ip); err != nil {
		t.Fatalf("hotlink = %v", err)
	}
	if _, err := f.files.UpdateFile(ctx, f.actor, other.ID, FileUpdate{Password: Value("blue harbor lantern 42")}, ""); err != nil {
		t.Fatal(err)
	}
	detached("password set", models.LegacyLinkHotlink, "Other")
	if _, err := f.files.UpdateFile(ctx, f.actor, other.ID, FileUpdate{Password: Null[string]()}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.CreateHotlink(ctx, f.actor, other.ID); err != nil {
		t.Fatal(err)
	}
	detached("new hotlink", models.LegacyLinkHotlink, "Other")

	// Removing the hotlink detaches its imported hotlinks.
	addLegacyLink(t, f.filesFixture, models.LegacyLinkHotlink, "Again", other.ID)
	if err := f.files.DeleteHotlink(ctx, f.actor, other.ID); err != nil {
		t.Fatal(err)
	}
	detached("hotlink removed", models.LegacyLinkHotlink, "Again")
}

// legacyPasswordVector is a hash of testdata/legacy_password_vectors.json.
type legacyPasswordVector struct {
	Name       string  `json:"name"`
	Password   string  `json:"password"`
	LegacySalt string  `json:"legacy_salt"`
	Encoded    string  `json:"encoded"`
	Normalized *string `json:"normalized"`
}

// loadLegacyPasswordVector returns the hash named name of the shared test
// data.
func loadLegacyPasswordVector(t *testing.T, name string) legacyPasswordVector {
	t.Helper()
	raw, err := os.ReadFile("../../../testdata/legacy_password_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hashes []legacyPasswordVector `json:"hashes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, h := range doc.Hashes {
		if h.Name == name {
			return h
		}
	}
	t.Fatalf("no legacy password vector %q", name)
	return legacyPasswordVector{}
}

func TestLegacyPasswordUnlock(t *testing.T) {
	f := newFilesFixture(t)
	ctx := context.Background()
	f.files.passwords = security.NewPasswordPool(security.Argon2Params{Memory: 64, Time: 1, Threads: 1}, 2, time.Second)
	actor := f.session(t, f.addUser(t, "user@example.test", models.RoleUser))
	v := loadLegacyPasswordVector(t, "fullwidth")
	if v.Normalized == nil || *v.Normalized == v.Password {
		t.Fatalf("vector %+v does not change under NFKC", v)
	}
	file := f.upload(t, actor, "secret.txt", "secret", UploadOptions{Password: Value("temporary password"),
		DownloadsRemaining: Value[int64](1)})
	if _, err := f.db.Exec(`UPDATE files SET password_hash = ? WHERE id = ?`, v.Encoded, file.ID); err != nil {
		t.Fatal(err)
	}
	before := mustFile(t, f, file.ID)
	req := PublicRequest{Token: *before.ShareToken, IP: netip.MustParseAddr("198.51.100.9")}
	unlock := func(password string) error {
		_, err := f.files.UnlockShare(ctx, req, password)
		return err
	}

	// Without the legacy salt nothing matches.
	if err := unlock(v.Password); !errors.Is(err, ErrPasswordIncorrect) {
		t.Errorf("without the legacy salt = %v", err)
	}
	sealed, err := f.files.keyring.SealSetting(settings.CompatLegacyPasswordSalt, []byte(v.LegacySalt))
	if err != nil {
		t.Fatal(err)
	}
	f.setSetting(t, settings.CompatLegacyPasswordSalt, sealed)
	// The legacy hash takes the password as received, not its NFKC form.
	if err := unlock(*v.Normalized); !errors.Is(err, ErrPasswordIncorrect) {
		t.Errorf("NFKC form against the legacy hash = %v", err)
	}
	if err := unlock(v.Password + "x"); !errors.Is(err, ErrPasswordIncorrect) {
		t.Errorf("wrong password = %v", err)
	}
	if hash := mustFile(t, f, file.ID).PasswordHash; hash == nil || *hash != v.Encoded {
		t.Fatalf("hash after failures = %v", hash)
	}

	out, err := f.files.UnlockShare(ctx, req, v.Password)
	if err != nil {
		t.Fatal(err)
	}
	after := mustFile(t, f, file.ID)
	if after.PasswordHash == nil || !strings.HasPrefix(*after.PasswordHash, "$argon2id$") ||
		after.PasswordVersion != before.PasswordVersion || after.RowVersion != before.RowVersion || after.UpdatedAt != before.UpdatedAt {
		t.Errorf("after the match: hash %v, version %d (was %d), row version %d (was %d)", after.PasswordHash,
			after.PasswordVersion, before.PasswordVersion, after.RowVersion, before.RowVersion)
	}
	// The unlock token opens the download, whose limit applies.
	req.Unlock = out.UnlockToken
	d, err := f.files.DownloadShare(ctx, req)
	if err != nil {
		t.Fatalf("download with the unlock token = %v", err)
	}
	d.Finish(d.File.SizeBytes, true)
	d.Close()
	if _, err := f.files.DownloadShare(ctx, req); !errors.Is(err, ErrNotFound) {
		t.Errorf("download beyond the limit = %v", err)
	}
	if n := mustFile(t, f, file.ID).DownloadsRemaining; n == nil || *n != 0 {
		t.Errorf("downloads remaining = %v", n)
	}

	// The Argon2id hash takes the NFKC form of the password.
	if _, err := f.files.UpdateFile(ctx, actor, file.ID, FileUpdate{DownloadsRemaining: Value[int64](3)}, ""); err != nil {
		t.Fatal(err)
	}
	req.Unlock = ""
	for _, password := range []string{v.Password, *v.Normalized} {
		if err := unlock(password); err != nil {
			t.Errorf("%q after the replacement = %v", password, err)
		}
	}
}

func TestCompatOperations(t *testing.T) {
	f := newLegacyLinkFixture(t)
	ctx := context.Background()
	compat := NewCompat(f.users)
	if _, _, err := compat.SetEnabled(ctx, f.actor, true); errCode(err) != CodeForbidden {
		t.Errorf("enable by a user = %v", err)
	}
	if _, err := compat.Links(ctx, f.actor, ""); errCode(err) != CodeForbidden {
		t.Errorf("links of a user = %v", err)
	}
	status, err := compat.Status(ctx, LocalActor())
	want := CompatLinkCounts{Download: 4, Hotlink: 1}
	if err != nil || status.Enabled || status.Links == nil || *status.Links != want {
		t.Errorf("status = %+v, %v", status, err)
	}

	status, changed, err := compat.SetEnabled(ctx, LocalActor(), true)
	if err != nil || !changed || !status.Enabled {
		t.Fatalf("enable = %+v %v %v", status, changed, err)
	}
	if _, err := f.files.ResolveLegacyLink(ctx, LegacyToPage, "Doc", netip.MustParseAddr("198.51.100.10")); err != nil {
		t.Errorf("forward after enable = %v", err)
	}
	if _, changed, err := compat.SetEnabled(ctx, LocalActor(), true); err != nil || changed {
		t.Errorf("enable again = %v %v", changed, err)
	}
	if status, changed, err := compat.SetEnabled(ctx, LocalActor(), false); err != nil || !changed || status.Enabled {
		t.Errorf("disable = %+v %v %v", status, changed, err)
	}
	snap, err := settings.Load(ctx, f.db)
	if err != nil || snap.Bool(settings.CompatEnabled) || snap.Revision() != 2 {
		t.Errorf("settings after the changes: revision %d, %v", snap.Revision(), err)
	}
	if n, m := len(f.actionsOf(t, ActionCompatEnable)), len(f.actionsOf(t, ActionCompatDisable)); n != 1 || m != 1 {
		t.Errorf("audit rows: %d enable, %d disable", n, m)
	}

	if err := models.ClearLegacyLinks(ctx, f.db, f.pic.ID, models.LegacyLinkHotlink); err != nil {
		t.Fatal(err)
	}
	links, err := compat.Links(ctx, LocalActor(), models.LegacyLinkHotlink)
	if err != nil || len(links.Items) != 1 || links.Items[0].LegacyID != "Pic" || links.Items[0].FileID != nil ||
		links.Items[0].ImportedAt.Time().Unix() != 1 {
		t.Errorf("hotlinks = %+v, %v", links, err)
	}
	all, err := compat.Links(ctx, LocalActor(), "")
	if err != nil || len(all.Items) != 5 || all.Items[0].Kind != models.LegacyLinkDownload || all.Items[0].LegacyID != legacyLong {
		t.Errorf("all links = %+v, %v", all, err)
	}
	if status, err := compat.Status(ctx, LocalActor()); err != nil || status.Links.Detached != 1 {
		t.Errorf("status after detaching = %+v, %v", status, err)
	}
}
