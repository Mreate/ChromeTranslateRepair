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
	pin, err := pinDataDir(dir, "")
	if err != nil {
		return err
	}
	dir = pin.path
	current, err := user.Current()
	if err != nil {
		return fmt.Errorf("获取当前用户失败：%w", err)
	}
	icacls := filepath.Join(systemWindowsDirectory(), "System32", "icacls.exe")
	if _, err := os.Stat(icacls); err != nil {
		return fmt.Errorf("找不到 icacls.exe：%w", err)
	}
	args := []string{
		dir,
		"/inheritance:r",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F", // BUILTIN\Administrators
		"/grant:r", "*S-1-5-18:(OI)(CI)F", // NT AUTHORITY\SYSTEM
	}
	// LocalSystem services report the machine account (for example
	// WORKGROUP\PC$) from user.Current(); icacls cannot map that name to a SID.
	// The Administrators/SYSTEM grants above already cover the service.
	if !isServiceAccount(current.Username) {
		args = append(args, "/grant:r", current.Username+":(OI)(CI)F")
	}
	// Grant the launching user last: if that account has since been renamed or
	// removed, the grants above are already in place.
	if originalUser != "" && !strings.EqualFold(originalUser, current.Username) && !isServiceAccount(originalUser) {
		args = append(args, "/grant:r", originalUser+":(OI)(CI)F")
	}
	// icacls is a console program. Running it from this GUI process without
	// hidden flags creates a visible console window; a timeout prevents a
	// stuck ACL call from leaving the startup cleanup worker behind forever.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	reset := exec.CommandContext(ctx, icacls, dir, "/reset")
	reset.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if output, err := reset.CombinedOutput(); err != nil {
		return fmt.Errorf("重置数据目录 ACL 失败：%w\n%s", err, windowsOutputDetail(output))
	}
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
		return fmt.Errorf("设置数据目录 ACL 失败：%w\n%s", err, windowsOutputDetail(output))
	}
	return nil
}

// isServiceAccount reports whether username is a built-in service or machine
// account. icacls cannot resolve the machine account name returned by
// user.Current() inside LocalSystem services; the SID-based grants already
// cover these accounts.
func isServiceAccount(username string) bool {
	name := strings.ToUpper(strings.TrimSpace(username))
	if name == "" {
		return true
	}
	switch name {
	case `NT AUTHORITY\SYSTEM`, `SYSTEM`,
		`NT AUTHORITY\LOCAL SERVICE`, `NT AUTHORITY\NETWORK SERVICE`:
		return true
	}
	return strings.HasSuffix(name, "$")
}
