package main

import (
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procRegisterClassExW            = user32.NewProc("RegisterClassExW")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procPostQuitMessage             = user32.NewProc("PostQuitMessage")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procSendMessageTimeoutW         = user32.NewProc("SendMessageTimeoutW")
	procMessageBoxW                 = user32.NewProc("MessageBoxW")
	procFindWindowW                 = user32.NewProc("FindWindowW")
	procAllowSetForegroundWindow    = user32.NewProc("AllowSetForegroundWindow")
	procChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
	procGetWindowThreadProcessId    = user32.NewProc("GetWindowThreadProcessId")
	procCreateMutexW                = kernel32.NewProc("CreateMutexW")
	procGetModuleHandleW            = kernel32.NewProc("GetModuleHandleW")
	procGetSystemWindowsDirectoryW  = kernel32.NewProc("GetSystemWindowsDirectoryW")
	procGetCurrentProcess           = kernel32.NewProc("GetCurrentProcess")
	procCloseHandle                 = kernel32.NewProc("CloseHandle")
	procShellExecuteW               = shell32.NewProc("ShellExecuteW")
	procOpenProcessToken            = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation         = advapi32.NewProc("GetTokenInformation")
)

const (
	wmClose            = 0x0010
	wmDestroy          = 0x0002
	wmQueryEndSession  = 0x0011
	wmEndSession       = 0x0016
	wmNull             = 0x0000
	wmActivateInstance = 0x8003
	wmBackendQuit      = 0x8004

	smtoBlock       = 0x0001
	smtoAbortIfHung = 0x0002
	msgfltAllow     = 1

	swShowNormal = 1

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbIconError   = 0x00000010
	mbIconWarning = 0x00000030
	idYes         = 6

	errorAlreadyExists = 183
	errorAccessDenied  = 5
)

const uiClassName = desktopHostClassName

var instanceMutex uintptr

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type winMessage struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

func findExistingWindow() uintptr {
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16(uiClassName))), 0)
	return hwnd
}

func activateExistingWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var result uintptr
	ok, _, callErr := procSendMessageTimeoutW.Call(hwnd, wmActivateInstance, 0, 0, smtoBlock|smtoAbortIfHung, 1500, uintptr(unsafe.Pointer(&result)))
	if ok == 0 {
		log.Printf("请求已有窗口显示失败（hwnd=0x%X）：%v", hwnd, callErr)
		return false
	}
	return result != 0
}

func windowResponds(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var result uintptr
	ok, _, _ := procSendMessageTimeoutW.Call(hwnd, wmNull, 0, 0, smtoBlock|smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&result)))
	return ok != 0
}

func windowPID(hwnd uintptr) int {
	if hwnd == 0 {
		return 0
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return int(pid)
}

func terminateWindowProcess(hwnd uintptr) bool {
	pid := windowPID(hwnd)
	if pid == 0 || pid == os.Getpid() {
		return false
	}
	if expected, err := os.Executable(); err == nil {
		if image := processImagePath(pid); image != "" && !strings.EqualFold(filepath.Base(image), filepath.Base(expected)) {
			log.Printf("拒绝结束 PID=%d：映像 %q 与当前程序不符", pid, image)
			return false
		}
	}
	return terminatePID(pid)
}

func focusExistingWindow() bool {
	hwnd := findExistingWindow()
	if hwnd == 0 {
		return false
	}
	if activateExistingWindow(hwnd) {
		return true
	}
	// A responding instance is still a single instance even if an older build
	// does not allow the activation message through UIPI.
	return windowResponds(hwnd)
}

func utf16(text string) *uint16 {
	pointer, _ := syscall.UTF16PtrFromString(text)
	return pointer
}

func systemWindowsDirectory() string {
	var buffer [260]uint16
	length, _, _ := procGetSystemWindowsDirectoryW.Call(uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if length > 0 && length < uintptr(len(buffer)) {
		return syscall.UTF16ToString(buffer[:length])
	}
	if root := strings.TrimSpace(os.Getenv("SystemRoot")); root != "" {
		return root
	}
	return `C:\Windows`
}

func programDataDirectory() string {
	return filepath.Join(filepath.Dir(systemWindowsDirectory()), "ProgramData")
}

func messageBox(text, caption string, flags uint) int {
	result, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(caption))), uintptr(flags))
	return int(result)
}

func showError(caption, text string) {
	messageBox(text, caption, mbOK|mbIconError)
}

func askYesNo(caption, text string) bool {
	return messageBox(text, caption, mbYesNo|mbIconWarning) == idYes
}

func isAdministrator() bool {
	const (
		tokenQuery     = 0x0008
		tokenElevation = 20
	)
	process, _, _ := procGetCurrentProcess.Call()
	var token uintptr
	ok, _, _ := procOpenProcessToken.Call(process, tokenQuery, uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		return false
	}
	defer procCloseHandle.Call(token)
	var elevated uint32
	var returned uint32
	ok, _, _ = procGetTokenInformation.Call(token, tokenElevation, uintptr(unsafe.Pointer(&elevated)), unsafe.Sizeof(elevated), uintptr(unsafe.Pointer(&returned)))
	return ok != 0 && elevated != 0
}

func relaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	params := "--elevated"
	if hasArg("--desktop-backend") {
		params += " --desktop-backend"
	}
	if current, err := user.Current(); err == nil {
		if account := sanitizeAccount(current.Username); account != "" {
			params += ` --user "` + account + `"`
		}
	}
	if dataDir := currentDataDirPath(); dataDir != "" {
		params += ` --data-dir "` + dataDir + `"`
	}
	if dataID := currentDataDirID(); dataID != "" {
		params += ` --data-id "` + dataID + `"`
	}
	if procAllowSetForegroundWindow.Find() == nil {
		procAllowSetForegroundWindow.Call(^uintptr(0))
	}
	result, _, callErr := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(utf16("runas"))), uintptr(unsafe.Pointer(utf16(exe))), uintptr(unsafe.Pointer(utf16(params))), uintptr(unsafe.Pointer(utf16(cwd))), swShowNormal)
	if result <= 32 {
		return fmt.Errorf("启动管理员进程失败（ShellExecute 返回 %d）：%v", result, callErr)
	}
	return nil
}

func alreadyRunning() (bool, error) {
	name := utf16(`Global\ChromeTranslateRepairPortable`)
	handle, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAccessDenied {
			return true, nil
		}
		return false, fmt.Errorf("CreateMutex 失败：%v", lastErr)
	}
	if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		procCloseHandle.Call(handle)
		return true, nil
	}
	instanceMutex = handle
	return false, nil
}

func releaseInstance() {
	if instanceMutex != 0 {
		procCloseHandle.Call(instanceMutex)
		instanceMutex = 0
	}
}

func acquireInstanceQuiet(dataDir string) error {
	deadline := time.Now().Add(12 * time.Second)
	for {
		running, err := alreadyRunning()
		if err != nil {
			return err
		}
		if !running {
			return nil
		}
		if time.Now().After(deadline) {
			return errAdapterAlreadyRunning
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func acquireInstance(dataDir string) bool {
	deadline := time.Now().Add(12 * time.Second)
	for {
		running, err := alreadyRunning()
		if err != nil {
			showError("Chrome 翻译修复", "创建单实例互斥量失败：\n"+err.Error())
			return false
		}
		if !running {
			return true
		}
		if hwnd := findExistingWindow(); hwnd != 0 {
			if activateExistingWindow(hwnd) || windowResponds(hwnd) {
				return false
			}
			pid := windowPID(hwnd)
			message := "检测到旧的程序窗口没有响应。"
			if pid != 0 {
				message = fmt.Sprintf("检测到旧的程序窗口没有响应（PID %d）。", pid)
			}
			if isAdministrator() && askYesNo("旧窗口无响应", message+"\n\n是否结束该进程并重新启动？\n\n如果翻译已开启，结束进程后残留会自动清理。") {
				if terminateWindowProcess(hwnd) {
					time.Sleep(300 * time.Millisecond)
					continue
				}
				showError("Chrome 翻译修复", "结束旧进程失败，请用任务管理器结束后重试。")
			}
			return false
		}
		if time.Now().After(deadline) {
			showStaleInstanceError(dataDir)
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func showStaleInstanceError(dataDir string) {
	logPath := filepath.Join(dataDir, "portable.log")
	expected := ""
	if exe, err := os.Executable(); err == nil {
		expected = filepath.Base(exe)
	}
	pid, alive := readInstancePID(dataDir)
	if alive {
		image := processImagePath(pid)
		if image != "" && expected != "" && strings.EqualFold(filepath.Base(image), expected) {
			showError("Chrome 翻译修复", fmt.Sprintf("程序已经在运行（PID %d），但窗口一直没有响应。\n\n请在任务管理器中结束后重试。\n日志：%s", pid, logPath))
			return
		}
	}
	showError("Chrome 翻译修复", "上一个实例的退出清理可能仍在进行，或有一个无窗口的后台进程占用了单实例锁。\n\n请稍等几秒后重试。\n日志："+logPath)
}
