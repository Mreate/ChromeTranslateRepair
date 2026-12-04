package main

import (
	"crypto/sha1"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestEnumerationCompleteOnlyAcceptsEndOfStoreErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"crypt not found", syscall.Errno(0x80092004), true},
		{"no more files", syscall.Errno(18), true},
		{"access denied", syscall.Errno(5), false},
		{"other failure", errors.New("provider failed"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := enumerationComplete(test.err); got != test.want {
				t.Fatalf("enumerationComplete(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}

func TestRootCertificateFileMatchesGeneratedBundle(t *testing.T) {
	dir := t.TempDir()
	bundle, err := PrepareCertificates(dir)
	if err != nil {
		t.Fatal(err)
	}
	der, err := readRootCertificateDER(filepath.Join(dir, "root-ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if got := RootThumbprint(der); got != bundle.Thumbprint() {
		t.Fatalf("root file thumbprint = %q, want %q", got, bundle.Thumbprint())
	}
	if err := os.WriteFile(filepath.Join(dir, "root-ca.pem"), []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRootCertificateDER(filepath.Join(dir, "root-ca.pem")); err == nil {
		t.Fatal("invalid root file must not authorize certificate deletion")
	}
}

func TestRootOwnershipLedgerRoundTrip(t *testing.T) {
	previous := rootLedgerPath
	previousACL := rootLedgerHardenACL
	rootLedgerPath = filepath.Join(t.TempDir(), "ledger", "owned-roots.json")
	rootLedgerHardenACL = false
	t.Cleanup(func() {
		rootLedgerPath = previous
		rootLedgerHardenACL = previousACL
		closeMachineStateDir()
	})
	bundle, err := PrepareCertificates(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := recordRootOwnership(bundle); err != nil {
		t.Fatal(err)
	}
	entries, err := loadRootOwnership()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%#v err=%v", entries, err)
	}
	if entries[0].SHA1 != bundle.Thumbprint() {
		t.Fatalf("ledger SHA1 = %q, want %q", entries[0].SHA1, bundle.Thumbprint())
	}
	if err := forgetRootOwnership(bundle); err != nil {
		t.Fatal(err)
	}
	entries, err = loadRootOwnership()
	if err != nil || len(entries) != 0 {
		t.Fatalf("entries after forget=%#v err=%v", entries, err)
	}
}

func TestRootHashMatchDoesNotHashTheHashAgain(t *testing.T) {
	bundle, err := PrepareCertificates(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(bundle.RootDER)
	hashes := map[string]bool{bundle.Thumbprint(): true}
	if !rootHashMatches(hashes, sum[:]) {
		t.Fatal("stored SHA1 thumbprint should match certificate context hash")
	}
	hashes = map[string]bool{RootThumbprint(sum[:]): true}
	if rootHashMatches(hashes, sum[:]) {
		t.Fatal("double-hashed value must not match")
	}
}
