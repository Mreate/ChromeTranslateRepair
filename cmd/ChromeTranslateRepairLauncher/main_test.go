package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMissingFiles(t *testing.T) {
	directory := t.TempDir()
	for _, name := range requiredFiles {
		path := filepath.Join(directory, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if missing := missingFiles(directory); len(missing) != 0 {
		t.Fatalf("complete package reported missing files: %v", missing)
	}

	if err := os.Remove(filepath.Join(directory, "ChromeTranslateRepair.Desktop.dll")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(directory, "WebView2Loader.dll")); err != nil {
		t.Fatal(err)
	}
	got := missingFiles(directory)
	want := []string{"ChromeTranslateRepair.Desktop.dll", "WebView2Loader.dll"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("missingFiles() = %v, want %v", got, want)
	}
}

func TestPackagedFilesWhenProvided(t *testing.T) {
	directory := os.Getenv("CTR_LAUNCHER_PACKAGE_DIR")
	if directory == "" {
		t.Skip("set CTR_LAUNCHER_PACKAGE_DIR to inspect a built package")
	}
	if missing := missingFiles(directory); len(missing) != 0 {
		t.Fatalf("package is missing launcher files: %v", missing)
	}
}

func TestBuildArgumentsQuotesSpaces(t *testing.T) {
	if got := buildArguments(nil); got != "" {
		t.Fatalf("buildArguments(nil) = %q", got)
	}
	got := buildArguments([]string{"--minimized", `C:\Program Files\ChromeTranslateRepair\a b.txt`})
	want := `--minimized "C:\Program Files\ChromeTranslateRepair\a b.txt"`
	if got != want {
		t.Fatalf("buildArguments() = %q, want %q", got, want)
	}
}
