package storage

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// Limits of the S3 backend.
const (
	// PresignTTL is how long a presigned URL can be used.
	PresignTTL = 60 * time.Second
	// MinPartBytes is the smallest part of a multipart upload but the last.
	MinPartBytes = 5 << 20
	// MaxParts is the most parts of a multipart upload.
	MaxParts = 10000
	// s3HeaderTimeout bounds the wait for the response headers of one S3
	// request.
	s3HeaderTimeout = 60 * time.Second
	// maxCAFileBytes bounds the size of a CA file.
	maxCAFileBytes = 1 << 20
	// octetStream is the media type that a presigned URL answers with.
	octetStream = "application/octet-stream"
)

// S3 keeps the objects in a bucket of an S3-compatible service, at
// "<prefix><k[0:2]>/<k[2:4]>/<k>". Every failure to reach the service is
// ErrUnavailable; a missing object is ErrNotExist.
type S3 struct {
	client    *s3.Client
	presign   *s3.PresignClient
	transport *http.Transport
	loc       S3Location
	opts      S3Options
}

// NewS3 returns the backend of cfg, whose location and options are in
// stored form. The CA file of the options is read now; without an access
// key ID the standard AWS credential chain (environment, shared files,
// container and instance roles) supplies the credentials.
func NewS3(ctx context.Context, cfg S3Config) (*S3, error) {
	o := cfg.Options
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	tr.ResponseHeaderTimeout = s3HeaderTimeout
	if o.CAFile != "" {
		pool, err := loadCAFile(o.CAFile)
		if err != nil {
			return nil, err
		}
		tr.TLSClientConfig.RootCAs = pool
	}
	var creds aws.CredentialsProvider
	if o.AccessKeyID != "" {
		creds = credentials.NewStaticCredentialsProvider(o.AccessKeyID, cfg.Secret, "")
	} else {
		ac, err := config.LoadDefaultConfig(ctx, config.WithRegion(o.Region))
		if err != nil {
			return nil, fmt.Errorf("storage: cannot load the AWS credentials: %w", err)
		}
		creds = ac.Credentials
	}
	opts := s3.Options{
		Region:                     o.Region,
		Credentials:                creds,
		HTTPClient:                 &http.Client{Transport: tr},
		UsePathStyle:               o.PathStyle,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	if o.Checksum == ChecksumWhenSupported {
		opts.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenSupported
		opts.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenSupported
	}
	if cfg.Location.Endpoint != "" {
		opts.BaseEndpoint = aws.String(cfg.Location.Endpoint)
	}
	client := s3.New(opts)
	return &S3{client: client, presign: s3.NewPresignClient(client), transport: tr, loc: cfg.Location, opts: o}, nil
}

// loadCAFile returns the system CA certificates with those of the PEM file
// path added.
func loadCAFile(path string) (*x509.CertPool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("storage: cannot read the CA file: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCAFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("storage: cannot read the CA file: %w", err)
	}
	if len(data) > maxCAFileBytes {
		return nil, errors.New("storage: the CA file is larger than 1 MiB")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(data) {
		return nil, errors.New("storage: the CA file has no PEM certificate")
	}
	return pool, nil
}

// Close closes the idle connections to the service.
func (s *S3) Close() {
	s.transport.CloseIdleConnections()
}

// Location returns the location of the backend.
func (s *S3) Location() S3Location { return s.loc }

// Delivery returns how the objects are delivered: DeliveryProxy or
// DeliveryRedirect.
func (s *S3) Delivery() string { return s.opts.Delivery }

// name returns the S3 key of the object with key.
func (s *S3) name(key string) string {
	return s.loc.Prefix + ObjectPath(key)
}

// unavailableError is a failure to use the S3 service.
type unavailableError struct {
	op  string
	err error
}

func (e *unavailableError) Error() string { return "storage: S3 " + e.op + ": " + e.err.Error() }

func (e *unavailableError) Unwrap() error { return e.err }

func (e *unavailableError) Is(target error) bool { return target == ErrUnavailable }

// unavailable wraps the failure err of the operation op.
func unavailable(op string, err error) error {
	if err == nil {
		return nil
	}
	return &unavailableError{op: op, err: err}
}

// ErrorCode returns the S3 error code of err ("" when it has none).
func ErrorCode(err error) string {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		return ae.ErrorCode()
	}
	return ""
}

// IsAccessDenied reports whether err is a refusal of the S3 service for
// lack of permission: the error code AccessDenied, or the status 403 without
// an error code of its own (an answer without a body, such as the one of a
// HEAD request, has the code Forbidden). Other refusals with 403, such as
// SignatureDoesNotMatch and InvalidAccessKeyId, are not.
func IsAccessDenied(err error) bool {
	switch ErrorCode(err) {
	case "AccessDenied":
		return true
	case "", "Forbidden":
		return httpStatus(err) == http.StatusForbidden
	}
	return false
}

// httpStatus returns the HTTP status of the answer of err, 0 without one.
func httpStatus(err error) int {
	var re *awshttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

// isNotFound reports whether err says that the object does not exist (and
// not that the bucket does not).
func isNotFound(err error) bool {
	var nsk *types.NoSuchKey
	var nf *types.NotFound
	if errors.As(err, &nsk) || errors.As(err, &nf) {
		return true
	}
	return httpStatus(err) == http.StatusNotFound && ErrorCode(err) != "NoSuchBucket"
}

// isNoSuchUpload reports whether err says that the multipart upload does
// not exist (aborted or completed before).
func isNoSuchUpload(err error) bool {
	var nsu *types.NoSuchUpload
	return errors.As(err, &nsu) || ErrorCode(err) == "NoSuchUpload"
}

// stat returns the size of the object named name, or ErrNotExist.
func (s *S3) stat(ctx context.Context, name string) (int64, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.loc.Bucket, Key: &name})
	if err != nil {
		if isNotFound(err) {
			return 0, ErrNotExist
		}
		return 0, unavailable("HeadObject", err)
	}
	return aws.ToInt64(out.ContentLength), nil
}

// Open opens the object with key for reading: its size is read now, and the
// content is read with ranged GETs as it is needed, through ctx.
func (s *S3) Open(ctx context.Context, key string) (Object, error) {
	if !ValidObjectKey(key) {
		return nil, ErrNotExist
	}
	name := s.name(key)
	size, err := s.stat(ctx, name)
	if err != nil {
		return nil, err
	}
	return &s3Object{s: s, ctx: ctx, name: name, size: size}, nil
}

// Exists reports whether the object with key is present.
func (s *S3) Exists(ctx context.Context, key string) (bool, error) {
	if !ValidObjectKey(key) {
		return false, nil
	}
	_, err := s.stat(ctx, s.name(key))
	if errors.Is(err, ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Size returns the stored size of the object with key, or ErrNotExist.
func (s *S3) Size(ctx context.Context, key string) (int64, error) {
	if !ValidObjectKey(key) {
		return 0, ErrNotExist
	}
	return s.stat(ctx, s.name(key))
}

// Delete removes the object with key; a missing object is not an error.
func (s *S3) Delete(ctx context.Context, key string) error {
	if !ValidObjectKey(key) {
		return nil
	}
	name := s.name(key)
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.loc.Bucket, Key: &name})
	if err != nil && !isNotFound(err) {
		return unavailable("DeleteObject", err)
	}
	return nil
}

// Put stores the size bytes of body as the object with key. body is read
// from its start and may be read again for a retry.
func (s *S3) Put(ctx context.Context, key string, body io.ReadSeeker, size int64) error {
	if !ValidObjectKey(key) {
		return errors.New("storage: invalid object key")
	}
	name := s.name(key)
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.loc.Bucket, Key: &name, Body: body, ContentLength: aws.Int64(size),
	})
	return unavailable("PutObject", err)
}

// CreateMultipart starts a multipart upload of the object with key and
// returns its upload ID.
func (s *S3) CreateMultipart(ctx context.Context, key string) (string, error) {
	if !ValidObjectKey(key) {
		return "", errors.New("storage: invalid object key")
	}
	name := s.name(key)
	out, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.loc.Bucket, Key: &name})
	if err != nil {
		return "", unavailable("CreateMultipartUpload", err)
	}
	id := aws.ToString(out.UploadId)
	if id == "" {
		return "", unavailable("CreateMultipartUpload", errors.New("no upload ID in the answer"))
	}
	return id, nil
}

// UploadPart sends the size bytes of body as the part number (1 to
// MaxParts) of the multipart upload uploadID of the object with key, and
// returns the ETag of the part.
func (s *S3) UploadPart(ctx context.Context, key, uploadID string, number int32, body io.ReadSeeker, size int64) (string, error) {
	name := s.name(key)
	out, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: &s.loc.Bucket, Key: &name, UploadId: &uploadID, PartNumber: aws.Int32(number),
		Body: body, ContentLength: aws.Int64(size),
	})
	if err != nil {
		return "", unavailable("UploadPart", err)
	}
	etag := aws.ToString(out.ETag)
	if etag == "" {
		return "", unavailable("UploadPart", errors.New("no ETag in the answer"))
	}
	return etag, nil
}

// CompleteMultipart completes the multipart upload uploadID of the object
// with key from its parts, whose ETags etags gives in the order of the
// part numbers from 1.
func (s *S3) CompleteMultipart(ctx context.Context, key, uploadID string, etags []string) error {
	name := s.name(key)
	parts := make([]types.CompletedPart, len(etags))
	for i, e := range etags {
		parts[i] = types.CompletedPart{ETag: aws.String(e), PartNumber: aws.Int32(int32(i + 1))}
	}
	_, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &s.loc.Bucket, Key: &name, UploadId: &uploadID,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	return unavailable("CompleteMultipartUpload", err)
}

// AbortMultipart aborts the multipart upload uploadID of the object with
// key; an upload that does not exist is not an error.
func (s *S3) AbortMultipart(ctx context.Context, key, uploadID string) error {
	return s.abort(ctx, s.name(key), uploadID)
}

// abort aborts the multipart upload uploadID of the S3 key name.
func (s *S3) abort(ctx context.Context, name, uploadID string) error {
	_, err := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket: &s.loc.Bucket, Key: &name, UploadId: &uploadID,
	})
	if err != nil && !isNoSuchUpload(err) && !isNotFound(err) {
		return unavailable("AbortMultipartUpload", err)
	}
	return nil
}

// ObjectInfo is an object of a backend: its name (the S3 key, or the path
// below the data directory), the object key when the name has the form of
// an object ("" otherwise), its size and when it was last written.
type ObjectInfo struct {
	Name     string
	Key      string
	Size     int64
	Modified time.Time
}

// MultipartInfo is a multipart upload in progress below the prefix of the
// backend: its S3 key, the object key when the name has the form of an
// object ("" otherwise), its upload ID and when it started.
type MultipartInfo struct {
	Name      string
	Key       string
	UploadID  string
	Initiated time.Time
}

// keyOf returns the object key of the S3 key name, or "" when name is not
// "<prefix><k[0:2]>/<k[2:4]>/<k>".
func (s *S3) keyOf(name string) string {
	rest, ok := strings.CutPrefix(name, s.loc.Prefix)
	if !ok || len(rest) != 6+ObjectKeyLength {
		return ""
	}
	key := rest[6:]
	if !ValidObjectKey(key) || rest[:6] != ObjectPath(key)[:6] {
		return ""
	}
	return key
}

// ListObjects calls fn for every object below the prefix, in key order,
// until fn fails.
func (s *S3) ListObjects(ctx context.Context, fn func(ObjectInfo) error) error {
	p := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: &s.loc.Bucket, Prefix: &s.loc.Prefix})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return unavailable("ListObjectsV2", err)
		}
		for _, o := range page.Contents {
			name := aws.ToString(o.Key)
			info := ObjectInfo{Name: name, Key: s.keyOf(name), Size: aws.ToInt64(o.Size), Modified: aws.ToTime(o.LastModified)}
			if err := fn(info); err != nil {
				return err
			}
		}
	}
	return nil
}

// ListMultiparts calls fn for every multipart upload in progress below the
// prefix, until fn fails.
func (s *S3) ListMultiparts(ctx context.Context, fn func(MultipartInfo) error) error {
	in := &s3.ListMultipartUploadsInput{Bucket: &s.loc.Bucket, Prefix: &s.loc.Prefix}
	for {
		page, err := s.client.ListMultipartUploads(ctx, in)
		if err != nil {
			return unavailable("ListMultipartUploads", err)
		}
		for _, u := range page.Uploads {
			name := aws.ToString(u.Key)
			info := MultipartInfo{Name: name, Key: s.keyOf(name), UploadID: aws.ToString(u.UploadId),
				Initiated: aws.ToTime(u.Initiated)}
			if err := fn(info); err != nil {
				return err
			}
		}
		if !aws.ToBool(page.IsTruncated) || page.NextKeyMarker == nil {
			return nil
		}
		in.KeyMarker, in.UploadIdMarker = page.NextKeyMarker, page.NextUploadIdMarker
	}
}

// AbortMultipartByName aborts the multipart upload uploadID of the S3 key
// name, which must be below the prefix; an upload that does not exist is
// not an error.
func (s *S3) AbortMultipartByName(ctx context.Context, name, uploadID string) error {
	if !strings.HasPrefix(name, s.loc.Prefix) {
		return errors.New("storage: the key is outside the prefix")
	}
	return s.abort(ctx, name, uploadID)
}

// PresignGet returns a URL that GETs the object with key for PresignTTL,
// answering with the Content-Disposition disposition and the type
// application/octet-stream.
func (s *S3) PresignGet(ctx context.Context, key, disposition string) (string, error) {
	if !ValidObjectKey(key) {
		return "", ErrNotExist
	}
	name := s.name(key)
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.loc.Bucket, Key: &name,
		ResponseContentDisposition: aws.String(disposition), ResponseContentType: aws.String(octetStream),
	}, s3.WithPresignExpires(PresignTTL))
	if err != nil {
		return "", unavailable("presign", err)
	}
	return req.URL, nil
}

// s3Object is an object opened for reading. The content is read through
// one GET from the current offset to the end, which is kept open for the
// next read at the offset where it stopped and replaced for another offset.
// ReadAt may be called from several goroutines; Read and Seek may not.
type s3Object struct {
	s    *S3
	ctx  context.Context
	name string
	size int64

	mu      sync.Mutex
	body    io.ReadCloser
	bodyPos int64

	pos int64
}

func (o *s3Object) Size() int64 { return o.size }

// open starts a GET of the object from off to its end; o.mu is held.
func (o *s3Object) open(off int64) error {
	o.closeBody()
	out, err := o.s.client.GetObject(o.ctx, &s3.GetObjectInput{
		Bucket: &o.s.loc.Bucket, Key: &o.name, Range: aws.String("bytes=" + strconv.FormatInt(off, 10) + "-"),
	})
	if err != nil {
		if isNotFound(err) {
			return ErrNotExist
		}
		return unavailable("GetObject", err)
	}
	o.body, o.bodyPos = out.Body, off
	return nil
}

// closeBody closes the GET in progress; o.mu is held.
func (o *s3Object) closeBody() {
	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
}

// ReadAt reads len(p) bytes from the offset off; fewer at the end of the
// object, with io.EOF.
func (o *s3Object) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("storage: negative offset")
	}
	if off >= o.size {
		return 0, io.EOF
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.body == nil || o.bodyPos != off {
		if err := o.open(off); err != nil {
			return 0, err
		}
	}
	want := min(int64(len(p)), o.size-off)
	n, err := io.ReadFull(o.body, p[:want])
	o.bodyPos += int64(n)
	if err != nil {
		o.closeBody()
		return n, unavailable("GetObject", err)
	}
	if want < int64(len(p)) {
		return n, io.EOF
	}
	return n, nil
}

func (o *s3Object) Read(p []byte) (int, error) {
	n, err := o.ReadAt(p, o.pos)
	o.pos += int64(n)
	return n, err
}

func (o *s3Object) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += o.pos
	case io.SeekEnd:
		offset += o.size
	default:
		return 0, errors.New("storage: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("storage: negative position")
	}
	o.pos = offset
	return offset, nil
}

// Close ends the GET in progress.
func (o *s3Object) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closeBody()
	return nil
}
