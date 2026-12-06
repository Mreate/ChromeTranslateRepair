package main

import "testing"

func TestIsServiceAccount(t *testing.T) {
	tests := []struct {
		name     string
		username string
		want     bool
	}{
		{"local system", `NT AUTHORITY\SYSTEM`, true},
		{"system short", `SYSTEM`, true},
		{"local service", `NT AUTHORITY\LOCAL SERVICE`, true},
		{"network service", `NT AUTHORITY\NETWORK SERVICE`, true},
		{"machine account", `WORKGROUP\CRYSTAL$`, true},
		{"empty", "", true},
		{"interactive user", `CRYSTAL\ImCur`, false},
		{"domain user", `DOMAIN\Alice`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isServiceAccount(test.username); got != test.want {
				t.Errorf("isServiceAccount(%q) = %v; want %v", test.username, got, test.want)
			}
		})
	}
}
