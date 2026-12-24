package auth

import (
	"crypto/sha256"
	_ "embed" // the common-password list
	"encoding/hex"
	"strings"
	"sync"
	"unicode"
)

// commonPasswordHashes lists the passwords of MinPasswordLen or more
// characters among the million most used ones in public breaches (SecLists,
// xato-net-10-million-passwords-1000000.txt). Each line is the first 8 bytes
// of the SHA-256 of the lowercased password, in hex: the list needs no
// secrecy, but many entries are offensive. It is built in because a breach
// lookup would make the server call out to the internet.
//
//go:embed common_passwords.txt
var commonPasswordHashes string

var commonPasswords = sync.OnceValue(func() map[string]struct{} {
	lines := strings.Fields(commonPasswordHashes)
	m := make(map[string]struct{}, len(lines))
	for _, l := range lines {
		m[l] = struct{}{}
	}
	return m
})

func isCommonPassword(pw string) bool {
	h := sha256.Sum256([]byte(strings.ToLower(pw)))
	_, ok := commonPasswords()[hex.EncodeToString(h[:8])]
	return ok
}

// contextWords are guesses anyone would try against this app.
var contextWords = []string{"drivestead", "password", "passphrase", "admin", "vehicle", "expense", "tracker"}

// sequences holds the runs people type instead of a password.
var sequences = []string{"01234567890", "abcdefghijklmnopqrstuvwxyz", "qwertyuiop", "asdfghjkl", "zxcvbnm"}

// How many characters must be left once the predictable parts are gone, and
// how many when what is left only repeats itself.
const (
	minUnpredictable = 8
	minRepeatedUnit  = 12
)

// isPredictable reports whether little is left of pw without the username,
// contextWords, sequences and repetition. A long password may contain any of
// them; it is refused only when it consists of hardly anything else.
func isPredictable(pw, username string) bool {
	rest := strings.ToLower(pw)
	words := contextWords
	if len(username) >= 3 {
		words = append([]string{strings.ToLower(username)}, words...)
	}
	for _, w := range words {
		rest = strings.ReplaceAll(rest, w, " ")
	}
	rest = dropSequences(rest)
	rest = strings.Join(strings.FieldsFunc(rest, unicode.IsSpace), "")
	unit := shortestUnit(rest)
	if len(unit) < len(rest) {
		return len([]rune(unit)) < minRepeatedUnit
	}
	return len([]rune(rest)) < minUnpredictable
}

// dropSequences removes runs of four or more characters that follow a
// sequence, forwards or backwards.
func dropSequences(s string) string {
	const minRun = 4
	r := []rune(s)
	var out []rune
	for i := 0; i < len(r); {
		n := 1
		for l := minRun; i+l <= len(r) && inSequence(string(r[i:i+l])); l++ {
			n = l
		}
		if n >= minRun {
			i += n
			continue
		}
		out = append(out, r[i])
		i++
	}
	return string(out)
}

func inSequence(s string) bool {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	for _, q := range sequences {
		if strings.Contains(q, s) || strings.Contains(q, string(r)) {
			return true
		}
	}
	return false
}

// shortestUnit returns the part that s repeats ("abcabcab" gives "abc"), or
// s itself when it doesn't repeat.
func shortestUnit(s string) string {
	r := []rune(s)
	for n := 1; n <= len(r)/2; n++ {
		same := true
		for i := n; i < len(r); i++ {
			if r[i] != r[i-n] {
				same = false
				break
			}
		}
		if same {
			return string(r[:n])
		}
	}
	return s
}
