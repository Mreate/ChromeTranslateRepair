package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procWaitForSingleObject        = kernel32.NewProc("WaitForSingleObject")
	procTerminateProcess           = kernel32.NewProc("TerminateProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procGetProcessTimes            = kernel32.NewProc("GetProcessTimes")
)

const (
	processTerminate               = 0x0001
	processQueryLimitedInformation = 0x1000
	processSynchronize             = 0x00100000
	infiniteWait                   = 0xFFFFFFFF
	createNoWindow                 = 0x08000000
	waitTimeout                    = 258
	waitObject0                    = 0
)

var (
	watchdogMu   sync.Mutex
	watchdogProc *os.Process
)

// startWatchdog launches a hidden child that waits for this process to exit.
// If the UI process is force-killed, the child restores hosts, removes the
// certificate and alias, and exits. It is started before any machine-wide
// state is modified, so a crash during enable also leaves a cleaner behind.
func startWatchdog(dataDir, dataID string) (*os.Process, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	created, err := processCreationTime(os.Getpid())
	if err != nil {
		return nil, fmt.Errorf("读取主进程创建时间失败：%w", err)
	}
	command := exec.Command(exe, "--watchdog", strconv.Itoa(os.Getpid()), dataDir, dataID, strconv.FormatInt(created, 10))
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	return command.Process, nil
}

// ensureWatchdog starts the cleaner once per process. Reusing it prevents
// repeated failed enable attempts from accumulating waiting processes.
func ensureWatchdog(dataDir, dataID string) error {
	watchdogMu.Lock()
	defer watchdogMu.Unlock()
	if watchdogProc != nil {
		if processAlive(watchdogProc.Pid) {
			return nil
		}
		log.Printf("退出清理监控进程已退出，重新启动")
		_ = watchdogProc.Release()
		watchdogProc = nil
	}
	proc, err := startWatchdog(dataDir, dataID)
	if err != nil {
		return err
	}
	watchdogProc = proc
	log.Printf("退出清理监控已启动（pid=%d）", proc.Pid)
	return nil
}

// stopWatchdog is called only after a fully successful disable. If any cleanup
// step failed the watchdog is deliberately left alive so it can retry after the
// main process exits.
func stopWatchdog() {
	watchdogMu.Lock()
	proc := watchdogProc
	watchdogProc = nil
	watchdogMu.Unlock()
	if proc == nil {
		return
	}
	// The watchdog only acts after this process exits, so terminating it here
	// is safe. Do not Wait: if TerminateProcess somehow fails, Wait would block
	// while the child is still waiting for this process to exit.
	// Access denied usually means the watchdog has already exited or is about
	// to exit with this process; its cleanup is idempotent, so this is benign.
	if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.Errno(errorAccessDenied)) {
		log.Printf("结束退出清理监控进程失败：%v", err)
	}
	_ = proc.Release()
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := syscall.OpenProcess(processSynchronize, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	result, _, _ := procWaitForSingleObject.Call(uintptr(handle), 0)
	return uint32(result) == waitTimeout
}

func filetimeValue(value syscall.Filetime) int64 {
	return int64(value.LowDateTime) | int64(value.HighDateTime)<<32
}

func handleCreationTime(handle syscall.Handle) (int64, error) {
	var creation, exit, kernel, user syscall.Filetime
	ok, _, callErr := procGetProcessTimes.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&creation)),
		uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if ok == 0 {
		return 0, callErr
	}
	return filetimeValue(creation), nil
}

func processCreationTime(pid int) (int64, error) {
	if pid <= 0 {
		return 0, fmt.Errorf("无效进程 PID：%d", pid)
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(handle)
	return handleCreationTime(handle)
}

// processImagePath is only used to avoid advising the user to end an unrelated
// process whose PID happens to match a stale instance.pid file.
func processImagePath(pid int) string {
	if pid <= 0 {
		return ""
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(handle)
	var buffer [1024]uint16
	size := uint32(len(buffer))
	ok, _, _ := procQueryFullProcessImageNameW.Call(
		uintptr(handle),
		0,
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 || size == 0 {
		return ""
	}
	return syscall.UTF16ToString(buffer[:size])
}

func terminatePID(pid int) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	handle, err := syscall.OpenProcess(processTerminate|processSynchronize, false, uint32(pid))
	if err != nil {
		log.Printf("结束进程 %d 失败：%v", pid, err)
		return false
	}
	defer syscall.CloseHandle(handle)
	ok, _, callErr := procTerminateProcess.Call(uintptr(handle), 1)
	if ok == 0 {
		log.Printf("结束进程 %d 失败：%v", pid, callErr)
		return false
	}
	_, _, _ = procWaitForSingleObject.Call(uintptr(handle), 5000)
	return true
}

func writeInstancePID(dataDir string) {
	path := filepath.Join(dataDir, "instance.pid")
	if err := writeFileAtomic(path, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		log.Printf("写入实例 PID 失败（忽略）：%v", err)
	}
}

func removeInstancePID(dataDir string) {
	_ = os.Remove(filepath.Join(dataDir, "instance.pid"))
}

// readInstancePID is only diagnostic. It lets a second launch explain whether
// the single-instance mutex is held by a live process or by the watchdog that
// is still cleaning up after a killed instance.
func readInstancePID(dataDir string) (int, bool) {
	data, err := os.ReadFile(filepath.Join(dataDir, "instance.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return pid, false
	}
	return pid, processAlive(pid)
}

func runWatchdog(parentPID int, dataDir, dataID, parentCreated string) {
	expectedCreated, err := strconv.ParseInt(strings.TrimSpace(parentCreated), 10, 64)
	if err != nil || expectedCreated <= 0 {
		return
	}
	if _, err := pinDataDir(dataDir, dataID); err != nil {
		return
	}
	defer closePinnedDataDir()
	file, err := openFileNoFollow(filepath.Join(dataDir, "watchdog.log"))
	if err == nil {
		defer file.Close()
		log.SetOutput(file)
	}
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[watchdog] ")

	handle, err := syscall.OpenProcess(processSynchronize, false, uint32(parentPID))
	if err != nil {
		// The parent may have exited between CreateProcess and this call. The
		// process handle would have been the only reliable way to wait, so
		// clean immediately rather than leaving residue. If access is denied
		// the parent may still be running with the service enabled; cleaning
		// then would break a working session, so leave it to the next launch.
		if errno, ok := err.(syscall.Errno); ok && errno == errorAccessDenied {
			log.Printf("无法打开主进程 %d（访问被拒绝）；为避免清理正在运行的服务，退出", parentPID)
			return
		}
		log.Printf("无法打开主进程 %d（可能已退出）：%v；直接清理", parentPID, err)
	} else {
		defer syscall.CloseHandle(handle)
		actualCreated, timeErr := handleCreationTime(handle)
		if timeErr != nil || actualCreated != expectedCreated {
			log.Printf("主进程 %d 的创建时间不匹配，PID 可能已复用；退出而不清理", parentPID)
			return
		}
		result, _, callErr := procWaitForSingleObject.Call(uintptr(handle), uintptr(infiniteWait))
		if uint32(result) != waitObject0 {
			log.Printf("等待主进程 %d 失败（结果 0x%X）：%v；为避免清理正在运行的服务，退出", parentPID, uint32(result), callErr)
			return
		}
		log.Printf("主进程 %d 已退出，开始清理", parentPID)
	}

	running, err := alreadyRunning()
	if err != nil {
		log.Printf("无法获取清理互斥量：%v", err)
		return
	}
	if running {
		log.Printf("已有新的程序实例在运行，跳过清理")
		return
	}
	// alreadyRunning created and retained the global instance mutex. Holding it
	// until this process exits prevents a new instance from enabling the
	// service while this cleanup is still removing the old state.
	if err := cleanupStale(dataDir); err != nil {
		log.Printf("退出后清理失败：%v", err)
		return
	}
	log.Printf("退出后清理完成")
}
