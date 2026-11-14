package main

import (
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")

	procRegisterClassExW            = user32.NewProc("RegisterClassExW")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procDestroyWindow               = user32.NewProc("DestroyWindow")
	procShowWindow                  = user32.NewProc("ShowWindow")
	procUpdateWindow                = user32.NewProc("UpdateWindow")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procPostQuitMessage             = user32.NewProc("PostQuitMessage")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procSetWindowTextW              = user32.NewProc("SetWindowTextW")
	procEnableWindow                = user32.NewProc("EnableWindow")
	procSendMessageW                = user32.NewProc("SendMessageW")
	procSendMessageTimeoutW         = user32.NewProc("SendMessageTimeoutW")
	procMessageBoxW                 = user32.NewProc("MessageBoxW")
	procLoadIconW                   = user32.NewProc("LoadIconW")
	procLoadCursorW                 = user32.NewProc("LoadCursorW")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop            = user32.NewProc("BringWindowToTop")
	procSetActiveWindow             = user32.NewProc("SetActiveWindow")
	procSetFocus                    = user32.NewProc("SetFocus")
	procSetWindowPos                = user32.NewProc("SetWindowPos")
	procFlashWindowEx               = user32.NewProc("FlashWindowEx")
	procFindWindowW                 = user32.NewProc("FindWindowW")
	procAllowSetForeground          = user32.NewProc("AllowSetForegroundWindow")
	procSetDpiAwareness             = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem             = user32.NewProc("GetDpiForSystem")
	procChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
	procGetWindowThreadProcessId    = user32.NewProc("GetWindowThreadProcessId")
	procSetTimer                    = user32.NewProc("SetTimer")
	procKillTimer                   = user32.NewProc("KillTimer")
	procCreateMutexW                = kernel32.NewProc("CreateMutexW")
	procGetModuleHandleW            = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentProcess           = kernel32.NewProc("GetCurrentProcess")
	procCloseHandle                 = kernel32.NewProc("CloseHandle")
	procShellExecuteW               = shell32.NewProc("ShellExecuteW")
	procOpenProcessToken            = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation         = advapi32.NewProc("GetTokenInformation")
	procCreateFontW                 = gdi32.NewProc("CreateFontW")
)

const (
	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsTabStop     = 0x00010000

	bsPushButton = 0x00000000

	wmCreate           = 0x0001
	wmDestroy          = 0x0002
	wmClose            = 0x0010
	wmQueryEndSession  = 0x0011
	wmEndSession       = 0x0016
	wmCommand          = 0x0111
	wmSetFont          = 0x0030
	wmTimer            = 0x0113
	wmNull             = 0x0000
	wmRemoveTopMost    = 0x8001
	wmOperationDone    = 0x8002
	wmActivateInstance = 0x8003

	smtoBlock       = 0x0001
	smtoAbortIfHung = 0x0002
	msgfltAllow     = 1
	uiTimerID       = 1

	swShow         = 5
	swRestore      = 9
	swShowNormal   = 1
	swpNoSize      = 0x0001
	swpNoMove      = 0x0002
	swpShowWindow  = 0x0040
	colorWindow    = 5
	defaultCharset = 1
	cleartype      = 5
	fwNormal       = 400
	fwBold         = 700

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbIconError   = 0x00000010
	mbIconWarning = 0x00000030
	mbIconInfo    = 0x00000040
	idYes         = 6

	toggleButtonID = 2001
	quitButtonID   = 2002

	errorAlreadyExists = 183
	errorAccessDenied  = 5

	dpiAwarePerMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
)

var uiScale = 1.0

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

type flashInfo struct {
	CbSize  uint32
	Hwnd    uintptr
	DwFlags uint32
	UCount  uint32
	Timeout uint32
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

type opKind int

const (
	opStartupCleanup opKind = iota
	opEnable
	opDisable
)

func (kind opKind) String() string {
	switch kind {
	case opStartupCleanup:
		return "启动清理"
	case opEnable:
		return "开启"
	case opDisable:
		return "关闭"
	default:
		return "未知操作"
	}
}

type opResult struct {
	kind       opKind
	service    *activeService
	disabled   bool
	err        error
	chrome     chromeState
	closeAfter bool
}

type chromeState struct {
	known   bool
	enabled bool
	path    string
}

type mainUI struct {
	hwnd          uintptr
	status        uintptr
	address       uintptr
	hint          uintptr
	toggleBtn     uintptr
	quit          uintptr
	active        *activeService
	dataDir       string
	normalFont    uintptr
	titleFont     uintptr
	busy          bool
	closePending  bool
	smoke         bool
	chrome        chromeState
	cleanupErr    error
	serviceFailed bool
	resultMu      sync.Mutex
	pending       *opResult
}

const uiClassName = "ChromeTranslateRepairPortableUI"

var (
	currentUI       *mainUI
	wndProcCallback = syscall.NewCallback(uiWindowProc)
	instanceMutex   uintptr
)

func raiseWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	hwndTopMost := ^uintptr(0)
	flags := uintptr(swpNoMove | swpNoSize | swpShowWindow)
	// 提权进程通常无法直接抢前台。先置顶几秒保证可见，再恢复正常层级。
	procSetWindowPos.Call(hwnd, hwndTopMost, 0, 0, 0, 0, flags)

	// Do not attach to the foreground thread: AttachThreadInput can block when
	// that thread belongs to a hung application. The topmost window and flash
	// below make the window visible even if Windows refuses the focus change.
	procBringWindowToTop.Call(hwnd)
	procSetActiveWindow.Call(hwnd)
	procSetFocus.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)

	flash := flashInfo{
		CbSize:  uint32(unsafe.Sizeof(flashInfo{})),
		Hwnd:    hwnd,
		DwFlags: 3, // FLASHW_ALL
		UCount:  4,
	}
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&flash)))
	time.AfterFunc(3*time.Second, func() {
		procPostMessageW.Call(hwnd, wmRemoveTopMost, 0, 0)
	})
}

func findExistingWindow() uintptr {
	hwnd, _, _ := procFindWindowW.Call(
		uintptr(unsafe.Pointer(utf16(uiClassName))),
		0,
	)
	return hwnd
}

// activateExistingWindow asks the running instance to bring its own window to
// the foreground. The request is sent with SendMessageTimeout so a hung window
// cannot block this process forever. The running instance allows the custom
// message through UIPI with ChangeWindowMessageFilterEx, which also makes this
// work when the running instance is elevated and this one is not.
func activateExistingWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var result uintptr
	ok, _, callErr := procSendMessageTimeoutW.Call(
		hwnd,
		wmActivateInstance,
		0, 0,
		smtoBlock|smtoAbortIfHung,
		1500,
		uintptr(unsafe.Pointer(&result)),
	)
	if ok == 0 {
		log.Printf("请求已有窗口显示失败（hwnd=0x%X）：%v", hwnd, callErr)
		return false
	}
	return result != 0
}

func windowResponds(hwnd uintptr) bool {
	var result uintptr
	ok, _, _ := procSendMessageTimeoutW.Call(
		hwnd,
		wmNull,
		0, 0,
		smtoBlock|smtoAbortIfHung,
		1000,
		uintptr(unsafe.Pointer(&result)),
	)
	return ok != 0
}

func windowPID(hwnd uintptr) int {
	var pid uint32
	if hwnd == 0 {
		return 0
	}
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return int(pid)
}

func terminateWindowProcess(hwnd uintptr) bool {
	pid := windowPID(hwnd)
	if pid == 0 || pid == os.Getpid() {
		return false
	}
	// The window class name alone is not proof that this is our process.
	if expected, err := os.Executable(); err == nil {
		if image := processImagePath(pid); image != "" && !strings.EqualFold(filepath.Base(image), filepath.Base(expected)) {
			log.Printf("拒绝结束 PID=%d：映像 %q 与当前程序不符", pid, image)
			return false
		}
	}
	log.Printf("尝试结束无响应的旧进程 PID=%d", pid)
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
	// Older builds do not allow the custom message through UIPI. A
	// same-or-higher integrity process can still probe with WM_NULL and raise
	// the window directly; the elevated retry path handles the rest.
	if windowResponds(hwnd) {
		raiseWindow(hwnd)
		return true
	}
	return false
}

func utf16(text string) *uint16 {
	ptr, _ := syscall.UTF16PtrFromString(text)
	return ptr
}

func loword(value uintptr) int {
	return int(value & 0xFFFF)
}

func messageBox(text, caption string, flags uint) int {
	owner := uintptr(0)
	if currentUI != nil {
		owner = currentUI.hwnd
	}
	result, _, _ := procMessageBoxW.Call(owner,
		uintptr(unsafe.Pointer(utf16(text))),
		uintptr(unsafe.Pointer(utf16(caption))),
		uintptr(flags))
	return int(result)
}

func showError(caption, text string) {
	messageBox(text, caption, mbOK|mbIconError)
}

func showInfo(caption, text string) {
	messageBox(text, caption, mbOK|mbIconInfo)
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
	ok, _, _ = procGetTokenInformation.Call(
		token, tokenElevation,
		uintptr(unsafe.Pointer(&elevated)), unsafe.Sizeof(elevated),
		uintptr(unsafe.Pointer(&returned)),
	)
	return ok != 0 && elevated != 0
}

func relaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	// Pass the marker as an argument rather than relying only on an inherited
	// environment variable. This guarantees a failed elevation is visible
	// instead of looping through UAC prompts. Also forward the launching
	// account so the elevated child can keep the portable data directory
	// readable for the normal user.
	params := "--elevated"
	if current, err := user.Current(); err == nil {
		if account := sanitizeAccount(current.Username); account != "" {
			params += ` --user "` + account + `"`
		}
	}
	procAllowSetForeground.Call(^uintptr(0)) // ASFW_ANY
	result, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16("runas"))),
		uintptr(unsafe.Pointer(utf16(exe))),
		uintptr(unsafe.Pointer(utf16(params))),
		uintptr(unsafe.Pointer(utf16(cwd))),
		swShowNormal,
	)
	if result <= 32 {
		return fmt.Errorf("启动管理员进程失败（ShellExecute 返回 %d）：%v", result, callErr)
	}
	return nil
}

func alreadyRunning() (bool, error) {
	// hosts, port 443 and the machine certificate store are shared by all
	// sessions, so the instance mutex must be global rather than Local\.
	name := utf16(`Global\ChromeTranslateRepairPortable`)
	handle, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAccessDenied {
			// The mutex exists but its security descriptor does not let this
			// process open it. Treat that as "another instance owns it".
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

func acquireInstance(dataDir string) bool {
	// A watchdog cleaning up a killed instance holds the same mutex for a few
	// seconds. Retry instead of failing with "already running but no window".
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
			if activateExistingWindow(hwnd) {
				log.Printf("已有实例在运行，已请求其显示窗口")
				return false
			}
			if windowResponds(hwnd) {
				raiseWindow(hwnd)
				log.Printf("已有实例在运行，已直接将其带到前台")
				return false
			}
			pid := windowPID(hwnd)
			message := "检测到旧的程序窗口没有响应。"
			if pid != 0 {
				message = fmt.Sprintf("检测到旧的程序窗口没有响应（PID %d）。", pid)
			}
			if isAdministrator() && askYesNo("旧窗口无响应", message+"\n\n它可能正卡在系统操作中，导致新窗口无法打开。\n是否结束该进程并重新启动？\n\n如果翻译已开启，结束进程后残留会自动清理。") {
				if terminateWindowProcess(hwnd) {
					time.Sleep(300 * time.Millisecond)
					continue
				}
				showError("Chrome 翻译修复", "结束旧进程失败，请用任务管理器结束 ChromeTranslateRepair.exe 后重试。")
			}
			return false
		}

		if time.Now().After(deadline) {
			// Do not terminate a process based only on the PID file: the PID
			// may have been reused after a crash. The message includes the
			// live PID so the user can end it in Task Manager deliberately.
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
			showError("Chrome 翻译修复", fmt.Sprintf(
				"程序已经在运行（PID %d），但窗口一直没有响应。\n\n请在任务管理器中结束该进程后重试。\n日志：%s", pid, logPath))
			return
		}
		// A stale PID file can point at an unrelated process after PID reuse.
		// Do not advise ending it unless the image name matches ours.
		log.Printf("instance.pid 指向 PID %d（映像 %q），与当前程序不符，不视为本程序", pid, image)
	}
	showError("Chrome 翻译修复",
		"上一个实例的退出清理可能仍在进行，或有一个无窗口的后台进程占用了单实例锁。\n\n"+
			"请稍等几秒后重试；如果持续出现，请在任务管理器中结束 ChromeTranslateRepair.exe。\n\n日志："+logPath)
}

func setText(hwnd uintptr, text string) {
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16(text))))
}

func initDPI() {
	// SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
	procSetDpiAwareness.Call(dpiAwarePerMonitorV2)
	if dpi, _, _ := procGetDpiForSystem.Call(); dpi >= 96 {
		uiScale = float64(dpi) / 96.0
	}
}

func dp(value int32) int32 {
	return int32(float64(value) * uiScale)
}

func createFont(height int32, weight int32) uintptr {
	face := utf16("Microsoft YaHei UI")
	font, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0, uintptr(weight),
		0, 0, 0, defaultCharset, 0, 0, cleartype, 0,
		uintptr(unsafe.Pointer(face)),
	)
	return font
}

func createControl(class, text string, style uintptr, x, y, width, height int32, parent uintptr, id uintptr, font uintptr) uintptr {
	instance, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(utf16(class))),
		uintptr(unsafe.Pointer(utf16(text))),
		style,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		parent, id, instance, 0,
	)
	if hwnd != 0 && font != 0 {
		procSendMessageW.Call(hwnd, wmSetFont, font, 1)
	}
	return hwnd
}

func readChromeState() chromeState {
	known, enabled, path := chromeTranslatePreference()
	return chromeState{known: known, enabled: enabled, path: path}
}

// safeChromeState is called after the machine-wide operation already
// succeeded. A panic while reading browser preferences must never turn a
// successful enable/disable into a reported failure, or the UI and the real
// service state would diverge.
func safeChromeState() (state chromeState) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("读取 Chrome 偏好失败：%v", recovered)
		}
	}()
	return readChromeState()
}

func firstLine(text string) string {
	if idx := strings.IndexAny(text, "\r\n"); idx >= 0 {
		text = text[:idx]
	}
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:120]) + "..."
	}
	return text
}

func errText(err error) string {
	if err == nil {
		return "未知错误"
	}
	return err.Error()
}

func (ui *mainUI) logPath() string {
	return filepath.Join(ui.dataDir, "portable.log")
}

func (ui *mainUI) updateUI() {
	chromeOff := ui.chrome.known && !ui.chrome.enabled
	if ui.active == nil {
		setText(ui.address, "本地地址：未监听")
		if ui.cleanupErr != nil {
			setText(ui.status, "状态：未开启（上次残留未清理）")
			setText(ui.hint, "启动清理失败："+firstLine(ui.cleanupErr.Error())+
				"\r\n点击“开启翻译”会再次尝试清理；日志："+ui.logPath())
		} else {
			setText(ui.status, "状态：未开启")
			if chromeOff {
				setText(ui.hint, "注意：Chrome 的网页翻译当前已关闭。请打开 chrome://settings/languages\r\n开启“提供网页翻译/使用 Google 翻译”，然后重启 Chrome。")
			} else {
				setText(ui.hint, "开启时会临时修改 hosts 并信任本地证书；关闭开关或退出程序时自动还原。\r\n若 Chrome 提示无法翻译，请允许该网站的“本地网络访问”。")
			}
		}
		setText(ui.toggleBtn, "开启翻译")
		return
	}
	if ui.serviceFailed {
		setText(ui.status, "状态：服务异常")
		setText(ui.address, "本地地址：HTTPS 服务已停止")
		setText(ui.hint, "本地翻译服务已退出，正在恢复 hosts。\r\n如状态未恢复，请点击“关闭翻译”后重试；日志："+ui.logPath())
		setText(ui.toggleBtn, "关闭翻译")
		return
	}
	if chromeOff {
		setText(ui.status, "状态：已开启（但 Chrome 网页翻译已关闭）")
	} else {
		setText(ui.status, "状态：已开启（Edge 翻译引擎）")
	}
	switch ui.active.ip {
	case localAliasIP:
		setText(ui.address, "本地地址：https://198.18.0.233:443（公网空间别名，无需本地网络授权）")
	case "127.0.233.233":
		setText(ui.address, "本地地址：https://127.0.233.233:443")
	default:
		setText(ui.address, "本地地址：https://[::1]:443（其他地址被占用，已自动使用 IPv6）")
	}
	if chromeOff {
		setText(ui.hint, "请打开 chrome://settings/languages 开启“提供网页翻译/使用 Google 翻译”，\r\n然后完全退出并重启 Chrome。关闭开关或退出程序会恢复 hosts 和证书。")
	} else if ui.active.ip == localAliasIP {
		setText(ui.hint, "Chrome 自带翻译已接管，使用公网空间别名（无需本地网络授权）。\r\n首次开启后请完全退出并重启 Chrome；关闭开关会恢复 hosts 和证书。")
	} else {
		setText(ui.hint, "Chrome 自带翻译已接管。若仍无法翻译，请允许网站的“本地网络访问”。\r\n首次开启后请完全退出并重启 Chrome；关闭开关会恢复 hosts 和证书。")
	}
	setText(ui.toggleBtn, "关闭翻译")
}

func (ui *mainUI) setBusy(busy bool) {
	var toggleValue uintptr
	if !busy {
		toggleValue = 1
	}
	// Keep "退出" enabled even while a background operation runs. Clicking it
	// only records closePending, so the user never sees both buttons greyed out
	// and assume the window is frozen.
	procEnableWindow.Call(ui.toggleBtn, toggleValue)
	procEnableWindow.Call(ui.quit, 1)
}

func (ui *mainUI) toggle() {
	if ui.smoke {
		showInfo("Chrome 翻译修复", "当前是界面冒烟测试模式，不会修改 hosts 或证书。")
		return
	}
	if ui.busy {
		return
	}
	if ui.active == nil {
		log.Printf("用户点击翻译开关：当前已开启=false")
		setText(ui.status, "状态：正在开启...")
		setText(ui.address, "本地地址：正在选择监听地址...")
		ui.startOperation(opEnable, nil, false)
		return
	}
	log.Printf("用户点击翻译开关：当前已开启=true")
	setText(ui.status, "状态：正在关闭...")
	ui.startOperation(opDisable, ui.active, false)
}

// startOperation runs enable/disable/cleanup on a worker goroutine. The window
// message loop never waits for certificate store, hosts or HTTP server work;
// otherwise Windows marks the window as "Not Responding".
func (ui *mainUI) startOperation(kind opKind, current *activeService, closeAfter bool) {
	if ui.busy {
		return
	}
	ui.busy = true
	ui.setBusy(true)
	dataDir := ui.dataDir
	go func() {
		result := opResult{kind: kind, closeAfter: closeAfter}
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("%s操作异常：%v\n%s", kind, recovered, debug.Stack())
				result.err = fmt.Errorf("内部错误：%v", recovered)
				result.service = nil
			}
			ui.deliver(result)
		}()
		switch kind {
		case opStartupCleanup:
			if secureErr := secureDataDir(dataDir); secureErr != nil {
				log.Printf("警告：无法收紧数据目录 ACL：%v", secureErr)
			}
			result.err = cleanupStale(dataDir)
		case opEnable:
			result.service, result.err = enableService(dataDir)
		case opDisable:
			if current == nil {
				result.err = fmt.Errorf("没有可关闭的翻译服务")
			} else {
				result.disabled, result.err = current.disable()
			}
		}
		result.chrome = safeChromeState()
	}()
}

// deliver stores the result before posting the notification, so the UI thread
// never blocks reading a channel and a lost/delayed post can be recovered by
// the periodic timer.
func (ui *mainUI) deliver(result opResult) {
	ui.resultMu.Lock()
	ui.pending = &result
	ui.resultMu.Unlock()
	if posted, _, _ := procPostMessageW.Call(ui.hwnd, wmOperationDone, 0, 0); posted == 0 {
		log.Printf("无法通知界面操作完成，等待定时器重试")
	}
}

func (ui *mainUI) takePending() *opResult {
	ui.resultMu.Lock()
	defer ui.resultMu.Unlock()
	result := ui.pending
	ui.pending = nil
	return result
}

func (ui *mainUI) hasPending() bool {
	ui.resultMu.Lock()
	defer ui.resultMu.Unlock()
	return ui.pending != nil
}

func (ui *mainUI) requestClose() {
	if ui.busy {
		ui.closePending = true
		setText(ui.status, "状态：正在完成当前操作，完成后自动退出...")
		return
	}
	if ui.active == nil {
		procDestroyWindow.Call(ui.hwnd)
		return
	}
	setText(ui.status, "状态：正在关闭...")
	ui.startOperation(opDisable, ui.active, true)
}

func (ui *mainUI) finishOperation() {
	result := ui.takePending()
	if result == nil {
		return
	}
	if !ui.busy {
		log.Printf("忽略过期的后台结果：%s", result.kind)
		return
	}
	ui.busy = false
	ui.setBusy(false)
	if result.chrome.known || result.chrome.path != "" {
		ui.chrome = result.chrome
	}

	switch result.kind {
	case opStartupCleanup:
		if result.err != nil {
			ui.cleanupErr = result.err
			log.Printf("启动清理失败（界面继续运行）：%v", result.err)
		} else {
			ui.cleanupErr = nil
			log.Printf("启动清理完成")
		}
		ui.updateUI()
		if ui.closePending {
			ui.closePending = false
			ui.requestClose()
		}

	case opEnable:
		if result.err != nil {
			log.Printf("开启失败：%v", result.err)
			ui.active = nil
			ui.serviceFailed = false
			ui.updateUI()
			if ui.closePending {
				ui.closePending = false
				procDestroyWindow.Call(ui.hwnd)
				return
			}
			showError("开启失败", errText(result.err)+"\n\n详细日志："+ui.logPath())
			return
		}
		ui.active = result.service
		ui.serviceFailed = false
		ui.cleanupErr = nil
		ui.updateUI()
		if ui.closePending {
			ui.closePending = false
			ui.requestClose()
		}

	case opDisable:
		if result.disabled {
			ui.active = nil
			ui.serviceFailed = false
			ui.updateUI()
			if result.err != nil {
				log.Printf("翻译已关闭，但部分残留清理失败：%v", result.err)
				if result.closeAfter || ui.closePending {
					ui.closePending = false
					procDestroyWindow.Call(ui.hwnd)
					return
				}
				showInfo("已关闭（有残留）", "翻译已关闭，hosts 已恢复。\n但以下清理未完成，退出后监控进程会自动重试：\n\n"+
					errText(result.err)+"\n\n日志："+ui.logPath())
				return
			}
			if result.closeAfter || ui.closePending {
				ui.closePending = false
				procDestroyWindow.Call(ui.hwnd)
			}
			return
		}

		// hosts was not restored; the service is still listening.
		log.Printf("关闭失败：%v", result.err)
		ui.updateUI()
		if result.closeAfter || ui.closePending {
			ui.closePending = false
			if askYesNo("关闭失败", "恢复 hosts 失败，翻译服务仍在运行。\n强制退出会留下 hosts 修改，退出监控进程会尝试清理。仍要退出吗？\n\n"+errText(result.err)) {
				procDestroyWindow.Call(ui.hwnd)
			}
			return
		}
		showError("关闭失败", errText(result.err)+"\n\n请重试；日志："+ui.logPath())
	}
}

// checkHealth notices an HTTPS server that died after enable returned and
// automatically restores hosts instead of leaving Chrome pointed at a dead
// listener.
func (ui *mainUI) checkHealth() {
	if ui.active == nil || ui.busy || ui.serviceFailed {
		return
	}
	if err := ui.active.failure(); err != nil {
		ui.serviceFailed = true
		log.Printf("检测到本地 HTTPS 服务异常退出，自动关闭翻译：%v", err)
		ui.updateUI()
		ui.startOperation(opDisable, ui.active, false)
	}
}

func uiWindowProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	ui := currentUI
	switch message {
	case wmActivateInstance:
		if ui != nil {
			log.Printf("收到另一个实例的显示窗口请求")
			procShowWindow.Call(hwnd, swRestore)
			raiseWindow(hwnd)
		}
		return 1
	case wmRemoveTopMost:
		procSetWindowPos.Call(hwnd, ^uintptr(1), 0, 0, 0, 0, uintptr(swpNoMove|swpNoSize))
		return 0
	case wmOperationDone:
		if ui != nil {
			ui.finishOperation()
		}
		return 0
	case wmTimer:
		if ui != nil && wparam == uiTimerID {
			// Recover a result whose PostMessage was lost, then watch for a
			// listener that died after a successful enable.
			if ui.busy && ui.hasPending() {
				ui.finishOperation()
			}
			ui.checkHealth()
		}
		return 0
	case wmCommand:
		if ui != nil && lparam != 0 {
			switch loword(wparam) {
			case toggleButtonID:
				ui.toggle()
			case quitButtonID:
				procSendMessageW.Call(hwnd, wmClose, 0, 0)
			}
		}
		return 0
	case wmClose:
		if ui != nil {
			ui.requestClose()
			return 0
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmQueryEndSession:
		// Only answer the question. If this app restored hosts here and another
		// application canceled the shutdown, we would leave a running service
		// with hosts no longer pointing at it.
		sessionEnding.Store(true)
		return 1
	case wmEndSession:
		if wparam == 0 {
			// The shutdown was canceled; allow future enable attempts again.
			sessionEnding.Store(false)
			return 0
		}
		if ui != nil && !ui.smoke {
			// The session is really ending. Restore hosts even if the enable
			// worker had not finished updating ui.active yet. A certificate
			// left behind is removed by cleanupStale on the next start or by
			// the watchdog.
			if needs, err := hostsNeedsCleanup(hostsPath()); err == nil && needs {
				log.Printf("系统会话结束，恢复 hosts")
				if err := updateHosts(ui.dataDir, false, ""); err != nil {
					log.Printf("系统退出前恢复 hosts 失败：%v", err)
				}
			}
		}
		return 0
	case wmDestroy:
		procKillTimer.Call(hwnd, uiTimerID)
		procPostQuitMessage.Call(0)
		return 0
	}
	result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wparam, lparam)
	return result
}

func runUI(dataDir string, smoke bool) {
	// Windows binds a window to the thread that created it and only dispatches
	// that thread's queue. Without LockOSThread the Go scheduler can migrate
	// this goroutine to another OS thread, leaving the window with nobody
	// pumping its messages: the classic "window is not responding" freeze.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	initDPI()
	instance, _, _ := procGetModuleHandleW.Call(0)
	className := utf16(uiClassName)

	ui := &mainUI{dataDir: dataDir, smoke: smoke}
	currentUI = ui
	ui.normalFont = createFont(-int32(float64(17)*uiScale), fwNormal)
	ui.titleFont = createFont(-int32(float64(24)*uiScale), fwBold)

	class := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   wndProcCallback,
		HInstance:     instance,
		HIcon:         loadIcon(32512),
		HCursor:       loadCursor(32512),
		HbrBackground: colorWindow + 1,
		LpszClassName: className,
	}
	atom, _, classErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		log.Printf("RegisterClassEx 失败：%v", classErr)
		showError("Chrome 翻译修复", fmt.Sprintf("创建窗口失败：%v", classErr))
		return
	}

	screenWidth, _, _ := procGetSystemMetrics.Call(0)
	screenHeight, _, _ := procGetSystemMetrics.Call(1)
	width, height := dp(580), dp(320)
	x := (int32(screenWidth) - width) / 2
	y := (int32(screenHeight) - height) / 2
	log.Printf("UI 位置：screen=%dx%d scale=%.2f window=%dx%d at %d,%d",
		screenWidth, screenHeight, uiScale, width, height, x, y)
	style := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16("Chrome 网页翻译 → Edge 引擎（便携版）"))),
		style,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		log.Printf("CreateWindowEx 失败：%v", createErr)
		showError("Chrome 翻译修复", fmt.Sprintf("创建窗口失败：%v", createErr))
		return
	}
	ui.hwnd = hwnd

	// Allow a medium-integrity second instance to ask this (possibly elevated)
	// window to come to the foreground. Without this, UIPI silently drops the
	// request and double-clicking the exe appears to do nothing. Do this before
	// ShowWindow to shrink the window where the message could be dropped.
	if ok, _, filterErr := procChangeWindowMessageFilterEx.Call(hwnd, wmActivateInstance, msgfltAllow, 0); ok == 0 {
		log.Printf("警告：无法允许跨权限窗口激活消息：%v", filterErr)
	}

	createControl("STATIC", "Chrome 网页翻译 → Edge 引擎", wsChild|wsVisible, dp(24), dp(18), dp(520), dp(32), hwnd, 0, ui.titleFont)
	ui.status = createControl("STATIC", "状态：未开启", wsChild|wsVisible, dp(24), dp(64), dp(520), dp(26), hwnd, 0, ui.normalFont)
	ui.address = createControl("STATIC", "本地地址：未监听", wsChild|wsVisible, dp(24), dp(96), dp(520), dp(26), hwnd, 0, ui.normalFont)
	ui.hint = createControl("STATIC", "", wsChild|wsVisible, dp(24), dp(132), dp(520), dp(54), hwnd, 0, ui.normalFont)
	ui.toggleBtn = createControl("BUTTON", "开启翻译", wsChild|wsVisible|wsTabStop|bsPushButton, dp(24), dp(220), dp(200), dp(42), hwnd, toggleButtonID, ui.normalFont)
	ui.quit = createControl("BUTTON", "退出", wsChild|wsVisible|wsTabStop|bsPushButton, dp(244), dp(220), dp(110), dp(42), hwnd, quitButtonID, ui.normalFont)

	// Show the cleanup status before the window becomes visible and kick the
	// cleanup off in the background. The window appears immediately; hosts and
	// certificate cleanup can no longer delay startup.
	if smoke {
		ui.updateUI()
	} else {
		setText(ui.status, "状态：正在清理上次退出状态...")
		setText(ui.address, "本地地址：未监听")
		setText(ui.hint, "窗口已打开，正在后台清理上次可能残留的 hosts/证书。\r\n清理完成后即可开启翻译。")
		ui.startOperation(opStartupCleanup, nil, false)
	}

	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)

	procSetTimer.Call(hwnd, uiTimerID, 500, 0)
	raiseWindow(hwnd)

	var msg winMessage
	for {
		result, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) <= 0 {
			if int32(result) < 0 {
				log.Printf("GetMessage 失败：%v", err)
			}
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	log.Printf("界面消息循环结束")
}

func loadIcon(id uintptr) uintptr {
	icon, _, _ := procLoadIconW.Call(0, id)
	return icon
}

func loadCursor(id uintptr) uintptr {
	cursor, _, _ := procLoadCursorW.Call(0, id)
	return cursor
}
