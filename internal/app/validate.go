package app

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// validator collects field errors.
type validator map[string]string

func (v validator) ok() bool { return len(v) == 0 }

// text trims s and enforces a max length; empty -> nil when optional.
func (v validator) text(field string, s *string, max int, required bool) *string {
	if s == nil {
		if required {
			v[field] = "required"
		}
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		if required {
			v[field] = "required"
		}
		return nil
	}
	if utf8.RuneCountInString(t) > max {
		v[field] = fmt.Sprintf("must be at most %d characters", max)
	}
	if strings.ContainsRune(t, 0) {
		v[field] = "contains invalid characters"
	}
	return &t
}

// reqText is text() for required fields, returning a plain string.
func (v validator) reqText(field, s string, max int) string {
	p := v.text(field, &s, max, true)
	if p == nil {
		return ""
	}
	return *p
}

func (v validator) intRange(field string, n *int64, min, max int64) {
	if n != nil && (*n < min || *n > max) {
		v[field] = fmt.Sprintf("must be between %d and %d", min, max)
	}
}

// date validates an optional YYYY-MM-DD civil date.
func (v validator) date(field string, s *string, required bool) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		if required {
			v[field] = "required"
		}
		return nil
	}
	t := strings.TrimSpace(*s)
	d, err := time.Parse(time.DateOnly, t)
	if err != nil || d.Year() < 1900 || d.Year() > 2200 {
		v[field] = "use YYYY-MM-DD"
		return nil
	}
	return &t
}

func (v validator) oneOf(field, s string, allowed ...string) {
	for _, a := range allowed {
		if s == a {
			return
		}
	}
	v[field] = "must be one of: " + strings.Join(allowed, ", ")
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
