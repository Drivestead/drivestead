package offsite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// Runs against a real S3-compatible server when DRIVESTEAD_TEST_S3_ENDPOINT is set:
//
//	SSL_CERT_FILE=ca.pem DRIVESTEAD_TEST_S3_ENDPOINT=localhost:7070 \
//	DRIVESTEAD_TEST_S3_BUCKET=vet DRIVESTEAD_TEST_S3_ACCESS_KEY=… DRIVESTEAD_TEST_S3_SECRET_KEY=… \
//	go test -run Live -v ./internal/offsite/
func TestLiveS3(t *testing.T) {
	env := os.Getenv
	if env("DRIVESTEAD_TEST_S3_ENDPOINT") == "" {
		t.Skip("DRIVESTEAD_TEST_S3_ENDPOINT not set")
	}
	ctx := context.Background()
	target := Target{Endpoint: env("DRIVESTEAD_TEST_S3_ENDPOINT"), Region: "us-east-1", Bucket: env("DRIVESTEAD_TEST_S3_BUCKET"), Prefix: "live/test"}
	cred := Credentials{AccessKey: env("DRIVESTEAD_TEST_S3_ACCESS_KEY"), SecretKey: env("DRIVESTEAD_TEST_S3_SECRET_KEY")}
	host := strings.Split(target.Endpoint, ":")[0]
	open := func(c Credentials, n Network) Store {
		s, err := NewS3(target, c, n)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// A private address is refused unless the host is listed.
	if _, err := open(cred, Network{}).List(ctx); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("unlisted private host: %v", err)
	}
	n := Network{PrivateHosts: []string{host}}
	if _, err := open(Credentials{AccessKey: cred.AccessKey, SecretKey: "wrong-secret-key"}, n).List(ctx); err == nil {
		t.Fatal("wrong secret accepted")
	} else {
		t.Log("wrong secret:", err)
	}
	s := open(cred, n)
	refused, err := Probe(ctx, s)
	if err != nil {
		t.Fatal("probe:", err)
	}
	t.Log("probe ok, delete refused:", refused)

	// Small and multipart (40 MiB) objects round-trip with their checksum.
	for name, size := range map[string]int{"small.age": 1000, "large.age": 40 << 20} {
		data := bytes.Repeat([]byte("vet!"), size/4)
		h := sha256.Sum256(data)
		sum := hex.EncodeToString(h[:])
		if err := s.Put(ctx, name, bytes.NewReader(data), int64(len(data)), sum); err != nil {
			t.Fatalf("put %s: %v", name, err)
		}
		r, got, gotSum, err := s.Get(ctx, name)
		if err != nil {
			t.Fatalf("get %s: %v", name, err)
		}
		back, err := io.ReadAll(r)
		r.Close()
		if err != nil || got != int64(len(data)) || !bytes.Equal(back, data) {
			t.Fatalf("%s: %d bytes back, size %d, %v", name, len(back), got, err)
		}
		if gotSum != sum {
			t.Fatalf("%s: checksum metadata %q", name, gotSum)
		}
		objs, err := s.List(ctx)
		if err != nil || !slices.Contains(objs, Object{Name: name, Size: int64(len(data))}) {
			t.Fatalf("list after %s: %v %v", name, objs, err)
		}
		err = s.Delete(ctx, name)
		t.Logf("%s ok; delete: %v", name, err)
	}
	if _, _, _, err := s.Get(ctx, "missing.age"); !errors.Is(err, ErrNoSuchObject) {
		t.Errorf("missing object: %v", err)
	}
}
