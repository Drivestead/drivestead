// Package httpx holds generic HTTP middleware and helpers.
package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
)

type ctxKey int

const (
	ctxClientIP ctxKey = iota
	ctxRequestID
)

// ClientIP returns the resolved client IP for the request.
func ClientIP(r *http.Request) string {
	if v, ok := r.Context().Value(ctxClientIP).(string); ok {
		return v
	}
	return ""
}

// RequestID returns the request's correlation ID.
func RequestID(r *http.Request) string {
	if v, ok := r.Context().Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}

// RealIP stores the resolved client IP (see ClientIPResolver) in the
// request context.
//
// If forwarding headers arrive from a peer that isn't trusted, they are
// ignored and, once per process, a warning is logged: behind a proxy with
// DRIVESTEAD_TRUSTED_PROXIES unset, every client shares the proxy's IP, so the
// per-IP login lockout locks everyone out together and the audit log can't
// tell clients apart. log may be nil.
func RealIP(res ClientIPResolver, log *slog.Logger) func(http.Handler) http.Handler {
	var warnOnce sync.Once
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip, src := res.Resolve(r)
			if src == SourcePeer && log != nil && ip.IsValid() && !res.IsTrusted(ip) && hasForwardingHeader(r.Header, res.Header) {
				peer := ip.String()
				warnOnce.Do(func() {
					log.Warn("Forwarding headers received from an untrusted peer and ignored. If this is your reverse proxy, add its address range to DRIVESTEAD_TRUSTED_PROXIES, otherwise all clients share one IP for rate limiting and the audit log.",
						"peer", peer)
				})
			}
			s := ""
			if ip.IsValid() {
				s = ip.String()
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxClientIP, s)))
		})
	}
}

func hasForwardingHeader(h http.Header, mode string) bool {
	if h.Get("X-Forwarded-For") != "" {
		return true
	}
	return mode != "" && mode != HeaderXForwardedFor && h.Get(mode) != ""
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Logging assigns a request ID and writes one structured access-log line
// per request. Query strings are not logged (they may carry OIDC codes).
func Logging(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			id := auth.RandomToken(9)
			w.Header().Set("X-Request-Id", id)
			r = r.WithContext(context.WithValue(r.Context(), ctxRequestID, id))
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				return
			}
			level := slog.LevelInfo
			if sw.status >= 500 {
				level = slog.LevelError
			}
			log.LogAttrs(r.Context(), level, "http",
				slog.String("req_id", id),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", sw.status),
				slog.Int64("bytes", sw.bytes),
				slog.Duration("dur", time.Since(start)),
				slog.String("ip", ClientIP(r)),
			)
		})
	}
}

// Recover turns panics into 500s and logs the stack.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler {
						panic(v)
					}
					log.Error("panic", "req_id", RequestID(r), "err", v, "stack", string(debug.Stack()))
					Error(w, http.StatusInternalServerError, "internal error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// CSP is the Content-Security-Policy for the app. No inline scripts or
// styles are allowed. React sets style properties through the CSSOM, which
// CSP style-src does not restrict, so charts and components still work.
const CSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; " +
	"font-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; " +
	"upgrade-insecure-requests"

// SecurityHeaders sets standard hardening headers on every response.
func SecurityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			csp := CSP
			if !hsts {
				// upgrade-insecure-requests would break a plain-HTTP test deployment.
				csp = strings.TrimSuffix(csp, "; upgrade-insecure-requests")
			}
			h.Set("Content-Security-Policy", csp)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "same-origin")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("X-Permitted-Cross-Domain-Policies", "none")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Chain applies middleware so the first listed runs outermost.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
