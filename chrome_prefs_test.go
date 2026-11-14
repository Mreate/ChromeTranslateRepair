package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChromeTranslatePreference(t *testing.T) {
	old := os.Getenv("LOCALAPPDATA")
	defer os.Setenv("LOCALAPPDATA", old)
	base := t.TempDir()
	if err := os.Setenv("LOCALAPPDATA", base); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "Google", "Chrome", "User Data", "Default")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	userData := filepath.Dir(profile)
	if err := os.WriteFile(filepath.Join(userData, "Local State"), []byte(`{"profile":{"last_used":"Default"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "Preferences"), []byte(`{"translate":{"enabled":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	known, enabled, path := chromeTranslatePreference()
	if !known || enabled || path == "" {
		t.Fatalf("known=%v enabled=%v path=%q", known, enabled, path)
	}
	if err := os.WriteFile(filepath.Join(profile, "Preferences"), []byte(`{"translate":{"enabled":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	known, enabled, _ = chromeTranslatePreference()
	if !known || !enabled {
		t.Fatalf("known=%v enabled=%v", known, enabled)
	}
}
