// Package mail sends email through an admin-configured SMTP server using the
// standard library (net/smtp). No third-party mail dependency is needed.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// TLS modes.
const (
	TLSStartTLS = "starttls" // port 587: plain connect, then mandatory STARTTLS
	TLSImplicit = "tls"      // port 465: TLS from the first byte
	TLSNone     = "none"     // plaintext; only for a relay on a trusted local network
)

// Settings are the SMTP server details (admin system settings).
type Settings struct {
	Enabled   bool   `json:"enabled"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	TLSMode   string `json:"tls_mode"`
	Username  string `json:"username"`
	Password  string `json:"-"` // stored encrypted separately; never serialised
	FromName  string `json:"from_name"`
	FromEmail string `json:"from_email"`
	// SkipVerify disables certificate verification. Only for self-signed
	// internal relays; it allows man-in-the-middle interception.
	SkipVerify bool `json:"skip_verify"`
}

// Validate checks settings before they are saved.
func (s Settings) Validate() error {
	if !s.Enabled {
		return nil
	}
	if s.Host == "" || strings.ContainsAny(s.Host, " /\r\n") {
		return errors.New("SMTP host is required")
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("SMTP port must be 1-65535")
	}
	switch s.TLSMode {
	case TLSStartTLS, TLSImplicit, TLSNone:
	default:
		return errors.New("TLS mode must be starttls, tls or none")
	}
	if _, err := mail.ParseAddress(s.FromEmail); err != nil {
		return errors.New("from address is not a valid email address")
	}
	if strings.ContainsAny(s.FromName, "\r\n") {
		return errors.New("from name must not contain line breaks")
	}
	return nil
}

// Message is an email. Body is the plain-text part and is always sent. HTML,
// when set, is offered as an alternative part. Attachments are optional.
type Message struct {
	To          string
	Subject     string
	Body        string
	HTML        string
	Attachments []Attachment
}

// Attachment is a file attached to a message.
type Attachment struct {
	Filename    string // sanitised before use
	ContentType string // e.g. "text/csv; charset=utf-8"
	Data        []byte
}

// MaxAttachmentBytes bounds the total size of a message's attachments.
const MaxAttachmentBytes = 5 << 20

// ValidAddress reports whether s is a single, bare email address.
func ValidAddress(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, "\r\n<>,;\"") {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}

// Send delivers one message. It is safe against header injection: addresses
// are validated and headers are encoded.
func Send(ctx context.Context, s Settings, m Message) error {
	if !s.Enabled {
		return errors.New("email is not configured")
	}
	if !ValidAddress(m.To) {
		return errors.New("invalid recipient address")
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return errors.New("invalid subject")
	}
	total := 0
	for _, a := range m.Attachments {
		total += len(a.Data)
		if _, _, err := mime.ParseMediaType(a.ContentType); err != nil {
			return errors.New("invalid attachment content type")
		}
	}
	if total > MaxAttachmentBytes {
		return errors.New("attachments too large")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	tlsCfg := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: s.SkipVerify} // #nosec G402 -- admin opt-in for self-signed internal relays; UI warns about MITM

	d := net.Dialer{}
	var conn net.Conn
	var err error
	if s.TLSMode == TLSImplicit {
		conn, err = (&tls.Dialer{NetDialer: &d, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("SMTP handshake: %w", err)
	}
	defer c.Close()

	if s.TLSMode == TLSStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("server does not offer STARTTLS; refusing to send credentials in plaintext")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if s.Username != "" {
		// smtp.PlainAuth refuses to send credentials over an unencrypted
		// connection to a non-localhost server, which is what we want.
		if err := c.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
			return fmt.Errorf("SMTP auth: %w", err)
		}
	}
	if err := c.Mail(s.FromEmail); err != nil {
		return fmt.Errorf("MAIL FROM: %w", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return fmt.Errorf("RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(build(s, m)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func build(s Settings, m Message) []byte {
	from := (&mail.Address{Name: s.FromName, Address: s.FromEmail}).String()
	var id [12]byte
	_, _ = rand.Read(id[:])
	domain := s.FromEmail[strings.LastIndexByte(s.FromEmail, '@')+1:]
	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from)
	hdr("To", m.To)
	hdr("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	hdr("Date", time.Now().Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id[:])+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")

	if m.HTML == "" && len(m.Attachments) == 0 {
		hdr("Content-Type", `text/plain; charset="utf-8"`)
		hdr("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		writeQP(&b, m.Body)
		return b.Bytes()
	}

	// multipart/mixed { multipart/alternative { text, html }, attachments... }
	// (the mixed layer is left out when there are no attachments).
	body := func(w *multipart.Writer) {
		textPart(w, "text/plain", m.Body)
		if m.HTML != "" {
			textPart(w, "text/html", m.HTML)
		}
	}
	if len(m.Attachments) == 0 {
		alt := multipart.NewWriter(&b)
		hdr("Content-Type", `multipart/alternative; boundary="`+alt.Boundary()+`"`)
		b.WriteString("\r\n")
		body(alt)
		_ = alt.Close()
		return b.Bytes()
	}
	mixed := multipart.NewWriter(&b)
	hdr("Content-Type", `multipart/mixed; boundary="`+mixed.Boundary()+`"`)
	b.WriteString("\r\n")
	var altBuf bytes.Buffer
	alt := multipart.NewWriter(&altBuf)
	body(alt)
	_ = alt.Close()
	pw, _ := mixed.CreatePart(textproto.MIMEHeader{"Content-Type": {`multipart/alternative; boundary="` + alt.Boundary() + `"`}})
	_, _ = pw.Write(altBuf.Bytes())
	for _, a := range m.Attachments {
		name := SafeFilename(a.Filename)
		pw, _ := mixed.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {a.ContentType},
			"Content-Transfer-Encoding": {"base64"},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": name})},
		})
		writeBase64(pw, a.Data)
	}
	_ = mixed.Close()
	return b.Bytes()
}

func writeQP(w io.Writer, s string) {
	qp := quotedprintable.NewWriter(w)
	_, _ = qp.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")))
	_ = qp.Close()
}

func textPart(w *multipart.Writer, ct, s string) {
	pw, _ := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {ct + `; charset="utf-8"`},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	writeQP(pw, s)
}

// writeBase64 writes data base64-encoded in 76-character lines (RFC 2045).
func writeBase64(w io.Writer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		_, _ = io.WriteString(w, enc[:76]+"\r\n")
		enc = enc[76:]
	}
	_, _ = io.WriteString(w, enc+"\r\n")
}

// SafeFilename keeps an attachment name to letters, digits, dot, dash and
// underscore, so it cannot break out of the Content-Disposition header.
func SafeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
		if b.Len() >= 100 {
			break
		}
	}
	out := strings.Trim(b.String(), ".-")
	if out == "" {
		out = "attachment"
	}
	return out
}
