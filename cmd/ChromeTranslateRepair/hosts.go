package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	hostsBegin   = "# ChromeTranslateRepair BEGIN"
	hostsEnd     = "# ChromeTranslateRepair END"
	oldHostsMark = "# CTR-OLD: "
	// splitHostsMark identifies the active remainder of a hosts line that also
	// contained a translation hostname. It lets uninstall remove the temporary
	// remainder after restoring the original line from CTR-OLD.
	splitHostsMark = "# CTR-SPLIT"
)

var (
	targetHosts = map[string]bool{
		"translate.googleapis.com":    true,
		"translate-pa.googleapis.com": true,
	}
	hostsMu sync.Mutex
)

func hostsPath() string {
	return filepath.Join(systemWindowsDirectory(), `System32\drivers\etc\hosts`)
}

// partitionHostsLine separates translation aliases from other aliases on the
// same valid hosts line. The returned active line keeps non-target aliases and
// any inline comment; targeted reports whether at least one translation alias
// was removed.
func partitionHostsLine(line string) (active string, targeted bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return line, false
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 2 {
		return line, false
	}
	comment := ""
	if index := strings.Index(trimmed, "#"); index >= 0 {
		comment = trimmed[index:]
	}
	kept := []string{fields[0]}
	for _, host := range fields[1:] {
		if strings.HasPrefix(host, "#") {
			break
		}
		if targetHosts[strings.ToLower(host)] {
			targeted = true
			continue
		}
		kept = append(kept, host)
	}
	if !targeted {
		return line, false
	}
	if len(kept) == 1 {
		return "", true
	}
	active = strings.Join(kept, " ")
	if comment != "" {
		active += " " + comment
	}
	return active, true
}

// hostsHasManagedBlock reports whether the data contains our block, a saved
// original rule, or a temporary split line.
func hostsHasManagedBlock(data []byte) bool {
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == hostsBegin || trimmed == hostsEnd {
			return true
		}
		if strings.HasPrefix(line, oldHostsMark) || strings.Contains(trimmed, splitHostsMark) {
			return true
		}
	}
	return false
}

// hostsNeedsCleanup reports whether the file contains our block or any saved
// original rule. It intentionally does not rewrite hosts when the user merely
// has their own unrelated translate entries.
func hostsNeedsCleanup(path string) (bool, error) {
	hostsMu.Lock()
	defer hostsMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return hostsHasManagedBlock(data), nil
}

func validateManagedBlocks(lines []string) error {
	inBlock := false
	blocks := 0
	for index, line := range lines {
		switch strings.TrimSpace(line) {
		case hostsBegin:
			if inBlock {
				return fmt.Errorf("hosts 第 %d 行出现嵌套的 %s", index+1, hostsBegin)
			}
			inBlock = true
			blocks++
		case hostsEnd:
			if !inBlock {
				return fmt.Errorf("hosts 第 %d 行出现孤立的 %s", index+1, hostsEnd)
			}
			inBlock = false
		}
	}
	if inBlock {
		return fmt.Errorf("hosts 中的 %s 没有对应的 %s，拒绝修改", hostsBegin, hostsEnd)
	}
	if blocks > 1 {
		return fmt.Errorf("hosts 中出现多个 %s 块，拒绝修改", hostsBegin)
	}
	return nil
}

func savedOriginals(lines []string) []string {
	var originals []string
	for _, line := range lines {
		if strings.HasPrefix(line, oldHostsMark) {
			originals = append(originals, strings.TrimPrefix(line, oldHostsMark))
		}
	}
	return originals
}

func splitLineMatchesOriginal(line string, originals []string) bool {
	base := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), splitHostsMark))
	for _, original := range originals {
		active, targeted := partitionHostsLine(original)
		if targeted && strings.TrimSpace(active) == base {
			return true
		}
	}
	return false
}

func updateHosts(dataDir string, install bool, address string) error {
	return updateHostsAt(hostsPath(), dataDir, install, address)
}

// updateHostsAt manages only our marked block. Existing rules for the same
// hosts are saved as CTR-OLD comments and restored when translation is turned
// off. Unrelated aliases on a shared line remain active while translation is on.
func updateHostsAt(path, dataDir string, install bool, address string) error {
	hostsMu.Lock()
	defer hostsMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取 hosts 失败（需要管理员权限）：%w", err)
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if err := validateManagedBlocks(lines); err != nil {
		return err
	}
	originals := savedOriginals(lines)
	if install {
		backup := filepath.Join(dataDir, "hosts.initial-backup")
		if _, statErr := os.Stat(backup); os.IsNotExist(statErr) {
			if err = writeFileAtomic(backup, data, 0600); err != nil {
				return fmt.Errorf("备份 hosts 失败：%w", err)
			}
		}
	}

	kept := make([]string, 0, len(lines)+8)
	var oldRules []string
	inBlock := false
	for _, line := range lines {
		switch strings.TrimSpace(line) {
		case hostsBegin:
			inBlock = true
			continue
		case hostsEnd:
			inBlock = false
			continue
		}
		if inBlock {
			if strings.HasPrefix(line, oldHostsMark) {
				if install {
					oldRules = append(oldRules, line)
				} else {
					kept = append(kept, strings.TrimPrefix(line, oldHostsMark))
				}
			}
			continue
		}
		if strings.HasPrefix(line, oldHostsMark) {
			if install {
				// Keep a marker from an earlier interrupted uninstall so a later
				// uninstall can still restore the original rule.
				kept = append(kept, line)
			} else {
				kept = append(kept, strings.TrimPrefix(line, oldHostsMark))
			}
			continue
		}
		if strings.Contains(strings.TrimSpace(line), splitHostsMark) {
			if install {
				kept = append(kept, line)
			} else if splitLineMatchesOriginal(line, originals) {
				// The complete original line is restored from CTR-OLD.
				continue
			} else {
				// Preserve the non-target mapping even if its CTR-OLD line was
				// externally removed; only drop our temporary marker.
				kept = append(kept, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), splitHostsMark)))
			}
			continue
		}
		if install {
			if active, targeted := partitionHostsLine(line); targeted {
				oldRules = append(oldRules, oldHostsMark+line)
				if active != "" {
					kept = append(kept, active+" "+splitHostsMark)
				}
				continue
			}
		}
		kept = append(kept, line)
	}

	if install {
		for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
			kept = kept[:len(kept)-1]
		}
		kept = append(kept, "", hostsBegin)
		kept = append(kept, oldRules...)
		kept = append(kept,
			address+" translate.googleapis.com",
			address+" translate-pa.googleapis.com",
			hostsEnd,
			"",
		)
	}
	output := strings.Join(kept, "\r\n")
	if output == string(data) {
		return nil
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("确认 hosts 未被并发修改失败：%w", err)
	}
	if !bytes.Equal(current, data) {
		return fmt.Errorf("hosts 在操作期间被其他程序修改，请重试")
	}
	if err = writeFileAtomic(path, []byte(output), 0644); err != nil {
		return fmt.Errorf("写入 hosts 失败（需要管理员权限）：%w", err)
	}

	// Verify the on-disk result. Antivirus filters and other hosts managers
	// can race with the atomic replace; reporting this lets the UI keep the
	// service alive or retry instead of claiming success.
	written, readErr := os.ReadFile(path)
	if readErr != nil {
		return fmt.Errorf("确认 hosts 写入结果失败：%w", readErr)
	}
	if !bytes.Equal(written, []byte(output)) {
		return fmt.Errorf("hosts 写入结果与预期不一致，可能被其他程序并发修改，请重试")
	}
	return nil
}

// writeFileAtomic writes through a temporary file in the same directory and
// replaces the target, so a crash or power loss cannot leave a truncated hosts
// file. On Windows os.Rename replaces an existing file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".chrome-translate-repair-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpName, perm)

	var renameErr error
	for attempt := 0; attempt < 5; attempt++ {
		renameErr = os.Rename(tmpName, path)
		if renameErr == nil {
			return nil
		}
		if !retryableHostsError(renameErr) {
			break
		}
		time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
	}
	return renameErr
}

func retryableHostsError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case 5, 32, 33: // access denied, sharing violation, lock violation
		return true
	default:
		return false
	}
}
