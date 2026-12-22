package backup

import (
	"bufio"
	"bytes"
	"errors"
	"io"

	"filippo.io/age"
)

// Optional encryption at rest uses age (https://age-encryption.org) with a
// passphrase (scrypt recipient), so an encrypted backup can also be opened
// on any machine with the standard `age -d` command.

// MinPassphraseLen matches the account password policy.
const MinPassphraseLen = 15

const (
	// scryptWorkFactor is 2^16 (about 64 MiB of memory per use), sized for
	// the container's 512 MiB limit. With a passphrase of 15+ characters the
	// passphrase length, not the work factor, carries the security.
	scryptWorkFactor = 16
	// maxScryptWorkFactor accepts files made by the age CLI's default (18,
	// about 256 MiB) but refuses anything costlier.
	maxScryptWorkFactor = 18
)

var ageMagic = []byte("age-encryption.org/v1\n")

// ErrWrongPassphrase means an encrypted backup could not be opened with any
// of the passphrases given.
var ErrWrongPassphrase = errors.New("encrypted backup: the passphrase doesn't match")

// ErrNeedPassphrase means the backup is encrypted and no passphrase was given.
var ErrNeedPassphrase = errors.New("this backup is encrypted; enter its passphrase")

// Encrypt wraps w so that everything written is age-encrypted to the
// passphrase. Close the returned writer to flush the final chunk.
func Encrypt(w io.Writer, passphrase string) (io.WriteCloser, error) {
	rcpt, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, err
	}
	rcpt.SetWorkFactor(scryptWorkFactor)
	return age.Encrypt(w, rcpt)
}

// MaybeDecrypt returns a reader of the plaintext archive. If r is not
// age-encrypted it is returned as is (encrypted=false). Otherwise each
// non-empty passphrase is tried in order.
func MaybeDecrypt(r io.Reader, passphrases ...string) (plain io.Reader, encrypted bool, err error) {
	br := bufio.NewReaderSize(r, 64<<10)
	head, _ := br.Peek(len(ageMagic))
	if !bytes.Equal(head, ageMagic) {
		return br, false, nil
	}
	var ids []age.Identity
	for _, p := range passphrases {
		if p == "" {
			continue
		}
		id, err := age.NewScryptIdentity(p)
		if err != nil {
			return nil, true, err
		}
		id.SetMaxWorkFactor(maxScryptWorkFactor)
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, true, ErrNeedPassphrase
	}
	pr, err := age.Decrypt(br, ids...)
	if err != nil {
		var nm *age.NoIdentityMatchError
		if errors.As(err, &nm) {
			return nil, true, ErrWrongPassphrase
		}
		return nil, true, errors.New("encrypted backup is damaged or uses an unsupported age format")
	}
	return pr, true, nil
}
