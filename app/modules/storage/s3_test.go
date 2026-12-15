package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// ptr returns a pointer to v.
func ptr[T any](v T) *T { return &v }

func TestNormalizeS3Location(t *testing.T) {
	cases := []struct {
		in    S3Input
		want  S3Location
		field string
		rule  string
	}{
		{in: S3Input{Bucket: ptr("my-bucket")}, want: S3Location{Bucket: "my-bucket"}},
		{in: S3Input{Endpoint: ptr("HTTPS://S3.Example.ORG:443/"), Bucket: ptr("b.c"), Prefix: ptr("a/b")},
			want: S3Location{Endpoint: "https://s3.example.org", Bucket: "b.c", Prefix: "a/b/"}},
		{in: S3Input{Endpoint: ptr("http://127.0.0.1:7070"), AllowHTTP: ptr(true), Bucket: ptr("bkt"), Prefix: ptr("x/")},
			want: S3Location{Endpoint: "http://127.0.0.1:7070", AllowHTTP: true, Bucket: "bkt", Prefix: "x/"}},
		{in: S3Input{Endpoint: ptr("https://[::1]:9000"), Bucket: ptr("bkt")},
			want: S3Location{Endpoint: "https://[::1]:9000", Bucket: "bkt"}},
		{in: S3Input{}, field: "location.bucket", rule: RuleRequired},
		{in: S3Input{Bucket: ptr("Upper")}, field: "location.bucket", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("ab")}, field: "location.bucket", rule: RuleInvalidFormat},
		{in: S3Input{Endpoint: ptr("http://s3.example.org"), Bucket: ptr("bkt")}, field: "location.endpoint", rule: RuleNotAllowed},
		{in: S3Input{Endpoint: ptr("https://s3.example.org"), AllowHTTP: ptr(true), Bucket: ptr("bkt")},
			field: "location.allow_http", rule: RuleNotAllowed},
		{in: S3Input{AllowHTTP: ptr(true), Bucket: ptr("bkt")}, field: "location.allow_http", rule: RuleNotAllowed},
		{in: S3Input{Endpoint: ptr("https://s3.example.org/path"), Bucket: ptr("bkt")}, field: "location.endpoint", rule: RuleInvalidFormat},
		{in: S3Input{Endpoint: ptr("https://u:p@s3.example.org"), Bucket: ptr("bkt")}, field: "location.endpoint", rule: RuleInvalidFormat},
		{in: S3Input{Endpoint: ptr("https://s3.example.org?x=1"), Bucket: ptr("bkt")}, field: "location.endpoint", rule: RuleInvalidFormat},
		{in: S3Input{Endpoint: ptr("ftp://s3.example.org"), Bucket: ptr("bkt")}, field: "location.endpoint", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("bkt"), Prefix: ptr("/a")}, field: "location.prefix", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("bkt"), Prefix: ptr("a//b")}, field: "location.prefix", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("bkt"), Prefix: ptr("a/../b")}, field: "location.prefix", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("bkt"), Prefix: ptr("a b")}, field: "location.prefix", rule: RuleInvalidFormat},
		{in: S3Input{Bucket: ptr("bkt"), Prefix: ptr(strings.Repeat("a", 256))}, field: "location.prefix", rule: RuleTooLong},
	}
	for _, c := range cases {
		got, problems := NormalizeS3Location(c.in)
		if c.field == "" {
			if len(problems) > 0 || got != c.want {
				t.Errorf("%+v: got %+v %+v, want %+v", c.in, got, problems, c.want)
			}
			continue
		}
		if !slices.ContainsFunc(problems, func(p ConfigProblem) bool { return p.Field == c.field && p.Rule == c.rule }) {
			t.Errorf("%+v: problems %+v, want %s %s", c.in, problems, c.field, c.rule)
		}
	}
}

func TestNormalizeS3Options(t *testing.T) {
	aws := S3Location{Bucket: "bkt"}
	other := S3Location{Endpoint: "https://s3.example.org", Bucket: "bkt"}
	o, problems := NormalizeS3Options(S3Input{Region: ptr("us-east-1")}, S3Options{}, aws)
	if len(problems) > 0 || o != (S3Options{Region: "us-east-1", Delivery: DeliveryProxy, Checksum: ChecksumWhenRequired}) {
		t.Errorf("AWS defaults: %+v %+v", o, problems)
	}
	o, _ = NormalizeS3Options(S3Input{Region: ptr("auto")}, S3Options{}, other)
	if !o.PathStyle {
		t.Error("an endpoint does not default to the path style")
	}
	base := S3Options{Region: "r", PathStyle: false, Delivery: DeliveryRedirect, Checksum: ChecksumWhenSupported}
	o, _ = NormalizeS3Options(S3Input{AccessKeyID: ptr("AK")}, base, other)
	if o.PathStyle || o.Delivery != DeliveryRedirect || o.Checksum != ChecksumWhenSupported || o.AccessKeyID != "AK" {
		t.Errorf("an update does not keep the base: %+v", o)
	}
	for _, c := range []struct {
		in    S3Input
		field string
	}{
		{S3Input{}, "options.region"},
		{S3Input{Region: ptr("a b")}, "options.region"},
		{S3Input{Region: ptr("r"), Delivery: ptr("direct")}, "options.delivery"},
		{S3Input{Region: ptr("r"), Checksum: ptr("always")}, "options.checksum"},
		{S3Input{Region: ptr("r"), CAFile: ptr("ca.pem")}, "options.ca_file"},
		{S3Input{Region: ptr("r"), AccessKeyID: ptr("a\tb")}, "options.access_key_id"},
	} {
		if _, problems := NormalizeS3Options(c.in, S3Options{}, aws); len(problems) != 1 || problems[0].Field != c.field {
			t.Errorf("%+v: %+v, want %s", c.in, problems, c.field)
		}
	}
	if p := CheckS3Secret(S3Options{AccessKeyID: "AK"}, ""); len(p) != 1 || p[0].Field != "secret" {
		t.Errorf("key ID without secret: %+v", p)
	}
	if p := CheckS3Secret(S3Options{}, "s"); len(p) != 1 || p[0].Field != "options.access_key_id" {
		t.Errorf("secret without key ID: %+v", p)
	}
	if p := CheckS3Secret(S3Options{AccessKeyID: "AK"}, "s\n"); len(p) != 1 || p[0].Rule != RuleInvalidFormat {
		t.Errorf("secret with a control character: %+v", p)
	}
	if p := CheckS3Secret(S3Options{}, ""); p != nil {
		t.Errorf("standard credentials: %+v", p)
	}
}

func TestNested(t *testing.T) {
	a := S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "x/"}
	for _, c := range []struct {
		b    S3Location
		want bool
	}{
		{S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "x/y/"}, true},
		{S3Location{Endpoint: "https://e", Bucket: "b", Prefix: ""}, true},
		{S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "x/"}, false},
		{S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "xy/"}, false},
		{S3Location{Endpoint: "https://e", Bucket: "c", Prefix: "x/y/"}, false},
	} {
		if got := Nested(a, c.b); got != c.want {
			t.Errorf("Nested(%+v, %+v) = %v", a, c.b, got)
		}
	}
}

func TestOverlapsAtOtherEndpoint(t *testing.T) {
	a := S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "x/"}
	for _, c := range []struct {
		b    S3Location
		want bool
	}{
		{S3Location{Endpoint: "http://e", AllowHTTP: true, Bucket: "b", Prefix: "x/"}, true},
		{S3Location{Endpoint: "", Bucket: "b", Prefix: "x/y/"}, true},
		{S3Location{Endpoint: "https://f", Bucket: "b", Prefix: ""}, true},
		{S3Location{Endpoint: "https://e", Bucket: "b", Prefix: "x/"}, false},
		{S3Location{Endpoint: "https://f", Bucket: "b", Prefix: "xy/"}, false},
		{S3Location{Endpoint: "https://f", Bucket: "c", Prefix: "x/"}, false},
	} {
		if got := OverlapsAtOtherEndpoint(a, c.b); got != c.want {
			t.Errorf("OverlapsAtOtherEndpoint(%+v, %+v) = %v", a, c.b, got)
		}
	}
}

// newFakeS3 starts gofakes3 with the bucket "bkt" and returns its
// configuration with prefix and checksum.
func newFakeS3(t *testing.T, prefix, checksum string) S3Config {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	loc, problems := NormalizeS3Location(S3Input{Endpoint: &srv.URL, AllowHTTP: ptr(true), Bucket: ptr("bkt"), Prefix: &prefix})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	opts, problems := NormalizeS3Options(S3Input{Region: ptr("us-east-1"), AccessKeyID: ptr("AKID"), Checksum: &checksum},
		S3Options{}, loc)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	return S3Config{Location: loc, Options: opts, Secret: "secret"}
}

// openS3 returns the backend of cfg.
func openS3(t *testing.T, cfg S3Config) *S3 {
	t.Helper()
	s, err := NewS3(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// randomBytes returns n random bytes.
func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestS3Objects(t *testing.T) {
	for _, checksum := range []string{ChecksumWhenRequired, ChecksumWhenSupported} {
		t.Run(checksum, func(t *testing.T) {
			ctx := context.Background()
			s := openS3(t, newFakeS3(t, "data/", checksum))
			key, _ := NewObjectKey()
			if _, err := s.Open(ctx, key); !errors.Is(err, ErrNotExist) {
				t.Fatalf("Open of a missing object: %v", err)
			}
			content := randomBytes(t, 300_000)
			if err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.Exists(ctx, key); !ok || err != nil {
				t.Fatalf("Exists = %v, %v", ok, err)
			}
			obj, err := s.Open(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Size() != int64(len(content)) {
				t.Fatalf("Size = %d", obj.Size())
			}
			all, err := io.ReadAll(obj)
			if err != nil || !bytes.Equal(all, content) {
				t.Fatalf("Read: %v", err)
			}
			for range 20 {
				off, _ := rand.Int(rand.Reader, big.NewInt(int64(len(content))))
				n, _ := rand.Int(rand.Reader, big.NewInt(70_000))
				o := off.Int64()
				buf := make([]byte, n.Int64()+1)
				got, err := obj.ReadAt(buf, o)
				want := content[o:min(int64(len(content)), o+int64(len(buf)))]
				if got != len(want) || !bytes.Equal(buf[:got], want) || (got < len(buf)) != (err == io.EOF) {
					t.Fatalf("ReadAt(%d, %d) = %d, %v", len(buf), o, got, err)
				}
			}
			if n, err := obj.ReadAt(make([]byte, 1), int64(len(content))); n != 0 || err != io.EOF {
				t.Errorf("ReadAt at the end = %d, %v", n, err)
			}
			_ = obj.Close()

			var names []ObjectInfo
			if err := s.ListObjects(ctx, func(o ObjectInfo) error { names = append(names, o); return nil }); err != nil {
				t.Fatal(err)
			}
			if len(names) != 1 || names[0].Key != key || names[0].Name != "data/"+ObjectPath(key) ||
				names[0].Size != int64(len(content)) {
				t.Errorf("ListObjects = %+v", names)
			}
			if err := s.Delete(ctx, key); err != nil {
				t.Fatal(err)
			}
			if err := s.Delete(ctx, key); err != nil {
				t.Errorf("Delete of a missing object: %v", err)
			}
			if ok, err := s.Exists(ctx, key); ok || err != nil {
				t.Errorf("Exists after Delete = %v, %v", ok, err)
			}
		})
	}
}

func TestS3Multipart(t *testing.T) {
	for _, checksum := range []string{ChecksumWhenRequired, ChecksumWhenSupported} {
		t.Run(checksum, func(t *testing.T) {
			ctx := context.Background()
			s := openS3(t, newFakeS3(t, "", checksum))
			key, _ := NewObjectKey()
			id, err := s.CreateMultipart(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			parts := [][]byte{randomBytes(t, MinPartBytes), randomBytes(t, MinPartBytes), randomBytes(t, 1234)}
			var etags []string
			for i, p := range parts {
				etag, err := s.UploadPart(ctx, key, id, int32(i+1), bytes.NewReader(p), int64(len(p)))
				if err != nil {
					t.Fatal(err)
				}
				etags = append(etags, etag)
			}
			var uploads []MultipartInfo
			if err := s.ListMultiparts(ctx, func(m MultipartInfo) error { uploads = append(uploads, m); return nil }); err != nil {
				t.Fatal(err)
			}
			if len(uploads) != 1 || uploads[0].Key != key || uploads[0].UploadID != id {
				t.Errorf("ListMultiparts = %+v", uploads)
			}
			if err := s.CompleteMultipart(ctx, key, id, etags); err != nil {
				t.Fatal(err)
			}
			obj, err := s.Open(ctx, key)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(obj)
			_ = obj.Close()
			if err != nil || !bytes.Equal(got, bytes.Join(parts, nil)) {
				t.Fatalf("the completed object differs (%v)", err)
			}

			other, _ := NewObjectKey()
			id2, err := s.CreateMultipart(ctx, other)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AbortMultipart(ctx, other, id2); err != nil {
				t.Fatal(err)
			}
			if err := s.AbortMultipart(ctx, other, id2); err != nil {
				t.Errorf("a second abort: %v", err)
			}
			if ok, _ := s.Exists(ctx, other); ok {
				t.Error("an aborted upload left an object")
			}
		})
	}
}

func TestS3Presign(t *testing.T) {
	ctx := context.Background()
	s := openS3(t, newFakeS3(t, "p/", ChecksumWhenRequired))
	key, _ := NewObjectKey()
	content := []byte("presigned content")
	if err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	u, err := s.PresignGet(ctx, key, `attachment; filename*=UTF-8''a.txt`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "X-Amz-Expires=60") || !strings.Contains(u, "response-content-disposition=") ||
		!strings.Contains(u, "response-content-type=application%2Foctet-stream") {
		t.Errorf("presigned URL %s", u)
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, content) {
		t.Errorf("GET of the presigned URL: %d %q", resp.StatusCode, got)
	}
}

func TestS3Check(t *testing.T) {
	ctx := context.Background()
	cfg := newFakeS3(t, "c/", ChecksumWhenRequired)
	s := openS3(t, cfg)
	results, ok := s.Check(ctx)
	if !ok || len(results) != 7 {
		t.Fatalf("Check = %+v, %v", results, ok)
	}
	want := []string{CheckPutObject, CheckHeadObject, CheckGetObject, CheckMultipart, CheckList, CheckDelete, CheckHeadDeleted}
	for i, r := range results {
		if r.Step != want[i] || !r.OK {
			t.Errorf("step %d = %+v", i, r)
		}
	}
	left := 0
	_ = s.ListObjects(ctx, func(ObjectInfo) error { left++; return nil })
	_ = s.ListMultiparts(ctx, func(MultipartInfo) error { left++; return nil })
	if left != 0 {
		t.Errorf("the check left %d objects or uploads", left)
	}

	cfg.Location.Bucket = "missing"
	results, ok = openS3(t, cfg).Check(ctx)
	if ok || len(results) != 1 || results[0].Step != CheckPutObject || !strings.HasPrefix(results[0].Message, "NoSuchBucket") {
		t.Errorf("Check of a missing bucket = %+v", results)
	}
}

// TestS3CheckDenied answers every request with 403 and an error code: only
// an access denial (AccessDenied, or 403 without a code of its own) points
// to a permission.
func TestS3CheckDenied(t *testing.T) {
	ctx := context.Background()
	var code string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>`+code+`</Code><Message>refused</Message></Error>`)
		}
	}))
	t.Cleanup(srv.Close)
	cfg := S3Config{Location: S3Location{Endpoint: srv.URL, AllowHTTP: true, Bucket: "bkt"},
		Options: S3Options{Region: "r", PathStyle: true, AccessKeyID: "a", Delivery: DeliveryProxy, Checksum: ChecksumWhenRequired},
		Secret:  "s"}
	s := openS3(t, cfg)
	for _, c := range []struct{ code, want string }{
		{"AccessDenied", "AccessDenied: refused (check the permission s3:PutObject)"},
		{"SignatureDoesNotMatch", "SignatureDoesNotMatch: refused"},
		{"InvalidAccessKeyId", "InvalidAccessKeyId: refused"},
	} {
		code = c.code
		results, ok := s.Check(ctx)
		if ok || len(results) != 1 || results[0].Step != CheckPutObject || results[0].Message != c.want {
			t.Errorf("Check with %s = %+v", c.code, results)
		}
	}
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: ptr("bkt"), Key: ptr("k")})
	if !IsAccessDenied(err) {
		t.Errorf("HEAD refused with 403: IsAccessDenied(%v) = false", err)
	}
}

func TestS3Unavailable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	cfg := S3Config{Location: S3Location{Endpoint: "http://" + addr, AllowHTTP: true, Bucket: "bkt"},
		Options: S3Options{Region: "r", PathStyle: true, AccessKeyID: "a", Delivery: DeliveryProxy, Checksum: ChecksumWhenRequired},
		Secret:  "s"}
	s := openS3(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	key, _ := NewObjectKey()
	if _, err := s.Open(ctx, key); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Open = %v", err)
	}
	if err := s.Delete(ctx, key); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Delete = %v", err)
	}
	if _, err := s.CreateMultipart(ctx, key); !errors.Is(err, ErrUnavailable) {
		t.Errorf("CreateMultipart = %v", err)
	}
}

// TestS3TLS reaches gofakes3 over HTTPS with its certificate as the CA file,
// with both checksum modes (when_supported sends aws-chunked bodies with
// trailing checksums over TLS).
func TestS3TLS(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("bkt"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(gofakes3.New(backend).Server())
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshake at the end is expected
	srv.StartTLS()
	defer srv.Close()
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, checksum := range []string{ChecksumWhenRequired, ChecksumWhenSupported} {
		cfg := S3Config{Location: S3Location{Endpoint: srv.URL, Bucket: "bkt"},
			Options: S3Options{Region: "r", PathStyle: true, AccessKeyID: "a", CAFile: caFile, Delivery: DeliveryProxy,
				Checksum: checksum}, Secret: "s"}
		s := openS3(t, cfg)
		ctx := context.Background()
		key, _ := NewObjectKey()
		content := randomBytes(t, 100_000)
		if err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("%s: Put: %v", checksum, err)
		}
		id, err := s.CreateMultipart(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		etag, err := s.UploadPart(ctx, key, id, 1, bytes.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatalf("%s: UploadPart: %v", checksum, err)
		}
		if err := s.CompleteMultipart(ctx, key, id, []string{etag}); err != nil {
			t.Fatalf("%s: CompleteMultipart: %v", checksum, err)
		}
		obj, err := s.Open(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(obj)
		_ = obj.Close()
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("%s: the object differs (%v)", checksum, err)
		}
	}
	cfg := S3Config{Location: S3Location{Endpoint: srv.URL, Bucket: "bkt"},
		Options: S3Options{Region: "r", PathStyle: true, AccessKeyID: "a", Delivery: DeliveryProxy,
			Checksum: ChecksumWhenRequired}, Secret: "s"}
	key, _ := NewObjectKey()
	if _, err := openS3(t, cfg).Exists(context.Background(), key); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a certificate outside the CA file was trusted: %v", err)
	}
}

func TestLoadCAFile(t *testing.T) {
	cfg := S3Config{Location: S3Location{Bucket: "bkt"},
		Options: S3Options{Region: "r", AccessKeyID: "a", CAFile: t.TempDir() + "/missing.pem"}, Secret: "s"}
	if _, err := NewS3(context.Background(), cfg); err == nil {
		t.Error("a missing CA file was accepted")
	}
}
