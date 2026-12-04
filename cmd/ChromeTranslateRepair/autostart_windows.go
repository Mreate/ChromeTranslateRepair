package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	autostartTaskName       = "ChromeTranslateRepair"
	autostartExecutableName = "ChromeTranslateRepair.exe"
	autostartMinimizedFlag  = "--minimized"
	autostartCacheTTL       = 5 * time.Second
)

// autostartStatus describes the current-user logon task used for auto-start.
type autostartStatus struct {
	Enabled   bool   `json:"enabled"`
	Supported bool   `json:"supported"`
	Error     string `json:"error,omitempty"`
}

type autostartControl interface {
	Status(context.Context) autostartStatus
	Set(context.Context, bool) error
}

type windowsAutostart struct {
	mu        sync.Mutex
	cached    autostartStatus
	checkedAt time.Time

	taskName string
	exePath  string
	run      func(context.Context, ...string) (string, error)
	exists   func() bool
}

func newWindowsAutostart() *windowsAutostart {
	exePath, _ := autostartExecutablePath()
	return &windowsAutostart{
		taskName: autostartTaskName,
		exePath:  exePath,
		run:      runSchtasks,
		exists:   func() bool { return autostartTaskExists(autostartTaskName) },
	}
}

// autostartExecutablePath returns the desktop shell next to the backend. The
// backend can run from a temporary folder during smoke tests, in which case no
// shell is present and autostart is reported as unavailable.
func autostartExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(filepath.Dir(exe), autostartExecutableName)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate, nil
	}
	if strings.EqualFold(filepath.Base(exe), autostartExecutableName) {
		return exe, nil
	}
	return "", fmt.Errorf("找不到桌面程序 %s", candidate)
}

func autostartTaskFile(taskName string) string {
	return filepath.Join(systemWindowsDirectory(), "System32", "Tasks", taskName)
}

func autostartTaskExists(taskName string) bool {
	_, err := os.Stat(autostartTaskFile(taskName))
	return err == nil
}

func (a *windowsAutostart) Status(ctx context.Context) autostartStatus {
	a.mu.Lock()
	if !a.checkedAt.IsZero() && time.Since(a.checkedAt) < autostartCacheTTL {
		status := a.cached
		a.mu.Unlock()
		return status
	}
	a.mu.Unlock()

	status := a.query(ctx)
	a.store(status)
	return status
}

func (a *windowsAutostart) store(status autostartStatus) {
	a.mu.Lock()
	a.cached = status
	a.checkedAt = time.Now()
	a.mu.Unlock()
}

func (a *windowsAutostart) query(ctx context.Context) autostartStatus {
	if !a.exists() {
		return autostartStatus{Supported: true}
	}
	output, err := a.run(ctx, "/Query", "/TN", a.taskName, "/XML")
	if err != nil {
		return autostartStatus{Supported: true, Error: err.Error()}
	}
	task, err := parseAutostartTask(output)
	if err != nil {
		return autostartStatus{Supported: true, Error: err.Error()}
	}
	enabled := (task.Settings.Enabled == nil || *task.Settings.Enabled) &&
		sameAutostartTarget(task.Command(), a.exePath) &&
		strings.Contains(strings.ToLower(task.Arguments()), autostartMinimizedFlag)
	return autostartStatus{Enabled: enabled, Supported: true}
}

func (a *windowsAutostart) Set(ctx context.Context, enabled bool) error {
	if enabled {
		exe := a.exePath
		if exe == "" {
			path, err := autostartExecutablePath()
			if err != nil {
				return err
			}
			exe = path
			a.exePath = path
		}
		action := `"` + exe + `" ` + autostartMinimizedFlag
		if _, err := a.run(ctx, "/Create", "/F", "/SC", "ONLOGON", "/RL", "HIGHEST", "/TN", a.taskName, "/TR", action); err != nil {
			return fmt.Errorf("开启开机自启失败：%w", err)
		}
		a.store(autostartStatus{Enabled: true, Supported: true})
		return nil
	}
	if !a.exists() {
		a.store(autostartStatus{Supported: true})
		return nil
	}
	if _, err := a.run(ctx, "/Delete", "/F", "/TN", a.taskName); err != nil {
		return fmt.Errorf("关闭开机自启失败：%w", err)
	}
	a.store(autostartStatus{Supported: true})
	return nil
}

type autostartTask struct {
	Actions struct {
		Exec []struct {
			Command   string `xml:"Command"`
			Arguments string `xml:"Arguments"`
		} `xml:"Exec"`
	} `xml:"Actions"`
	Settings struct {
		Enabled *bool `xml:"Enabled"`
	} `xml:"Settings"`
}

func (t autostartTask) Command() string {
	if len(t.Actions.Exec) == 0 {
		return ""
	}
	return strings.TrimSpace(t.Actions.Exec[0].Command)
}

func (t autostartTask) Arguments() string {
	if len(t.Actions.Exec) == 0 {
		return ""
	}
	return strings.TrimSpace(t.Actions.Exec[0].Arguments)
}

func parseAutostartTask(output string) (autostartTask, error) {
	output = strings.TrimSpace(strings.TrimPrefix(output, utf8BOM))
	if output == "" {
		return autostartTask{}, errors.New("任务计划返回为空")
	}
	var task autostartTask
	decoder := xml.NewDecoder(strings.NewReader(output))
	// schtasks declares UTF-16 in the XML prolog; the bytes are already decoded
	// to a UTF-8 Go string by decodeWindowsToolOutput.
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}
	if err := decoder.Decode(&task); err != nil {
		return autostartTask{}, fmt.Errorf("解析开机自启任务失败：%w", err)
	}
	return task, nil
}

func sameAutostartTarget(command, exePath string) bool {
	if command == "" || exePath == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(command), filepath.Clean(exePath))
}

func runSchtasks(ctx context.Context, args ...string) (string, error) {
	path := filepath.Join(systemWindowsDirectory(), "System32", "schtasks.exe")
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("找不到 schtasks.exe：%w", err)
	}
	command := exec.CommandContext(ctx, path, args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	output, err := command.CombinedOutput()
	decoded := decodeWindowsToolOutput(output)
	if err != nil {
		if detail := windowsOutputDetail(output); detail != "" {
			return decoded, fmt.Errorf("schtasks %s 失败：%w\n%s", args[0], err, detail)
		}
		return decoded, fmt.Errorf("schtasks %s 失败：%w", args[0], err)
	}
	return decoded, nil
}

type smokeAutostart struct{}

func (smokeAutostart) Status(context.Context) autostartStatus {
	return autostartStatus{}
}

func (smokeAutostart) Set(context.Context, bool) error {
	return errors.New("界面冒烟测试模式不会修改开机自启")
}
