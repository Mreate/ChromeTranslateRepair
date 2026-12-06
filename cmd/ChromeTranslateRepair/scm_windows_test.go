package main

import (
	"path/filepath"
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
	root := t.TempDir()
	executable := filepath.Join(root, "Chrome Translate Repair", "ChromeTranslateRepair.exe")
	dataDir := filepath.Join(root, "Data Dir")
	dataID := "ABCD:0000:0001"
	args := buildSCInstallArgs(executable, dataDir, dataID)
	wantBinPath := quoteWindowsArg(executable) + " --service --data-dir " + quoteWindowsArg(dataDir) + " --data-id " + quoteWindowsArg(dataID)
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
	for _, pair := range [][2]string{{"start=", "demand"}, {"obj=", "LocalSystem"}, {"type=", "own"}} {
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

func TestBuildSCConfigArgs(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "ChromeTranslateRepair.CLI.exe")
	dataDir := filepath.Join(root, "data")
	args := buildSCConfigArgs(executable, dataDir, "ABCD:0000:0001", "auto")
	if args[0] != "config" || args[1] != windowsServiceName {
		t.Fatalf("service identity = %q", args[:2])
	}
	foundAuto := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "start=" && args[i+1] == "auto" {
			foundAuto = true
		}
	}
	if !foundAuto {
		t.Fatalf("config args must preserve the requested start type: %q", args)
	}
}

func TestParseWindowsServiceStartType(t *testing.T) {
	tests := []struct {
		output string
		want   string
	}{
		{"        START_TYPE         : 2   AUTO_START", "auto"},
		{"        START_TYPE         : 3   DEMAND_START", "demand"},
		{"        START_TYPE         : 4   DISABLED", "disabled"},
		{"        启动类型            : 2  AUTO_START", "auto"},
		{"        启动类型            : 3  DEMAND_START", "demand"},
		{"        ERROR_CONTROL      : 2   SEVERE\n        START_TYPE         : 3   DEMAND_START", "demand"},
		{"unexpected output", "unknown"},
	}
	for _, test := range tests {
		if got := parseWindowsServiceStartType(test.output); got != test.want {
			t.Errorf("parseWindowsServiceStartType(%q) = %q; want %q", test.output, got, test.want)
		}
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
