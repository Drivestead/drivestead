package auth

import "testing"

func TestEasyPasswordsAreRefused(t *testing.T) {
	for _, pw := range []string{
		"passwordpassword", "PasswordPassword", "123456789012345", "1234567890123456", "0987654321098765",
		"qwertyuiopasdfgh", "111111111111111", "iloveyouiloveyou", "abcabcabcabcabcabc",
		"drivestead123456", "Drivestead-2026!", "alice-alice-alice", "alice12345678901", "adminadminadmin!",
	} {
		if ValidatePassword(pw, "alice") == nil {
			t.Errorf("accepted %q", pw)
		}
	}
}

func TestGoodPasswordsAreAccepted(t *testing.T) {
	for _, pw := range []string{
		"a long enough test passphrase", "correct horse battery staple", "Xk3#vQ9!mZ7$pL2&", "alice likes warm bread",
		"my drivestead garage key", "żółta łódź podwodna 7", "tr0ub4dor&3-and-more",
	} {
		if err := ValidatePassword(pw, "alice"); err != nil {
			t.Errorf("refused %q: %v", pw, err)
		}
	}
}

// OWASP ASVS 6.2.4 asks for at least the top 3000 passwords that would
// otherwise pass the policy.
func TestCommonPasswordListIsLoaded(t *testing.T) {
	if n := len(commonPasswords()); n < 3000 {
		t.Errorf("only %d entries", n)
	}
}
