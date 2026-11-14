package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostsInstallAndUninstall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "# test\r\n127.0.0.1 example.com\r\n142.250.0.90 translate.googleapis.com\r\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if err := updateHostsAt(path, dir, true, "127.0.233.233"); err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(installed)
	for _, expected := range []string{
		"127.0.233.233 translate.googleapis.com",
		"127.0.233.233 translate-pa.googleapis.com",
		oldHostsMark + "142.250.0.90 translate.googleapis.com",
		"127.0.0.1 example.com",
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("installed hosts missing %q:\n%s", expected, text)
		}
	}

	if err = updateHostsAt(path, dir, false, ""); err != nil {
		t.Fatal(err)
	}
	uninstalled, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text = string(uninstalled)
	if strings.Contains(text, hostsBegin) || strings.Contains(text, "127.0.233.233 translate.googleapis.com") {
		t.Errorf("uninstall left managed rules:\n%s", text)
	}
	if !strings.Contains(text, "142.250.0.90 translate.googleapis.com") ||
		!strings.Contains(text, "127.0.0.1 example.com") {
		t.Errorf("uninstall did not restore original rules:\n%s", text)
	}
}

func TestHostsIdempotentAndAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("# test\r\n127.0.0.1 example.com\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := updateHostsAt(path, dir, true, "127.0.233.233"); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateHostsAt(path, dir, true, "127.0.233.233"); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("second install changed hosts:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".chrome-translate-repair-") {
			t.Fatalf("temporary hosts file left behind: %s", entry.Name())
		}
	}
}

func TestHostsPreservesStrayMarker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	original := "# CTR-OLD: 142.250.0.90 translate.googleapis.com\r\n127.0.0.1 example.com\r\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	if err := updateHostsAt(path, dir, true, "127.0.233.233"); err != nil {
		t.Fatal(err)
	}
	installed, _ := os.ReadFile(path)
	if !strings.Contains(string(installed), "# CTR-OLD: 142.250.0.90 translate.googleapis.com") {
		t.Fatalf("stray marker was lost on install:\n%s", installed)
	}
	if err := updateHostsAt(path, dir, false, ""); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if !strings.Contains(string(restored), "142.250.0.90 translate.googleapis.com") {
		t.Fatalf("stray marker was not restored:\n%s", restored)
	}
}

func TestHostsNeedsCleanup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("# test\r\n127.0.0.1 example.com\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	needs, err := hostsNeedsCleanup(path)
	if err != nil || needs {
		t.Fatalf("clean hosts: needs=%v err=%v", needs, err)
	}
	if err := updateHostsAt(path, dir, true, "127.0.233.233"); err != nil {
		t.Fatal(err)
	}
	needs, err = hostsNeedsCleanup(path)
	if err != nil || !needs {
		t.Fatalf("installed hosts: needs=%v err=%v", needs, err)
	}
	if err := updateHostsAt(path, dir, false, ""); err != nil {
		t.Fatal(err)
	}
	needs, err = hostsNeedsCleanup(path)
	if err != nil || needs {
		t.Fatalf("uninstalled hosts: needs=%v err=%v", needs, err)
	}
}
