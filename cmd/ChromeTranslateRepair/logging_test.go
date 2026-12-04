package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingLogWriterBoundsCurrentFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portable.log")
	writer, err := newRotatingLogWriter(path, 128)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	for i := 0; i < 20; i++ {
		if _, err := writer.Write([]byte(strings.Repeat("x", 20) + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 128 {
		t.Fatalf("current log size = %d, want <= 128", info.Size())
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotated log missing: %v", err)
	}
}

func TestRotatingLogWriterAppendsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portable.log")
	first, err := newRotatingLogWriter(path, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Write([]byte("first\n")); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := newRotatingLogWriter(path, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Write([]byte("second\n")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "first\nsecond\n" {
		t.Fatalf("log = %q", data)
	}
}
