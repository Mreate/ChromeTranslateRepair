package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type rootOwnership struct {
	SHA256 string `json:"sha256"`
	SHA1   string `json:"sha1"`
}

var rootLedgerPath = defaultRootLedgerPath()
var rootLedgerHardenACL = true

var (
	machineStateDirMu  sync.Mutex
	machineStateDirPin *pinnedDataDir
)

func defaultRootLedgerPath() string {
	return filepath.Join(programDataDirectory(), appName, "owned-roots.json")
}

func loadRootOwnership() ([]rootOwnership, error) {
	data, err := os.ReadFile(rootLedgerPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取根证书所有权记录失败：%w", err)
	}
	var entries []rootOwnership
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("解析根证书所有权记录失败：%w", err)
	}
	return entries, nil
}

func pinMachineStateDir(dir string) error {
	machineStateDirMu.Lock()
	defer machineStateDirMu.Unlock()
	if machineStateDirPin != nil && machineStateDirPin.path == dir {
		return nil
	}
	pin, err := openPinnedDataDir(dir, "")
	if err != nil {
		return err
	}
	if machineStateDirPin != nil && machineStateDirPin.handle != 0 {
		_ = syscall.CloseHandle(machineStateDirPin.handle)
	}
	machineStateDirPin = pin
	return nil
}

func closeMachineStateDir() {
	machineStateDirMu.Lock()
	pin := machineStateDirPin
	machineStateDirPin = nil
	machineStateDirMu.Unlock()
	if pin != nil && pin.handle != 0 && pin.handle != syscall.InvalidHandle {
		_ = syscall.CloseHandle(pin.handle)
	}
}

func ensureMachineStateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("机器状态目录不允许是符号链接：%s", dir)
	}
	if err := pinMachineStateDir(dir); err != nil {
		return err
	}
	if !rootLedgerHardenACL {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	icacls := filepath.Join(systemWindowsDirectory(), "System32", "icacls.exe")
	setOwner := exec.CommandContext(ctx, icacls, dir, "/setowner", "*S-1-5-18")
	setOwner.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if output, err := setOwner.CombinedOutput(); err != nil {
		return fmt.Errorf("设置机器状态目录所有者失败：%w\n%s", err, windowsOutputDetail(output))
	}
	reset := exec.CommandContext(ctx, icacls, dir, "/reset")
	reset.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if output, err := reset.CombinedOutput(); err != nil {
		return fmt.Errorf("重置机器状态目录 ACL 失败：%w\n%s", err, windowsOutputDetail(output))
	}
	command := exec.CommandContext(ctx, icacls,
		dir,
		"/inheritance:r",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
	)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("收紧机器状态目录 ACL 失败：%w\n%s", err, windowsOutputDetail(output))
	}
	return nil
}

func ensureRootLedgerDir() error {
	return ensureMachineStateDir(filepath.Dir(rootLedgerPath))
}

func saveRootOwnership(entries []rootOwnership) error {
	if err := ensureRootLedgerDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(rootLedgerPath, data, 0600)
}

func recordRootOwnership(bundle *certificateBundle) error {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return fmt.Errorf("根证书为空")
	}
	entries, err := loadRootOwnership()
	if err != nil {
		return err
	}
	sha256Sum := sha256.Sum256(bundle.RootDER)
	sha1Sum := sha1.Sum(bundle.RootDER)
	entry := rootOwnership{
		SHA256: hex.EncodeToString(sha256Sum[:]),
		SHA1:   hex.EncodeToString(sha1Sum[:]),
	}
	for _, existing := range entries {
		if existing.SHA256 == entry.SHA256 {
			return nil
		}
	}
	entries = append(entries, entry)
	return saveRootOwnership(entries)
}

func forgetRootOwnership(bundle *certificateBundle) error {
	if bundle == nil || len(bundle.RootDER) == 0 {
		return nil
	}
	entries, err := loadRootOwnership()
	if err != nil {
		return err
	}
	sum := sha256.Sum256(bundle.RootDER)
	target := hex.EncodeToString(sum[:])
	kept := make([]rootOwnership, 0, len(entries))
	for _, entry := range entries {
		if entry.SHA256 != target {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(entries) {
		return nil
	}
	return saveRootOwnership(kept)
}

func ownedRootSHA1Hashes() (map[string]bool, error) {
	entries, err := loadRootOwnership()
	if err != nil {
		return nil, err
	}
	hashes := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.SHA1 != "" {
			hashes[entry.SHA1] = true
		}
	}
	return hashes, nil
}

func clearRootOwnership() error {
	if err := os.Remove(rootLedgerPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除根证书所有权记录失败：%w", err)
	}
	return nil
}
