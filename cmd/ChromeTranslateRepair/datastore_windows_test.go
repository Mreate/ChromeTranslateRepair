package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestPinnedDataDirRejectsJunction(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	link := filepath.Join(base, "link")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("junction creation unavailable: %v: %s", err, output)
	}
	if _, err := openPinnedDataDir(link, ""); err == nil {
		t.Fatal("junction data directory must be rejected")
	}
}

func TestPinnedDataDirIdentityAndReplacementLock(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "data")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pin, err := openPinnedDataDir(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	other, err := openPinnedDataDir(dir, pin.id)
	if err != nil {
		t.Fatalf("matching identity rejected: %v", err)
	}
	other.Close()
	if _, err := openPinnedDataDir(dir, "0:0:0"); err == nil {
		t.Fatal("mismatched identity must be rejected")
	}
	moved := filepath.Join(base, "moved")
	if err := os.Rename(dir, moved); err == nil {
		t.Fatal("pinned data directory must not be renameable while open")
		_ = os.Rename(moved, dir)
	}
	if !strings.Contains(pin.id, ":") {
		t.Fatalf("invalid directory identity %q", pin.id)
	}
}
