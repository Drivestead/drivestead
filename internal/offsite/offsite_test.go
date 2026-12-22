package offsite

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestNormalize(t *testing.T) {
	ok := Target{Endpoint: " https://S3.us-west-004.backblazeb2.com/ ", Region: "US-West-004", Bucket: "my-backups", Prefix: "/vet/home"}
	if errs := ok.Normalize(); len(errs) > 0 {
		t.Fatal(errs)
	}
	want := Target{Endpoint: "s3.us-west-004.backblazeb2.com", Region: "us-west-004", Bucket: "my-backups", Prefix: "vet/home/"}
	if ok != want {
		t.Fatalf("got %+v", ok)
	}
	for field, bad := range map[string]Target{
		"endpoint": {Endpoint: "http://s3.example.com", Region: "a", Bucket: "bbb"},
		"region":   {Endpoint: "s3.example.com", Bucket: "bbb"},
		"bucket":   {Endpoint: "s3.example.com", Region: "a", Bucket: "Bad_Bucket"},
		"prefix":   {Endpoint: "s3.example.com", Region: "a", Bucket: "bbb", Prefix: "a/../b"},
	} {
		if errs := bad.Normalize(); errs[field] == "" {
			t.Errorf("%s: %+v accepted (%v)", field, bad, errs)
		}
	}
	for _, e := range []string{"user@s3.example.com", "s3.example.com/path", "s3.example.com:0", "s3.example.com?x=1", ""} {
		tg := Target{Endpoint: e, Region: "a", Bucket: "bbb"}
		if errs := tg.Normalize(); errs["endpoint"] == "" {
			t.Errorf("endpoint %q accepted", e)
		}
	}
}

func TestCheckAddr(t *testing.T) {
	for addr, want := range map[string][2]bool{ // allowed: by default, when listed
		"93.184.216.34":          {true, true},
		"2606:4700::1111":        {true, true},
		"127.0.0.1":              {false, true},
		"::1":                    {false, true},
		"10.0.0.5":               {false, true},
		"172.30.10.9":            {false, true},
		"192.168.1.4":            {false, true},
		"100.64.1.1":             {false, true},
		"fd00::1":                {false, true},
		"::ffff:10.0.0.1":        {false, true},
		"169.254.169.254":        {false, false},
		"fe80::1":                {false, false},
		"0.0.0.0":                {false, false},
		"224.0.0.1":              {false, false},
		"::ffff:169.254.169.254": {false, false},
	} {
		for i, listed := range []bool{false, true} {
			if got := checkAddr(netip.MustParseAddr(addr), listed) == nil; got != want[i] {
				t.Errorf("%s listed=%v: allowed=%v", addr, listed, got)
			}
		}
	}
}

// The guard works on the address actually dialled, and plain HTTP is refused.
func TestTransportGuard(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	ctx := context.Background()
	get := func(n Network, url string) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		res, err := n.transport().RoundTrip(req)
		if res != nil {
			res.Body.Close()
		}
		return err
	}
	if err := get(Network{}, srv.URL); !errors.Is(err, ErrBlockedAddress) {
		t.Errorf("loopback: %v", err)
	}
	// Listed: the address is allowed, and the untrusted certificate stops it.
	if err := get(Network{PrivateHosts: []string{"127.0.0.1"}}, srv.URL); err == nil || errors.Is(err, ErrBlockedAddress) {
		t.Errorf("self-signed certificate must be rejected: %v", err)
	}
	if err := get(Network{PrivateHosts: []string{"127.0.0.1"}}, "http://127.0.0.1:1/"); err == nil {
		t.Error("plain http allowed")
	}
}

type recordHosts struct{ hosts map[string]bool }

func (r recordHosts) RoundTrip(req *http.Request) (*http.Response, error) {
	r.hosts[req.URL.Host] = true
	return nil, errors.New("not sent")
}

// Requests go to the host that was typed, so one egress rule is enough.
func TestRequestsUseTheConfiguredHost(t *testing.T) {
	for endpoint, want := range map[string]string{
		"s3.us-west-004.backblazeb2.com": "s3.us-west-004.backblazeb2.com",
		"s3.us-east-2.wasabisys.com":     "s3.us-east-2.wasabisys.com",
		"s3.us-east-2.amazonaws.com":     "s3.us-east-2.amazonaws.com",
		"s3.amazonaws.com":               "s3.us-east-2.amazonaws.com",
		"nas.example.lan:9000":           "nas.example.lan:9000",
	} {
		rec := recordHosts{map[string]bool{}}
		s, err := newS3(Target{Endpoint: endpoint, Region: "us-east-2", Bucket: "vet-backups"}, Credentials{"a", "b"}, rec)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.List(context.Background())
		if len(rec.hosts) != 1 || !rec.hosts[want] {
			t.Errorf("%s: connected to %v, want %s", endpoint, rec.hosts, want)
		}
	}
}
