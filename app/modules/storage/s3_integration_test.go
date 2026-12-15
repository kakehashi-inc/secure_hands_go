//go:build s3integration

package storage

import (
	"bytes"
	"context"
	"flag"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"secure_hands/app/modules/storage/s3gateway"
)

// The S3 service of TestIntegrationService.
var (
	serviceEndpoint   = flag.String("s3-endpoint", "", "endpoint of the S3 service (empty for AWS)")
	serviceRegion     = flag.String("s3-region", "", "region of the S3 service")
	serviceBucket     = flag.String("s3-bucket", "", "bucket of the S3 service")
	servicePrefix     = flag.String("s3-prefix", "", "prefix in the bucket that nothing else uses")
	serviceAccessKey  = flag.String("s3-access-key-id", "", "access key ID (empty for the default credentials)")
	serviceSecretFile = flag.String("s3-secret-file", "", "file whose first line is the secret access key")
	servicePathStyle  = flag.Bool("s3-path-style", false, "path-style addressing (default: with an endpoint)")
	serviceAllowHTTP  = flag.Bool("s3-allow-http", false, "allow an http endpoint")
	serviceCAFile     = flag.String("s3-ca-file", "", "PEM file of the CA certificates of the endpoint")
)

// TestIntegrationVersitygw runs every S3 operation of the storage against
// versitygw over http and over https (with a CA file), with the checksums
// when_required and when_supported: PutObject, ranged GetObject, a
// multipart upload of three parts completed, another aborted, the
// listings, DeleteObject, a presigned GET and the full connection check.
func TestIntegrationVersitygw(t *testing.T) {
	plain := s3gateway.Start(t, "", "")
	certFile, keyFile := s3gateway.Certificate(t)
	secure := s3gateway.Start(t, certFile, keyFile)
	for _, c := range []struct {
		name, endpoint, caFile string
	}{{"http", plain, ""}, {"https", secure, certFile}} {
		for _, checksum := range []string{ChecksumWhenRequired, ChecksumWhenSupported} {
			t.Run(c.name+"/"+checksum, func(t *testing.T) {
				in := S3Input{Endpoint: &c.endpoint, AllowHTTP: ptr(c.caFile == ""), Bucket: ptr("bkt"),
					Prefix: ptr(checksum + "/"), Region: ptr("us-east-1"), AccessKeyID: ptr(s3gateway.AccessKey),
					CAFile: &c.caFile, Checksum: &checksum}
				loc, problems := NormalizeS3Location(in)
				opts, more := NormalizeS3Options(in, S3Options{}, loc)
				if problems = append(problems, more...); len(problems) > 0 {
					t.Fatal(problems)
				}
				s := openS3(t, S3Config{Location: loc, Options: opts, Secret: s3gateway.Secret})
				integrationOperations(t, s)
			})
		}
	}
}

// TestIntegrationService runs the operations of TestIntegrationVersitygw
// against the S3 service given by the -s3-* flags, below
// <prefix><checksum>/ for each checksum. It is skipped without -s3-bucket.
// Nothing else may use the prefix.
func TestIntegrationService(t *testing.T) {
	if *serviceBucket == "" {
		t.Skip("give -s3-bucket and the other -s3-* flags to run against an S3 service")
	}
	if strings.Trim(*servicePrefix, "/") == "" {
		t.Fatal("give -s3-prefix: the test lists and deletes the objects below it")
	}
	var pathStyle *bool
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "s3-path-style" {
			pathStyle = servicePathStyle
		}
	})
	var secret string
	if *serviceSecretFile != "" {
		data, err := os.ReadFile(*serviceSecretFile)
		if err != nil {
			t.Fatal(err)
		}
		line, _, _ := strings.Cut(string(data), "\n")
		secret = strings.TrimSuffix(line, "\r")
	}
	for _, checksum := range []string{ChecksumWhenRequired, ChecksumWhenSupported} {
		t.Run(checksum, func(t *testing.T) {
			prefix := strings.TrimSuffix(*servicePrefix, "/") + "/" + checksum + "/"
			in := S3Input{Endpoint: serviceEndpoint, AllowHTTP: serviceAllowHTTP, Bucket: serviceBucket,
				Prefix: &prefix, Region: serviceRegion, PathStyle: pathStyle, AccessKeyID: serviceAccessKey,
				CAFile: serviceCAFile, Checksum: &checksum}
			loc, problems := NormalizeS3Location(in)
			opts, more := NormalizeS3Options(in, S3Options{}, loc)
			if problems = append(problems, more...); len(problems) > 0 {
				t.Fatal(problems)
			}
			integrationOperations(t, openS3(t, S3Config{Location: loc, Options: opts, Secret: secret}))
		})
	}
}

// integrationOperations runs the operations of the storage on s, then the
// connection check, and makes sure that nothing is left below the prefix.
func integrationOperations(t *testing.T, s *S3) {
	t.Helper()
	storageOperations(t, s)
	steps, ok := s.Check(context.Background())
	if !ok || len(steps) != 7 {
		t.Errorf("connection check = %v %+v", ok, steps)
	}
	names := 0
	if err := s.ListObjects(context.Background(), func(ObjectInfo) error { names++; return nil }); err != nil || names != 0 {
		t.Errorf("objects left: %d, %v", names, err)
	}
}

// storageOperations runs the operations of the storage on s and leaves
// nothing behind.
func storageOperations(t *testing.T, s *S3) {
	t.Helper()
	ctx := context.Background()
	key, _ := NewObjectKey()
	content := randomBytes(t, 300_000)
	if err := s.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("Put: %v", err)
	}
	obj, err := s.Open(ctx, key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	part := make([]byte, 1000)
	if _, err := obj.ReadAt(part, 123_456); err != nil || !bytes.Equal(part, content[123_456:124_456]) {
		t.Errorf("ranged read: %v", err)
	}
	_ = obj.Close()

	// Multipart: three parts completed.
	big := randomBytes(t, 2*MinPartBytes+1024)
	id, err := s.CreateMultipart(ctx, key)
	if err != nil {
		t.Fatalf("CreateMultipart: %v", err)
	}
	var etags []string
	for i, off := range []int{0, MinPartBytes, 2 * MinPartBytes} {
		end := min(off+MinPartBytes, len(big))
		etag, err := s.UploadPart(ctx, key, id, int32(i+1), bytes.NewReader(big[off:end]), int64(end-off))
		if err != nil {
			t.Fatalf("UploadPart %d: %v", i+1, err)
		}
		etags = append(etags, etag)
	}
	if err := s.CompleteMultipart(ctx, key, id, etags); err != nil {
		t.Fatalf("CompleteMultipart: %v", err)
	}
	if size, err := s.Size(ctx, key); err != nil || size != int64(len(big)) {
		t.Errorf("size after completion = %d, %v", size, err)
	}
	obj, err = s.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(obj)
	_ = obj.Close()
	if err != nil || !bytes.Equal(got, big) {
		t.Errorf("multipart object read %d bytes, %v", len(got), err)
	}

	// Multipart: one aborted, listed while it is in progress.
	other, _ := NewObjectKey()
	abortID, err := s.CreateMultipart(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadPart(ctx, other, abortID, 1, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	var listed MultipartInfo
	err = s.ListMultiparts(ctx, func(m MultipartInfo) error {
		if m.UploadID == abortID {
			listed = m
		}
		return nil
	})
	if err != nil || listed.Key != other || listed.Initiated.IsZero() {
		t.Errorf("ListMultiparts = %v, listed %+v", err, listed)
	}
	if err := s.AbortMultipart(ctx, other, abortID); err != nil {
		t.Fatalf("AbortMultipart: %v", err)
	}
	if err := s.AbortMultipart(ctx, other, abortID); err != nil {
		t.Errorf("AbortMultipart of an aborted upload: %v", err)
	}
	if err := s.AbortMultipartByName(ctx, listed.Name, abortID); err != nil {
		t.Errorf("AbortMultipartByName of an aborted upload: %v", err)
	}

	// Presigned GET.
	url, err := s.PresignGet(ctx, key, `attachment; filename*=UTF-8''r%C3%A9sum%C3%A9.bin`)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: s.transport}).Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, big) ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") ||
		resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("presigned GET = %d, %d bytes, %q", resp.StatusCode, len(body), resp.Header)
	}

	names := 0
	if err := s.ListObjects(ctx, func(o ObjectInfo) error {
		names++
		if o.Key != key || o.Size != int64(len(big)) || o.Modified.IsZero() {
			t.Errorf("listed %+v", o)
		}
		return nil
	}); err != nil || names != 1 {
		t.Errorf("ListObjects = %d, %v", names, err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Exists(ctx, key); ok || err != nil {
		t.Errorf("Exists after Delete = %v, %v", ok, err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing object: %v", err)
	}
}
