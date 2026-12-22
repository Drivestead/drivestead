package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
)

var testSettings = Settings{Enabled: true, Host: "smtp.example", Port: 587, TLSMode: TLSStartTLS, FromName: "Drivestead", FromEmail: "vet@example.com"}

func parse(t *testing.T, raw []byte) (*mail.Message, string, map[string]string) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	return msg, mt, params
}

func TestBuildPlain(t *testing.T) {
	msg, mt, _ := parse(t, build(testSettings, Message{To: "a@example.com", Subject: "Hi", Body: "line 1\nline 2"}))
	if mt != "text/plain" {
		t.Fatalf("type %s", mt)
	}
	b, _ := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if string(b) != "line 1\r\nline 2" {
		t.Errorf("body %q", b)
	}
}

func TestBuildMultipart(t *testing.T) {
	raw := build(testSettings, Message{To: "a@example.com", Subject: "Report", Body: "text version", HTML: "<p>html version</p>",
		Attachments: []Attachment{{Filename: "nov report\r\n.csv", ContentType: "text/csv; charset=utf-8", Data: bytes.Repeat([]byte("a,b\n"), 100)}}})
	msg, mt, params := parse(t, raw)
	if mt != "multipart/mixed" {
		t.Fatalf("type %s", mt)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	alt, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	amt, aparams, _ := mime.ParseMediaType(alt.Header.Get("Content-Type"))
	if amt != "multipart/alternative" {
		t.Fatalf("first part %s", amt)
	}
	ar := multipart.NewReader(alt, aparams["boundary"])
	var types []string
	for {
		p, err := ar.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		types = append(types, pt)
		body, _ := io.ReadAll(p) // multipart.Reader decodes quoted-printable itself
		if pt == "text/html" && string(body) != "<p>html version</p>" {
			t.Errorf("html %q", body)
		}
	}
	if strings.Join(types, ",") != "text/plain,text/html" {
		t.Errorf("alternatives %v", types)
	}
	att, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if att.FileName() != "nov-report.csv" {
		t.Errorf("filename %q", att.FileName())
	}
	enc, _ := io.ReadAll(att)
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(enc), "\r\n", ""))
	if err != nil || len(data) != 400 {
		t.Errorf("attachment %d bytes, err %v", len(data), err)
	}
	for _, line := range strings.Split(string(enc), "\r\n") {
		if len(line) > 76 {
			t.Fatalf("base64 line of %d chars", len(line))
		}
	}
}

func TestBuildAlternativeOnly(t *testing.T) {
	_, mt, _ := parse(t, build(testSettings, Message{To: "a@example.com", Subject: "R", Body: "t", HTML: "<b>h</b>"}))
	if mt != "multipart/alternative" {
		t.Errorf("type %s", mt)
	}
}

func TestSafeFilename(t *testing.T) {
	for in, want := range map[string]string{
		"report.csv":             "report.csv",
		"../../etc/passwd":       "etcpasswd",
		"a\"b;c=d\r\n.csv":       "abcd.csv",
		"":                       "attachment",
		"Monthly summary.csv":    "Monthly-summary.csv",
		strings.Repeat("x", 500): strings.Repeat("x", 100),
	} {
		if got := SafeFilename(in); got != want {
			t.Errorf("SafeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}
