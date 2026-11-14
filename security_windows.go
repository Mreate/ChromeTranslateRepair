package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// originalUser is the interactive user that launched the non-elevated parent.
// It is passed to the elevated child as --user so the data directory ACL also
// grants that account. Without it, a UAC prompt answered with a different
// administrator account locks the normal user out of portable.log and the
// hosts backup even though they contain no private key.
var originalUser string

// secureDataDir removes inherited ACEs and grants access only to the elevated
// account running the program, the launching user, the Administrators group
// and SYSTEM. On filesystems without ACL support (for example exFAT USB
// sticks) this fails; callers should log the warning and continue, because the
// program no longer stores any private key on disk.
func secureDataDir(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	current, err := user.Current()
	if err != nil {
		return fmt.Errorf("获取当前用户失败：%w", err)
	}
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = `C:\Windows`
	}
	icacls := filepath.Join(systemRoot, "System32", "icacls.exe")
	if _, err := os.Stat(icacls); err != nil {
		return fmt.Errorf("找不到 icacls.exe：%w", err)
	}
	args := []string{
		dir,
		"/inheritance:r",
		"/grant:r", current.Username + ":(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F", // BUILTIN\Administrators
		"/grant:r", "*S-1-5-18:(OI)(CI)F", // NT AUTHORITY\SYSTEM
	}
	// Grant the launching user last: if that account has since been renamed or
	// removed, the grants above are already in place.
	if originalUser != "" && !strings.EqualFold(originalUser, current.Username) {
		args = append(args, "/grant:r", originalUser+":(OI)(CI)F")
	}
	args = append(args,
		"/T",
		"/C", // continue if one legacy file has an explicit ACL
	)
	// icacls is a console program. Running it from this GUI process without
	// hidden flags creates a visible console window; a timeout prevents a
	// stuck ACL call from leaving the startup cleanup worker behind forever.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, icacls, args...)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	output, err := command.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("设置数据目录 ACL 超时")
	}
	if err != nil {
		return fmt.Errorf("设置数据目录 ACL 失败：%w\n%s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
