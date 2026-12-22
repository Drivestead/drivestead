package secretbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSealOpen(t *testing.T) {
	dir := t.TempDir()
	b, err := Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file must be created with 0600: %v %v", err, st)
	}
	sealed, err := b.Seal("smtp_password", "hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b.Open("smtp_password", sealed); err != nil || got != "hunter2" {
		t.Fatalf("round trip: %q %v", got, err)
	}
	if _, err := b.Open("totp", sealed); err == nil {
		t.Fatal("ciphertext must be bound to its purpose")
	}
	again, _ := b.Seal("smtp_password", "hunter2")
	if again == sealed {
		t.Fatal("nonces must be random")
	}
	b2, _ := Load("", dir)
	if got, err := b2.Open("smtp_password", sealed); err != nil || got != "hunter2" {
		t.Fatal("key must persist across restarts")
	}
	other, _ := Load("", t.TempDir())
	if _, err := other.Open("smtp_password", sealed); err == nil {
		t.Fatal("a different key must not decrypt")
	}
}
