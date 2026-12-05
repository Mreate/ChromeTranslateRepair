package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseCLILeavesDesktopBackendArgumentsAlone(t *testing.T) {
	args := []string{"--desktop-backend", "--data-dir", `D:\Chrome Translate Data`, "--parent-pid", "1234"}
	_, action, handled, err := parseCLI(args)
	if err != nil {
		t.Fatal(err)
	}
	if handled || action != cliNone {
		t.Fatalf("parseCLI(%q) = action %v, handled %v; want desktop passthrough", args, action, handled)
	}
}

func TestParseCLISubcommands(t *testing.T) {
	tests := []struct {
		args   []string
		action cliAction
	}{
		{[]string{"start"}, cliStart},
		{[]string{"stop"}, cliStop},
		{[]string{"status", "--json"}, cliStatus},
		{[]string{"service", "install"}, cliInstallService},
		{[]string{"service", "uninstall"}, cliUninstallService},
		{[]string{"service", "start"}, cliStartService},
		{[]string{"service", "stop"}, cliStopService},
		{[]string{"service", "restart"}, cliRestartService},
		{[]string{"help", "status"}, cliHelp},
	}
	for _, test := range tests {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			_, action, handled, err := parseCLI(test.args)
			if err != nil || !handled || action != test.action {
				t.Fatalf("action=%v handled=%v err=%v, want %v", action, handled, err, test.action)
			}
		})
	}
}

func TestParseCLINoArgsShowsHelp(t *testing.T) {
	_, action, handled, err := parseCLI(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !handled || action != cliHelp {
		t.Fatalf("no arguments must show help, got action=%v handled=%v", action, handled)
	}
}

func TestParseCLIStartOptions(t *testing.T) {
	opts, action, handled, err := parseCLI([]string{
		"start", "--json",
		"--data-dir", `D:\Data Dir`, "--data-id", "ABCD:0000:0001",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !handled || action != cliStart {
		t.Fatalf("action = %v, handled = %v", action, handled)
	}
	if !opts.json {
		t.Fatalf("options = %+v", opts)
	}
	if opts.dataDir != `D:\Data Dir` || opts.dataID != "ABCD:0000:0001" {
		t.Fatalf("data options = %+v", opts)
	}
}

func TestParseCLIInternalServiceEntrypoint(t *testing.T) {
	opts, action, handled, err := parseCLI([]string{
		"--service", "--data-dir", `D:\Data Dir`, "--data-id", "ABCD:0000:0001",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !handled || action != cliService {
		t.Fatalf("action = %v, handled = %v", action, handled)
	}
	if opts.dataDir != `D:\Data Dir` || opts.dataID != "ABCD:0000:0001" {
		t.Fatalf("data options = %+v", opts)
	}
}

func TestParseCLIRejectsLegacyAndInvalidArguments(t *testing.T) {
	tests := [][]string{
		{"--json"},
		{"--headless"},
		{"--headless", "--enable"},
		{"--enable"},
		{"--disable"},
		{"--recover"},
		{"--status"},
		{"--install-service"},
		{"--uninstall-service"},
		{"--start-service"},
		{"--stop-service"},
		{"--restart-service"},
		{"--user", "DOMAIN\\User"},
		{"--elevated"},
		{"--unknown"},
		{"run"},
		{"service"},
		{"service", "status"},
		{"service", "unknown"},
		{"status", "unexpected"},
		{"status", "--unknown"},
		{"status", "--data-dir"},
		{"start", "--enable"},
	}
	for _, args := range tests {
		_, _, handled, err := parseCLI(args)
		if err == nil || !handled {
			t.Errorf("parseCLI(%q) = handled %v, err %v; want usage error", args, handled, err)
		}
	}
}

func TestCLIUsageListsOnlySupportedCommands(t *testing.T) {
	for _, command := range []string{"start", "stop", "status"} {
		if !strings.Contains(cliUsage, command) {
			t.Errorf("usage missing command %q", command)
		}
	}
	for _, legacy := range []string{"--headless", "--enable", "--disable", "--recover",
		"--install-service", "--status", "--service", "service ", "run "} {
		if strings.Contains(cliUsage, legacy) {
			t.Errorf("usage still advertises legacy argument %q", legacy)
		}
	}
}

func TestFormatRuntimeStatusJSONIsSanitized(t *testing.T) {
	snapshot := runtimeSnapshot{
		Phase:      phaseEnabled,
		Address:    "127.0.233.233:443",
		IP:         "127.0.233.233",
		Failure:    errors.New("first line\nsecond\x00line"),
		CleanupErr: errors.New("cleanup\rfailed"),
	}
	text, err := formatRuntimeStatus(snapshot, "D:\\data\n directory", serviceStatusSummary{
		Name: windowsServiceName, State: serviceStateRunning,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, "\n") != 1 {
		t.Fatalf("JSON status is not one line: %q", text)
	}
	var status runtimeStatus
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, text)
	}
	if !status.Enabled || status.Phase != string(phaseEnabled) {
		t.Fatalf("status = %+v", status)
	}
	if status.Address != snapshot.Address || status.IP != snapshot.IP {
		t.Fatalf("listener fields = %+v", status)
	}
	for name, value := range map[string]string{
		"data_dir":      status.DataDir,
		"failure":       status.Failure,
		"cleanup_error": status.CleanupError,
	} {
		if strings.ContainsAny(value, "\x00\r\n") {
			t.Errorf("%s contains control characters: %q", name, value)
		}
	}
	if status.Service == nil || status.Service.State != serviceStateRunning {
		t.Fatalf("service = %+v", status.Service)
	}
}

func TestFormatRuntimeStatusRejectsUnsafeListenerFields(t *testing.T) {
	snapshot := runtimeSnapshot{
		Phase:   phaseEnabled,
		Address: "not-an-address\nspoof",
		IP:      "not-an-ip",
	}
	text, err := formatRuntimeStatus(snapshot, "", serviceStatusSummary{}, true)
	if err != nil {
		t.Fatal(err)
	}
	var status runtimeStatus
	if err := json.Unmarshal([]byte(text), &status); err != nil {
		t.Fatal(err)
	}
	if status.Address != "" || status.IP != "" {
		t.Fatalf("unsafe listener fields leaked: %+v", status)
	}
	if status.Service != nil {
		t.Fatalf("empty service summary should be omitted: %+v", status.Service)
	}
}

func TestFormatRuntimeStatusTextIsChineseAndOneLine(t *testing.T) {
	text, err := formatRuntimeStatus(runtimeSnapshot{
		Phase:   phaseDisabled,
		Failure: errors.New("bad\nvalue"),
	}, `D:\data`, serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(text, "\n") != 5 {
		t.Fatalf("unexpected line count: %q", text)
	}
	for _, want := range []string{"运行状态：翻译已关闭", "Windows 服务：ChromeTranslateRepair（未安装）", "错误信息：bad value"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q missing %q", text, want)
		}
	}
	if strings.Contains(text, "phase=") || strings.Contains(text, "enabled=") {
		t.Errorf("text still uses raw key=value fields: %q", text)
	}
}

func TestWriteServiceStatusUsesChineseLabels(t *testing.T) {
	var output bytes.Buffer
	if err := writeServiceStatus(&output, "start", serviceStatusSummary{
		Name: windowsServiceName, State: serviceStateRunning,
	}, false); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), "启动服务：ChromeTranslateRepair（正在运行）\n"; got != want {
		t.Fatalf("status = %q; want %q", got, want)
	}
}

func TestSanitizeStatusTextReplacesInvalidUTF8(t *testing.T) {
	if got := sanitizeStatusText("bad\xff\xfetext", 100); got != "bad?text" {
		t.Fatalf("sanitized = %q", got)
	}
}
