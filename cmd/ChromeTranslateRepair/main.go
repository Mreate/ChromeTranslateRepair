package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	appName    = "ChromeTranslateRepair"
	appVersion = "1.0.0"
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

type rotatingLogWriter struct {
	mu     sync.Mutex
	path   string
	file   *os.File
	size   int64
	max    int64
	closed bool
}

var activeLogWriter *rotatingLogWriter

func newRotatingLogWriter(path string, max int64) (*rotatingLogWriter, error) {
	file, err := openFileNoFollow(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &rotatingLogWriter{path: path, file: file, size: info.Size(), max: max}, nil
}

func (w *rotatingLogWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	_ = os.Remove(w.path + ".1")
	if err := os.Rename(w.path, w.path+".1"); err != nil && !os.IsNotExist(err) {
		return err
	}
	file, err := openFileNoFollow(w.path)
	if err != nil {
		return err
	}
	w.file = file
	w.size = 0
	return nil
}

func (w *rotatingLogWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.max > 0 && w.size+int64(len(data)) > w.max {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	written, err := w.file.Write(data)
	w.size += int64(written)
	return written, err
}

func (w *rotatingLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file != nil {
		return w.file.Close()
	}
	return nil
}

func closeActiveLog() {
	if activeLogWriter != nil {
		_ = activeLogWriter.Close()
		activeLogWriter = nil
	}
}

func setupLogging(dataDir string) {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[" + appName + "] ")
	path := filepath.Join(dataDir, "portable.log")
	file, err := openFileNoFollow(path)
	if err != nil {
		// Older builds could leave a log with an explicit ACL that denied the
		// current user. The directory still grants delete/create; replace it.
		if os.Remove(path) == nil {
			file, err = openFileNoFollow(path)
		}
	}
	if err != nil {
		// Last resort: a fresh file inherits the already-secured directory ACL.
		file, err = os.CreateTemp(dataDir, "portable-*.log")
	}
	if err != nil {
		return
	}
	logPath := file.Name()
	_ = file.Close()
	writer, err := newRotatingLogWriter(logPath, maxLogSize)
	if err != nil {
		return
	}
	activeLogWriter = writer
	log.SetOutput(writer)
	log.Printf("日志文件：%s", logPath)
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
	cliStdout = newWindowsConsoleWriter(os.Stdout)
	cliStderr = newWindowsConsoleWriter(os.Stderr)
	log.SetOutput(cliStderr)
	if len(os.Args) >= 6 && os.Args[1] == "--watchdog" {
		if parentPID, err := strconv.Atoi(os.Args[2]); err == nil {
			runWatchdog(parentPID, os.Args[3], os.Args[4], os.Args[5])
		}
		return
	}
	if code, handled := runCLI(os.Args[1:]); handled {
		os.Exit(code)
	}
	smoke := os.Getenv("CTR_UI_SMOKE") == "1"
	originalUser = sanitizeAccount(argValue("--user"))

	dataDir := argValue("--data-dir")
	if dataDir == "" {
		dataDir = portableDataDir()
	}
	expectedDataID := argValue("--data-id")
	if _, err := pinDataDir(dataDir, expectedDataID); err != nil {
		showError("Chrome 翻译修复", "数据目录验证失败：\n\n"+err.Error())
		return
	}
	defer closePinnedDataDir()
	dataDir = currentDataDirPath()
	defaultController = newRuntimeController(dataDir)
	var secureErr error
	if err := secureDataDir(dataDir); err != nil {
		secureErr = err
	}
	setupLogging(dataDir)
	if secureErr != nil {
		log.Printf("警告：无法收紧数据目录 ACL：%v", secureErr)
	}
	defer closeActiveLog()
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

	portable := hasArg("--portable")
	serviceOnly := false
	if !portable && hasArg("--desktop-backend") && !smoke {
		if summary, err := queryWindowsServiceStatus(context.Background()); err == nil {
			// Once the MSI has installed the service, the desktop UI always
			// manages translation through it, even while the service is stopped.
			serviceOnly = summary.State != serviceStateNotInstalled
		}
	}

	// A running Service owns the machine-wide translation lease. The desktop
	// backend then becomes management-only and must not acquire or clean that
	// state. Local mode keeps the existing single-owner guard.
	if !smoke && !serviceOnly && !acquireInstance(dataDir) {
		return
	}
	if !serviceOnly {
		writeInstancePID(dataDir)
		defer removeInstancePID(dataDir)
	}

	if smoke {
		log.Printf("界面冒烟测试模式：不会修改 hosts 或证书")
	}
	if hasArg("--desktop-backend") {
		parentPID, _ := strconv.Atoi(argValue("--parent-pid"))
		parentCreated, _ := strconv.ParseInt(argValue("--parent-created"), 10, 64)
		runDesktopBackend(dataDir, smoke, serviceOnly, portable, parentPID, parentCreated)
		return
	}
	showError("Chrome 翻译修复", "请运行 ChromeTranslateRepair.exe 打开管理界面。\n\n命令行操作请使用 ChromeTranslateRepair.CLI.exe --help。")
}
