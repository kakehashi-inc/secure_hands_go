package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// The connection check of an S3 backend.
const (
	// CheckStepTimeout bounds each step of the connection check.
	CheckStepTimeout = 30 * time.Second
	// CheckDir is the directory below the prefix of the objects of the
	// connection check.
	CheckDir = ".secure_hands-check/"
	// checkObjectBytes is the size of the object of the check.
	checkObjectBytes = 1024
)

// Steps of the connection check, in their order.
const (
	CheckPutObject   = "put_object"
	CheckHeadObject  = "head_object"
	CheckGetObject   = "get_object"
	CheckMultipart   = "multipart"
	CheckList        = "list"
	CheckDelete      = "delete_object"
	CheckHeadDeleted = "head_deleted"
)

// CheckResult is the result of one step of the connection check; Message
// says why a step failed.
type CheckResult struct {
	Step    string `json:"step"`
	OK      bool   `json:"ok"`
	Message string `json:"message,omitzero"`
}

// checkError is the failure of a step: the error and the permissions that
// an access denial points to.
type checkError struct {
	err   error
	perms []string
}

// Check runs the connection check on objects below CheckDir of the prefix,
// each step within CheckStepTimeout, and returns the result of each step
// up to the first that failed, and whether all passed: PutObject of 1 KiB
// of random bytes, HeadObject (the size), GetObject of the whole object and
// of bytes 100-199, a multipart upload on another key (create, one part of
// 5 MiB, abort), ListObjectsV2 and ListMultipartUploads (one item each),
// DeleteObject, and HeadObject answering 404. The objects that a failure
// leaves are removed when possible.
func (s *S3) Check(ctx context.Context) ([]CheckResult, bool) {
	data := make([]byte, checkObjectBytes)
	var ids [2][16]byte
	for _, b := range [][]byte{data, ids[0][:], ids[1][:]} {
		if _, err := rand.Read(b); err != nil {
			return []CheckResult{{Step: CheckPutObject, Message: err.Error()}}, false
		}
	}
	dir := s.loc.Prefix + CheckDir
	name, partName := dir+hex.EncodeToString(ids[0][:]), dir+hex.EncodeToString(ids[1][:])
	put, deleted := false, false
	defer func() {
		if put && !deleted {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), CheckStepTimeout)
			_, _ = s.client.DeleteObject(c, &s3.DeleteObjectInput{Bucket: &s.loc.Bucket, Key: &name})
			cancel()
		}
	}()
	steps := []struct {
		name string
		run  func(context.Context) *checkError
	}{
		{CheckPutObject, func(c context.Context) *checkError {
			_, err := s.client.PutObject(c, &s3.PutObjectInput{Bucket: &s.loc.Bucket, Key: &name,
				Body: bytes.NewReader(data), ContentLength: aws.Int64(int64(len(data)))})
			put = err == nil
			return failed(err, "s3:PutObject")
		}},
		{CheckHeadObject, func(c context.Context) *checkError {
			out, err := s.client.HeadObject(c, &s3.HeadObjectInput{Bucket: &s.loc.Bucket, Key: &name})
			if err != nil {
				return failed(err, "s3:GetObject")
			}
			if n := aws.ToInt64(out.ContentLength); n != int64(len(data)) {
				return failed(fmt.Errorf("the object has %d bytes, %d were written", n, len(data)))
			}
			return nil
		}},
		{CheckGetObject, func(c context.Context) *checkError {
			if err := s.checkGet(c, name, "", data); err != nil {
				return err
			}
			return s.checkGet(c, name, "bytes=100-199", data[100:200])
		}},
		{CheckMultipart, func(c context.Context) *checkError {
			return s.checkMultipart(c, partName)
		}},
		{CheckList, func(c context.Context) *checkError {
			_, err := s.client.ListObjectsV2(c, &s3.ListObjectsV2Input{Bucket: &s.loc.Bucket, Prefix: &dir,
				MaxKeys: aws.Int32(1)})
			if err != nil {
				return failed(err, "s3:ListBucket")
			}
			_, err = s.client.ListMultipartUploads(c, &s3.ListMultipartUploadsInput{Bucket: &s.loc.Bucket, Prefix: &dir,
				MaxUploads: aws.Int32(1)})
			return failed(err, "s3:ListBucketMultipartUploads")
		}},
		{CheckDelete, func(c context.Context) *checkError {
			_, err := s.client.DeleteObject(c, &s3.DeleteObjectInput{Bucket: &s.loc.Bucket, Key: &name})
			deleted = err == nil
			return failed(err, "s3:DeleteObject")
		}},
		{CheckHeadDeleted, func(c context.Context) *checkError {
			_, err := s.client.HeadObject(c, &s3.HeadObjectInput{Bucket: &s.loc.Bucket, Key: &name})
			switch {
			case err == nil:
				return failed(errors.New("the deleted object is still there"))
			case isNotFound(err):
				return nil
			}
			return failed(err, "s3:ListBucket")
		}},
	}
	var results []CheckResult
	for _, st := range steps {
		c, cancel := context.WithTimeout(ctx, CheckStepTimeout)
		ce := st.run(c)
		cancel()
		if ce == nil {
			results = append(results, CheckResult{Step: st.name, OK: true})
			continue
		}
		return append(results, CheckResult{Step: st.name, Message: ce.message()}), false
	}
	return results, true
}

// checkGet GETs the object name with the range rng ("" for all of it) and
// compares the body with want.
func (s *S3) checkGet(ctx context.Context, name, rng string, want []byte) *checkError {
	in := &s3.GetObjectInput{Bucket: &s.loc.Bucket, Key: &name}
	if rng != "" {
		in.Range = aws.String(rng)
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return failed(err, "s3:GetObject")
	}
	defer out.Body.Close()
	got, err := io.ReadAll(io.LimitReader(out.Body, int64(len(want))+1))
	if err != nil {
		return failed(err)
	}
	if !bytes.Equal(got, want) {
		what := "the object"
		if rng != "" {
			what = "the range " + strings.TrimPrefix(rng, "bytes=")
		}
		return failed(fmt.Errorf("%s does not match what was written", what))
	}
	return nil
}

// checkMultipart starts a multipart upload of name, sends a part of
// MinPartBytes and aborts it; the upload is aborted also after a failed
// part.
func (s *S3) checkMultipart(ctx context.Context, name string) *checkError {
	out, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.loc.Bucket, Key: &name})
	if err != nil {
		return failed(err, "s3:PutObject")
	}
	id := aws.ToString(out.UploadId)
	part := make([]byte, MinPartBytes)
	_, err = s.client.UploadPart(ctx, &s3.UploadPartInput{Bucket: &s.loc.Bucket, Key: &name, UploadId: &id,
		PartNumber: aws.Int32(1), Body: bytes.NewReader(part), ContentLength: aws.Int64(int64(len(part)))})
	_, abortErr := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &s.loc.Bucket,
		Key: &name, UploadId: &id})
	if err != nil {
		if abortErr != nil {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), CheckStepTimeout)
			_, _ = s.client.AbortMultipartUpload(c, &s3.AbortMultipartUploadInput{Bucket: &s.loc.Bucket,
				Key: &name, UploadId: &id})
			cancel()
		}
		return failed(err, "s3:PutObject")
	}
	return failed(abortErr, "s3:AbortMultipartUpload")
}

// failed returns the failure of a step for err, nil for no error; perms
// are the permissions that an access denial points to.
func failed(err error, perms ...string) *checkError {
	if err == nil {
		return nil
	}
	return &checkError{err: err, perms: perms}
}

// message describes the failure: the S3 error code and message when the
// service answered one, and for an access denial (IsAccessDenied) the
// permissions to check.
func (e *checkError) message() string {
	var ae smithy.APIError
	msg := e.err.Error()
	if errors.As(e.err, &ae) {
		msg = ae.ErrorCode()
		if m := ae.ErrorMessage(); m != "" {
			msg += ": " + m
		}
	} else if errors.Is(e.err, context.DeadlineExceeded) {
		msg = "no answer within 30 seconds"
	}
	if len(e.perms) > 0 && IsAccessDenied(e.err) {
		msg += " (check the permission " + strings.Join(e.perms, ", ") + ")"
	}
	return msg
}
