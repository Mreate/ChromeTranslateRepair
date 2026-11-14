package main

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	appName    = "ChromeTranslateRepair"
	appVersion = "0.4.1-portable"
	maxLogSize = 5 << 20
)

func dirWritable(dir string) bool {
	file, err := os.CreateTemp(dir, ".ctr-write-test-*")
	if err != nil {
		return false
	}
	name := file.Name()
	_ = file.Close()
	_ = os.Remove(name)
	return true
}

func portableDataDir() string {
	var dir string
	if env := os.Getenv("CTR_DATA_DIR"); env != "" && os.MkdirAll(env, 0700) == nil && dirWritable(env) {
		dir = env
	}
	if dir == "" {
		if exe, err := os.Executable(); err == nil {
			candidate := filepath.Join(filepath.Dir(exe), "data")
			if os.MkdirAll(candidate, 0700) == nil && dirWritable(candidate) {
				dir = candidate
			}
		}
	}
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = "."
		}
		dir = filepath.Join(base, appName, "portable-data")
		_ = os.MkdirAll(dir, 0700)
	}
	// The watchdog is launched with this path as an argument; make sure a
	// relative CTR_DATA_DIR cannot resolve differently in the child.
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir
}

func setupLogging(dataDir string) {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[" + appName + "] ")
	path := filepath.Join(dataDir, "portable.log")
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogSize {
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		// Older builds could leave a log with an explicit ACL that denied the
		// current user. The directory still grants delete/create; replace it.
		if os.Remove(path) == nil {
			file, err = os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		}
	}
	if err != nil {
		// Last resort: a fresh file inherits the already-secured directory ACL.
		file, err = os.CreateTemp(dataDir, "portable-*.log")
	}
	if err != nil {
		return
	}
	log.SetOutput(file)
	log.Printf("日志文件：%s", file.Name())
}

func hasArg(name string) bool {
	for _, arg := range os.Args[1:] {
		if arg == name {
			return true
		}
	}
	return false
}

func argValue(name string) string {
	for i := 1; i+1 < len(os.Args); i++ {
		if os.Args[i] == name {
			return os.Args[i+1]
		}
	}
	return ""
}

func sanitizeAccount(account string) string {
	account = strings.TrimSpace(account)
	if account == "" || strings.HasPrefix(account, "--") || strings.ContainsAny(account, ":\"\r\n/") {
		return ""
	}
	return account
}

func main() {
	if len(os.Args) >= 4 && os.Args[1] == "--watchdog" {
		if parentPID, err := strconv.Atoi(os.Args[2]); err == nil {
			runWatchdog(parentPID, os.Args[3])
		}
		return
	}
	smoke := os.Getenv("CTR_UI_SMOKE") == "1"
	originalUser = sanitizeAccount(argValue("--user"))

	dataDir := portableDataDir()
	setupLogging(dataDir)
	log.Printf("启动版本 %s，管理员=%v，数据目录=%s", appVersion, isAdministrator(), dataDir)

	elevated := hasArg("--elevated") || os.Getenv("CTR_ELEVATED") == "1"

	// Check for an existing window before asking for elevation. Otherwise every
	// second launch would show another UAC prompt just to discover the first
	// instance. The message is allowed through UIPI by the running instance.
	if !smoke && !isAdministrator() {
		if focusExistingWindow() {
			log.Printf("已有实例在运行，已请求其显示窗口")
			return
		}
		if elevated {
			showError("Chrome 翻译修复", "提权后仍未获得管理员权限，请检查 UAC/组策略后重试。")
			return
		}
		if err := relaunchElevated(); err != nil {
			showError("Chrome 翻译修复", "需要管理员权限修改 hosts。\n\n"+err.Error())
		}
		return
	}

	// Acquire the instance mutex before touching shared state. A watchdog that
	// is still cleaning up a killed instance holds the same mutex briefly; wait
	// for it instead of showing a misleading "already running" error.
	if !acquireInstance(dataDir) {
		return
	}
	writeInstancePID(dataDir)
	defer removeInstancePID(dataDir)

	if smoke {
		log.Printf("界面冒烟测试模式：不会修改 hosts 或证书")
	}
	runUI(dataDir, smoke)
}
