package main

import (
	"reflect"
	"testing"
)

func TestQuoteWindowsArg(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{``, `""`},
		{`simple`, `"simple"`},
		{`C:\Program Files\App\app.exe`, `"C:\Program Files\App\app.exe"`},
		{`C:\dir\`, `"C:\dir\\"`},
		{`a"b`, `"a\"b"`},
		{`a\"b`, `"a\\\"b"`},
	}
	for _, test := range tests {
		if got := quoteWindowsArg(test.input); got != test.want {
			t.Errorf("quoteWindowsArg(%q) = %q; want %q", test.input, got, test.want)
		}
	}
}

func TestBuildSCInstallArgs(t *testing.T) {
	executable := `C:\Program Files\Chrome Translate Repair\ChromeTranslateRepair.exe`
	dataDir := `D:\Data Dir`
	dataID := "ABCD:0000:0001"
	args := buildSCInstallArgs(executable, dataDir, dataID)
	wantBinPath := `"C:\Program Files\Chrome Translate Repair\ChromeTranslateRepair.exe" --service --data-dir "D:\Data Dir" --data-id "ABCD:0000:0001"`
	binPathIndex := -1
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "binPath=" {
			binPathIndex = i + 1
			break
		}
	}
	if binPathIndex < 0 {
		t.Fatalf("binPath missing from %q", args)
	}
	if args[binPathIndex] != wantBinPath {
		t.Fatalf("binPath = %q; want %q", args[binPathIndex], wantBinPath)
	}
	for _, pair := range [][2]string{{"start=", "auto"}, {"obj=", "LocalSystem"}, {"type=", "own"}} {
		found := false
		for i := 0; i+1 < len(args); i++ {
			if args[i] == pair[0] && args[i+1] == pair[1] {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing %q %q in %q", pair[0], pair[1], args)
		}
	}
	if args[0] != "create" || args[1] != windowsServiceName {
		t.Fatalf("service identity = %q", args[:2])
	}
}

func TestParseWindowsServiceState(t *testing.T) {
	tests := []struct {
		output string
		want   string
	}{
		{"SERVICE_NAME: ChromeTranslateRepair\n        TYPE               : 10  WIN32_OWN_PROCESS\n        STATE              : 4  RUNNING", serviceStateRunning},
		{"STATE : 3 STOP_PENDING", serviceStateStopPending},
		{"STATE : 1 STOPPED", serviceStateStopped},
		{"STATE : 2 START_PENDING", serviceStateStartPending},
		{"状态              : 4  正在运行", serviceStateRunning},
		{"状态              : 1  已停止", serviceStateStopped},
		{"ETAT : 3 ETAT LOCALISE", serviceStateStopPending},
		{"unexpected output", serviceStateUnknown},
	}
	for _, test := range tests {
		if got := parseWindowsServiceState(test.output); got != test.want {
			t.Errorf("parseWindowsServiceState(%q) = %q; want %q", test.output, got, test.want)
		}
	}
}

func TestBuildSCInstallArgsDoesNotMutateInput(t *testing.T) {
	args := buildSCInstallArgs(`C:\app.exe`, `D:\data`, "ID")
	copyOfArgs := append([]string(nil), args...)
	_ = quoteWindowsArg(`another value`)
	if !reflect.DeepEqual(args, copyOfArgs) {
		t.Fatalf("args mutated: %q -> %q", copyOfArgs, args)
	}
}
