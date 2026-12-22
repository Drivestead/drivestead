// Package offsite copies encrypted backups to S3-compatible object storage
// (AWS S3, Wasabi, Backblaze B2 and others).
package offsite

import (
	"context"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// Target says where copies go. Endpoint is host or host:port; connections
// are always TLS.
type Target struct {
	Endpoint string `json:"endpoint"`
	Region   string `json:"region"`
	Bucket   string `json:"bucket"`
	Prefix   string `json:"prefix"` // "" or ends with "/"
}

// Credentials are an access key pair limited to the bucket.
type Credentials struct {
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
}

// Object is one stored file, named without the prefix.
type Object struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Store is the bucket, as much of it as backups need.
type Store interface {
	// Put uploads size bytes. sha256 (hex) is kept with the object.
	Put(ctx context.Context, name string, r io.ReaderAt, size int64, sha256 string) error
	// List returns the objects directly under the prefix.
	List(ctx context.Context) ([]Object, error)
	// Get opens an object. The caller closes it.
	Get(ctx context.Context, name string) (r io.ReadCloser, size int64, sha256 string, err error)
	// Delete removes an object. Storage with Object Lock or a key without
	// delete permission may refuse.
	Delete(ctx context.Context, name string) error
}

var (
	hostRe   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)
	bucketRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	prefixRe = regexp.MustCompile(`^([A-Za-z0-9._-]+/)*$`)
)

// Normalize tidies what was typed (a pasted https:// URL, a prefix without
// its slash) and reports problems by field name.
func (t *Target) Normalize() map[string]string {
	errs := map[string]string{}
	e := strings.TrimSpace(t.Endpoint)
	if strings.HasPrefix(strings.ToLower(e), "http://") {
		errs["endpoint"] = "only TLS (https) endpoints are allowed"
	}
	if len(e) > 8 && strings.EqualFold(e[:8], "https://") {
		e = e[8:]
	}
	e = strings.ToLower(strings.TrimRight(e, "/"))
	t.Endpoint = e
	host := e
	if h, p, err := net.SplitHostPort(e); err == nil {
		host = h
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			errs["endpoint"] = "bad port"
		}
	}
	if errs["endpoint"] == "" && !hostRe.MatchString(host) && net.ParseIP(host) == nil {
		errs["endpoint"] = "enter a host name such as s3.us-west-004.backblazeb2.com"
	}
	t.Region = strings.ToLower(strings.TrimSpace(t.Region))
	if !regionRe.MatchString(t.Region) {
		errs["region"] = "enter the region, such as us-east-1"
	}
	t.Bucket = strings.TrimSpace(t.Bucket)
	if !bucketRe.MatchString(t.Bucket) || strings.Contains(t.Bucket, "..") {
		errs["bucket"] = "enter the bucket name (lowercase letters, digits, dots, hyphens)"
	}
	// AWS's global name would be swapped for the regional one when
	// connecting, so say which host is actually used.
	if t.Endpoint == "s3.amazonaws.com" && errs["region"] == "" {
		t.Endpoint = "s3." + t.Region + ".amazonaws.com"
	}
	p := strings.Trim(strings.TrimSpace(t.Prefix), "/")
	if p != "" {
		p += "/"
	}
	t.Prefix = p
	if len(p) > 200 || !prefixRe.MatchString(p) || strings.Contains("/"+p, "/../") || strings.Contains("/"+p, "/./") {
		errs["prefix"] = "use letters, digits, dots, hyphens, underscores and slashes"
	}
	return errs
}

// ErrBlockedAddress means the endpoint resolved to an address the app won't
// connect to.
var ErrBlockedAddress = errors.New("the storage endpoint resolves to a private or local address; add the host name to DRIVESTEAD_BACKUP_S3_PRIVATE_HOSTS if that is intended")
