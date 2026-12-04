package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const autostartTestExe = `C:\Program Files\ChromeTranslateRepair\ChromeTranslateRepair.exe`

const autostartTestXML = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Actions Context="Author">
    <Exec>
      <Command>C:\Program Files\ChromeTranslateRepair\ChromeTranslateRepair.exe</Command>
      <Arguments>--minimized</Arguments>
    </Exec>
  </Actions>
  <Settings>
    <Enabled>true</Enabled>
  </Settings>
</Task>`

func TestParseAutostartTask(t *testing.T) {
	task, err := parseAutostartTask(autostartTestXML)
	if err != nil {
		t.Fatal(err)
	}
	if task.Settings.Enabled == nil || !*task.Settings.Enabled {
		t.Fatal("task must be enabled")
	}
	if task.Command() != autostartTestExe || task.Arguments() != "--minimized" {
		t.Fatalf("command = %q args = %q", task.Command(), task.Arguments())
	}
}

func TestAutostartStatusTracksWindowsTask(t *testing.T) {
	tests := []struct {
		name   string
		exists bool
		xml    string
		want   bool
	}{
		{"enabled", true, autostartTestXML, true},
		{"enabled by default when tag is absent", true, strings.Replace(autostartTestXML, "<Enabled>true</Enabled>", "", 1), true},
		{"missing", false, "", false},
		{"disabled", true, strings.Replace(autostartTestXML, "<Enabled>true</Enabled>", "<Enabled>false</Enabled>", 1), false},
		{"other executable", true, strings.Replace(autostartTestXML, autostartTestExe, `D:\Old\ChromeTranslateRepair.exe`, 1), false},
		{"missing minimized argument", true, strings.Replace(autostartTestXML, "<Arguments>--minimized</Arguments>", "<Arguments></Arguments>", 1), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			autostart := &windowsAutostart{
				taskName: autostartTaskName,
				exePath:  autostartTestExe,
				exists:   func() bool { return test.exists },
				run: func(context.Context, ...string) (string, error) {
					if test.xml == "" {
						return "", errors.New("task not found")
					}
					return test.xml, nil
				},
			}
			status := autostart.Status(context.Background())
			if !status.Supported || status.Enabled != test.want {
				t.Fatalf("status = %+v; want enabled=%v", status, test.want)
			}
		})
	}
}

func TestAutostartSetCreatesLogonTask(t *testing.T) {
	var calls [][]string
	autostart := &windowsAutostart{
		taskName: autostartTaskName,
		exePath:  autostartTestExe,
		exists:   func() bool { return false },
		run: func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, append([]string(nil), args...))
			return "", nil
		},
	}
	if err := autostart.Set(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	joined := strings.Join(calls[0], " ")
	for _, want := range []string{
		"/Create", "/F", "/SC ONLOGON", "/RL HIGHEST",
		"/TN " + autostartTaskName,
		`"` + autostartTestExe + `" --minimized`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("create command %q missing %q", joined, want)
		}
	}

	// Turning autostart off when the task is already absent is a no-op.
	calls = nil
	if err := autostart.Set(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("delete called for a missing task: %q", calls)
	}
}

func TestAutostartSetDeletesExistingTask(t *testing.T) {
	var calls [][]string
	autostart := &windowsAutostart{
		taskName: autostartTaskName,
		exePath:  autostartTestExe,
		exists:   func() bool { return true },
		run: func(_ context.Context, args ...string) (string, error) {
			calls = append(calls, append([]string(nil), args...))
			return "", nil
		},
	}
	if err := autostart.Set(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || strings.Join(calls[0], " ") != "/Delete /F /TN "+autostartTaskName {
		t.Fatalf("delete command = %q", calls)
	}
}
