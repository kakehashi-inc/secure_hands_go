package cli

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"secure_hands/app/modules"
	"secure_hands/app/modules/client"
	"secure_hands/app/modules/encryption"
	"secure_hands/app/modules/security"
	"secure_hands/app/modules/services"
)

// linkToken is a valid token of a file request link.
const linkToken = "abcdefghijklmnopqrstuvwxyz"

func TestRequestLink(t *testing.T) {
	for _, tc := range []struct {
		link, server string
	}{
		{"https://files.example.org/r/" + linkToken, "https://files.example.org"},
		{"https://Files.Example.org/share/r/" + strings.ToUpper(linkToken) + "/", "https://files.example.org/share"},
		{"http://127.0.0.1:8080/r/" + linkToken, "http://127.0.0.1:8080"},
	} {
		server, token, err := requestLink(tc.link)
		if err != nil {
			t.Errorf("%s: %v", tc.link, err)
			continue
		}
		if got := strings.ToLower(server.String()); got != tc.server || token != linkToken {
			t.Errorf("%s = %s %s", tc.link, got, token)
		}
	}
	for _, link := range []string{
		"files.example.org/r/" + linkToken,
		"ftp://files.example.org/r/" + linkToken,
		"https://files.example.org/s/" + linkToken,
		"https://files.example.org/r/" + linkToken + "?x=1",
		"https://files.example.org/r/" + linkToken + "#top",
		"https://files.example.org/r/short",
		"https://files.example.org/r/" + linkToken + "/more",
	} {
		if _, _, err := requestLink(link); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%s = %v, want an argument error", link, err)
		}
	}
}

func TestUploaderTokenFile(t *testing.T) {
	server, token, err := requestLink("https://files.example.org/r/" + linkToken)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "uploader.json")
	if f, err := readUploaderToken(path, server, token); err != nil || f != nil {
		t.Fatalf("missing file = %v %v", f, err)
	}
	uploader, _, err := security.NewPrefixedToken(security.UploaderTokenPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeUploaderToken(path, newUploaderToken(server, token, uploader)); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode of the file = %v %v", info.Mode(), err)
		}
	}
	got, err := readUploaderToken(path, server, token)
	if err != nil || got == nil || got.Token != uploader {
		t.Fatalf("read = %+v %v", got, err)
	}
	if err := writeUploaderToken(path, newUploaderToken(server, token, uploader)); modules.ExitCodeOf(err) != modules.ExitFileIO {
		t.Errorf("writing over the file = %v", err)
	}
	if key, err := got.fileKey(7, path); key != nil || err != nil {
		t.Errorf("key of a file without one = %v %v", key, err)
	}
	fileKey := bytes.Repeat([]byte{9}, encryption.E2EFileKeySize)
	if err := got.addKey(path, 7, fileKey); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode of the file with a key = %v %v", info.Mode(), err)
		}
	}
	again, err := readUploaderToken(path, server, token)
	if err != nil || again.Token != uploader {
		t.Fatalf("read with a key = %+v %v", again, err)
	}
	if key, err := again.fileKey(7, path); err != nil || !bytes.Equal(key, fileKey) {
		t.Errorf("kept key = %x %v", key, err)
	}
	again.Keys["8"] = "short"
	if _, err := again.fileKey(8, path); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("damaged key = %v", err)
	}
	other, otherToken, err := requestLink("https://files.example.org/r/" + strings.Repeat("a", len(linkToken)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readUploaderToken(path, other, otherToken); modules.ExitCodeOf(err) != modules.ExitArgument ||
		!strings.Contains(err.Error(), "another link") {
		t.Errorf("file of another link = %v", err)
	}
	elsewhere, _, err := requestLink("https://other.example.org/r/" + linkToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readUploaderToken(path, elsewhere, token); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("file of another site = %v", err)
	}
	garbage := filepath.Join(t.TempDir(), "garbage.json")
	for _, content := range []string{"not json", `{"version":2,"token":"` + uploader + `"}`, `{"version":1,"token":"shu_x"}`} {
		if err := os.WriteFile(garbage, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readUploaderToken(garbage, server, token); modules.ExitCodeOf(err) != modules.ExitArgument {
			t.Errorf("%s = %v", content, err)
		}
	}
}

func TestCommentArg(t *testing.T) {
	env := NewEnv(modules.OutputText, &bytes.Buffer{}, &bytes.Buffer{})
	text, file := "a comment", filepath.Join(t.TempDir(), "comment.txt")
	if _, err := commentArg(env, &text, &file); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("both = %v", err)
	}
	if got, err := commentArg(env, nil, nil); err != nil || got.Set {
		t.Errorf("neither = %+v %v", got, err)
	}
	if got, err := commentArg(env, &text, nil); err != nil || got.Value != text {
		t.Errorf("text = %+v %v", got, err)
	}
	if err := os.WriteFile(file, []byte("line one\r\nline two\r\n\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := commentArg(env, nil, &file); err != nil || got.Value != "line one\r\nline two\r\n" {
		t.Errorf("file = %q %v", got.Value, err)
	}
	env.Stdin = strings.NewReader("from the input\n")
	stdin := "-"
	if got, err := commentArg(env, nil, &stdin); err != nil || got.Value != "from the input" {
		t.Errorf("standard input = %q %v", got.Value, err)
	}
	if err := os.WriteFile(file, bytes.Repeat([]byte("x"), maxCommentFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := commentArg(env, nil, &file); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("large file = %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.txt")
	if _, err := commentArg(env, nil, &missing); modules.ExitCodeOf(err) != modules.ExitFileIO {
		t.Errorf("missing file = %v", err)
	}
}

func TestCommentCell(t *testing.T) {
	long := strings.Repeat("abcd ", 7) + "\nefghijklmnop"
	encrypted := "c2VhbGVk"
	for _, tc := range []struct {
		f    services.File
		want string
	}{
		{services.File{}, ""},
		{services.File{Comment: new("short\nnote")}, "short note"},
		{services.File{Comment: &long}, "abcd abcd abcd abcd abcd abcd abcd efghi\u2026"},
		{services.File{E2EComment: &encrypted}, "(encrypted)"},
	} {
		if got := commentCell(tc.f); got != tc.want {
			t.Errorf("commentCell(%+v) = %q, want %q", tc.f, got, tc.want)
		}
	}
}

func TestUploadRateLimited(t *testing.T) {
	long := &client.APIError{Status: http.StatusTooManyRequests, Code: services.CodeRateLimited, RetryAfter: maxRetryAfter + 1}
	err := uploadRateLimited(long)
	var exit *modules.ExitError
	if !errors.As(err, &exit) || exit.Code != modules.ExitExec ||
		exit.Message != "upload rate limit reached: retry after 61 seconds" {
		t.Errorf("long wait = %v", err)
	}
	short := &client.APIError{Status: http.StatusTooManyRequests, Code: services.CodeRateLimited, RetryAfter: maxRetryAfter}
	if err := uploadRateLimited(short); err != short {
		t.Errorf("short wait = %v", err)
	}
	other := &client.APIError{Status: http.StatusNotFound, Code: services.CodeNotFound}
	if err := uploadRateLimited(other); err != other {
		t.Errorf("other error = %v", err)
	}
}

func TestRequestMyFilesCheck(t *testing.T) {
	id, out := "3", "out.txt"
	for _, tc := range []struct {
		cmd RequestMyFilesCmd
		ok  bool
	}{
		{RequestMyFilesCmd{Action: myFilesList}, true},
		{RequestMyFilesCmd{Action: myFilesList, ID: &id}, false},
		{RequestMyFilesCmd{Action: myFilesDownload}, false},
		{RequestMyFilesCmd{Action: myFilesDownload, ID: &id, Output: &out, Force: true}, true},
		{RequestMyFilesCmd{Action: myFilesEdit, ID: &id, Name: &out}, true},
		{RequestMyFilesCmd{Action: myFilesEdit, ID: &id, Output: &out}, false},
		{RequestMyFilesCmd{Action: myFilesDelete, ID: &id, Yes: true}, true},
		{RequestMyFilesCmd{Action: myFilesRestore, ID: &id, Yes: true}, false},
		{RequestMyFilesCmd{Action: myFilesList, Name: &out}, false},
	} {
		err := tc.cmd.check()
		if tc.ok != (err == nil) || (err != nil && modules.ExitCodeOf(err) != modules.ExitArgument) {
			t.Errorf("check(%+v) = %v", tc.cmd, err)
		}
	}
}

func TestPublicRequestModeRules(t *testing.T) {
	link := "https://files.example.org/r/" + linkToken
	server := "https://files.example.org"
	toRequest := &FileUploadCmd{Request: ToRequestFlags{ToRequest: &link}}
	if err := CheckCommand(toRequest, ConnFlags{AllowHTTP: true}); err != nil {
		t.Errorf("file upload --to-request --allow-http = %v", err)
	}
	if err := CheckCommand(&FileUploadCmd{}, ConnFlags{AllowHTTP: true}); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("file upload --allow-http = %v", err)
	}
	if err := CheckCommand(&RequestMyFilesCmd{}, ConnFlags{Server: &server}); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("request my-files --server without --remote = %v", err)
	}
	if err := CheckCommand(&RequestMyFilesCmd{}, ConnFlags{AllowHTTP: true}); err != nil {
		t.Errorf("request my-files --allow-http = %v", err)
	}
	if err := CheckCommand(&RequestReissueLinksCmd{}, ConnFlags{Remote: true}); modules.ExitCodeOf(err) != modules.ExitArgument {
		t.Errorf("request reissue-links --remote = %v", err)
	}
}
