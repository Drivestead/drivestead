package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOldSettingNames(t *testing.T) {
	c, err := load(map[string]string{
		"VET_BASE_URL": "https://old.example.com", "VET_TRUSTED_PROXIES": "172.18.0.0/16",
		"VET_MAX_UPLOAD_MB": "40",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Origin() != "https://old.example.com" || len(c.TrustedProxies) != 1 || c.MaxUploadBytes != 40<<20 {
		t.Errorf("old names ignored: %v %v %d", c.Origin(), c.TrustedProxies, c.MaxUploadBytes)
	}
	for _, n := range []string{"VET_BASE_URL", "VET_TRUSTED_PROXIES", "VET_MAX_UPLOAD_MB"} {
		if !slices.Contains(c.LegacyNames, n) {
			t.Errorf("%s not reported: %v", n, c.LegacyNames)
		}
	}
}

func TestNewSettingNameWins(t *testing.T) {
	c, err := load(map[string]string{
		"DRIVESTEAD_BASE_URL": "https://new.example.com", "VET_BASE_URL": "https://old.example.com",
		// compose passes unset settings through as empty strings
		"DRIVESTEAD_MAX_UPLOAD_MB": "", "VET_MAX_UPLOAD_MB": "40",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Origin() != "https://new.example.com" || c.MaxUploadBytes != 40<<20 {
		t.Errorf("got %s %d", c.Origin(), c.MaxUploadBytes)
	}
	if !slices.Equal(c.LegacyNames, []string{"VET_MAX_UPLOAD_MB"}) {
		t.Errorf("legacy names %v", c.LegacyNames)
	}
}

func TestOldAndNewFileForms(t *testing.T) {
	dir := t.TempDir()
	write := func(name, v string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	oldKey, newKey := "old-key-old-key-old-key-old-key-0000", "new-key-new-key-new-key-new-key-0000"
	base := "https://vet.example.com"
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"old file":            {map[string]string{"VET_SECRET_KEY_FILE": write("a", oldKey)}, oldKey},
		"new value, old file": {map[string]string{"DRIVESTEAD_SECRET_KEY": newKey, "VET_SECRET_KEY_FILE": write("b", oldKey)}, newKey},
		"new file, old value": {map[string]string{"DRIVESTEAD_SECRET_KEY_FILE": write("c", newKey), "VET_SECRET_KEY": oldKey}, newKey},
	} {
		tc.env["DRIVESTEAD_BASE_URL"] = base
		c, err := load(tc.env)
		if err != nil || c.SecretKey != tc.want {
			t.Errorf("%s: err %v, wrong key", name, err)
		}
	}
	if _, err := load(map[string]string{"DRIVESTEAD_BASE_URL": base, "VET_SECRET_KEY": oldKey, "VET_SECRET_KEY_FILE": write("d", oldKey)}); err == nil {
		t.Error("old value and old file both set should still be refused")
	}
}
