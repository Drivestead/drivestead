package offsite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// shaMeta is the object metadata key holding the archive's SHA-256.
const shaMeta = "Vet-Sha256"

// partSize and uploadThreads bound upload memory (about 32 MiB).
const (
	partSize      = 16 << 20
	uploadThreads = 2
)

type s3Store struct {
	c *minio.Client
	t Target
}

// NewS3 returns a Store for an S3-compatible bucket.
func NewS3(t Target, cred Credentials, n Network) (Store, error) {
	return newS3(t, cred, n.transport())
}

func newS3(t Target, cred Credentials, rt http.RoundTripper) (Store, error) {
	if errs := t.Normalize(); len(errs) > 0 {
		for k, v := range errs {
			return nil, fmt.Errorf("%s: %s", k, v)
		}
	}
	c, err := minio.New(t.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cred.AccessKey, cred.SecretKey, ""),
		Secure: true,
		Region: t.Region,
		// Path-style keeps one host name per provider, so an egress rule or
		// relay only has to allow that name. AWS, Wasabi and B2 all accept it.
		BucketLookup: minio.BucketLookupPath,
		Transport:    rt,
		MaxRetries:   3,
	})
	if err != nil {
		return nil, err
	}
	// The library otherwise sends AWS requests to the dual-stack host name,
	// which an egress rule for the typed endpoint wouldn't cover.
	c.SetS3EnableDualstack(false)
	return &s3Store{c: c, t: t}, nil
}

func (s *s3Store) Put(ctx context.Context, name string, r io.ReaderAt, size int64, sha256 string) error {
	meta := map[string]string{}
	if sha256 != "" {
		meta[shaMeta] = sha256
	}
	_, err := s.c.PutObject(ctx, s.t.Bucket, s.t.Prefix+name, io.NewSectionReader(r, 0, size), size, minio.PutObjectOptions{
		ContentType:  "application/octet-stream",
		UserMetadata: meta,
		// Content-MD5 on every request: Object Lock requires it, and unlike
		// the newer trailing checksums every S3-compatible service accepts it.
		SendContentMd5: true,
		PartSize:       partSize,
		NumThreads:     uploadThreads,
	})
	return explain(err)
}

func (s *s3Store) List(ctx context.Context) ([]Object, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var out []Object
	for o := range s.c.ListObjects(ctx, s.t.Bucket, minio.ListObjectsOptions{Prefix: s.t.Prefix}) {
		if o.Err != nil {
			return nil, explain(o.Err)
		}
		name := strings.TrimPrefix(o.Key, s.t.Prefix)
		if name == "" || strings.Contains(name, "/") {
			continue
		}
		out = append(out, Object{Name: name, Size: o.Size})
		if len(out) >= 10000 {
			break
		}
	}
	return out, ctx.Err()
}

func (s *s3Store) Get(ctx context.Context, name string) (io.ReadCloser, int64, string, error) {
	o, err := s.c.GetObject(ctx, s.t.Bucket, s.t.Prefix+name, minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, "", explain(err)
	}
	st, err := o.Stat()
	if err != nil {
		o.Close()
		return nil, 0, "", explain(err)
	}
	return o, st.Size, st.UserMetadata[shaMeta], nil
}

func (s *s3Store) Delete(ctx context.Context, name string) error {
	return explain(s.c.RemoveObject(ctx, s.t.Bucket, s.t.Prefix+name, minio.RemoveObjectOptions{}))
}

// ErrNoSuchObject means the object isn't in the bucket.
var ErrNoSuchObject = errors.New("that copy is no longer in the bucket")

// explain turns common S3 error codes into something an admin can act on.
func explain(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrBlockedAddress) {
		return ErrBlockedAddress
	}
	r := minio.ToErrorResponse(err)
	switch r.Code {
	case "NoSuchKey":
		return ErrNoSuchObject
	case "NoSuchBucket":
		return errors.New("the bucket doesn't exist")
	case "AccessDenied":
		return errors.New("access denied: check the key's permissions on this bucket")
	case "InvalidAccessKeyId":
		return errors.New("the storage service doesn't recognize the access key")
	case "SignatureDoesNotMatch":
		return errors.New("the secret key is wrong (signature mismatch)")
	case "AuthorizationHeaderMalformed", "PermanentRedirect":
		return fmt.Errorf("wrong region or endpoint for this bucket: %s", r.Message)
	case "RequestTimeTooSkewed":
		return errors.New("the server clock is too far off for the storage service")
	}
	return err
}

// ProbeName is the small object a connection test writes and removes.
const ProbeName = ".vet-connection-test"

// Probe checks write, read, list and delete on the bucket. deleteRefused
// reports that everything but delete worked (Object Lock or a key without
// delete permission), which is fine for backups.
func Probe(ctx context.Context, s Store) (deleteRefused bool, err error) {
	body := strings.NewReader("vet connection test")
	if err := s.Put(ctx, ProbeName, body, body.Size(), ""); err != nil {
		return false, fmt.Errorf("upload: %w", err)
	}
	r, size, _, err := s.Get(ctx, ProbeName)
	if err != nil {
		return false, fmt.Errorf("download: %w", err)
	}
	n, err := io.Copy(io.Discard, io.LimitReader(r, size+1))
	r.Close()
	if err != nil || n != body.Size() {
		return false, fmt.Errorf("download: read %d bytes (%v)", n, err)
	}
	if _, err := s.List(ctx); err != nil {
		return false, fmt.Errorf("list: %w", err)
	}
	return s.Delete(ctx, ProbeName) != nil, nil
}
