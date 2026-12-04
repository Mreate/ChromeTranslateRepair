package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const desktopHostClassName = "ChromeTranslateRepairDesktopHost"

var (
	desktopWindowCallback = syscall.NewCallback(desktopWindowProc)
	desktopInstance       *desktopRuntime
)

type desktopRuntime struct {
	hwnd          uintptr
	dataDir       string
	smoke         bool
	web           *desktopWebServer
	parentPID     int
	parentCreated int64
	closeMu       sync.Mutex
	closing       bool
	parentExited  atomic.Bool
	modeMu        sync.RWMutex
	controller    controllerAPI
	serviceOnly   bool
}

type smokeController struct{}

func (smokeController) Snapshot() runtimeSnapshot { return runtimeSnapshot{Phase: phaseDisabled} }
func (smokeController) Enable(context.Context) (*activeService, error) {
	return nil, errors.New("界面冒烟测试模式不会修改系统")
}
func (smokeController) Disable(context.Context) (bool, error) { return false, nil }
func (smokeController) Recover(context.Context) error         { return nil }

type serviceViewController struct{}

func (serviceViewController) Snapshot() runtimeSnapshot { return runtimeSnapshot{Phase: phaseExternal} }
func (serviceViewController) Enable(context.Context) (*activeService, error) {
	return nil, errors.New("Windows 服务正在管理翻译，请先停止服务再使用本地模式")
}
func (serviceViewController) Disable(context.Context) (bool, error) {
	return false, errors.New("Windows 服务正在管理翻译，请使用服务操作")
}
func (serviceViewController) Recover(context.Context) error { return nil }

func (d *desktopRuntime) currentController() controllerAPI {
	d.modeMu.RLock()
	defer d.modeMu.RUnlock()
	return d.controller
}

func (d *desktopRuntime) Snapshot() runtimeSnapshot { return d.currentController().Snapshot() }
func (d *desktopRuntime) Enable(ctx context.Context) (*activeService, error) {
	return d.currentController().Enable(ctx)
}
func (d *desktopRuntime) Disable(ctx context.Context) (bool, error) {
	return d.currentController().Disable(ctx)
}
func (d *desktopRuntime) Recover(ctx context.Context) error {
	return d.currentController().Recover(ctx)
}

func (d *desktopRuntime) closeLocalController(ctx context.Context) error {
	closer, ok := d.currentController().(interface{ Close(context.Context) error })
	if !ok {
		return nil
	}
	return closer.Close(ctx)
}

func (d *desktopRuntime) Mode() string {
	d.modeMu.RLock()
	defer d.modeMu.RUnlock()
	if d.serviceOnly {
		return "service"
	}
	return "local"
}

func (d *desktopRuntime) setServiceOnly(controller controllerAPI) {
	d.modeMu.Lock()
	d.controller = controller
	d.serviceOnly = true
	d.modeMu.Unlock()
}

func (d *desktopRuntime) setLocalMode() {
	d.modeMu.Lock()
	d.controller = defaultController
	d.serviceOnly = false
	d.modeMu.Unlock()
}

func readLogTail(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return "暂无日志"
	}
	defer file.Close()
	const limit = 64 << 10
	info, err := file.Stat()
	if err != nil {
		return "无法读取日志"
	}
	offset := int64(0)
	if info.Size() > limit {
		offset = info.Size() - limit
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "无法读取日志"
	}
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return "无法读取日志"
	}
	return string(data)
}

func (d *desktopRuntime) closeController() {
	if d.smoke || d.Mode() == "service" {
		procPostMessageW.Call(d.hwnd, wmBackendQuit, 0, 0)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.closeLocalController(ctx); err != nil {
		log.Printf("退出清理失败：%v", err)
		// Keep the backend and its authenticated recovery UI alive. The .NET
		// shell observes cleanup_error and lets the user retry instead of
		// reporting a successful exit with hosts still redirected.
		if d.parentExited.Load() {
			// No UI remains to retry. Exit so the existing watchdog can make
			// another best-effort cleanup pass instead of orphaning a listener.
			procPostMessageW.Call(d.hwnd, wmBackendQuit, 0, 0)
			return
		}
		d.closeMu.Lock()
		d.closing = false
		d.closeMu.Unlock()
		return
	}
	// API quit runs on a goroutine. Posting to the hidden window guarantees
	// the quit message is handled on the thread that owns the message loop.
	procPostMessageW.Call(d.hwnd, wmBackendQuit, 0, 0)
}

func (d *desktopRuntime) requestClose() {
	d.closeMu.Lock()
	if d.closing {
		d.closeMu.Unlock()
		return
	}
	d.closing = true
	d.closeMu.Unlock()
	go d.closeController()
}

func (d *desktopRuntime) watchParent() {
	if d.parentPID <= 0 || d.parentCreated <= 0 {
		return
	}
	go func() {
		handle, err := syscall.OpenProcess(processSynchronize|processQueryLimitedInformation, false, uint32(d.parentPID))
		if err != nil {
			if processAlive(d.parentPID) {
				log.Printf("无法监控桌面父进程 %d：%v", d.parentPID, err)
				return
			}
			d.parentExited.Store(true)
			d.requestClose()
			return
		}
		defer syscall.CloseHandle(handle)
		created, err := handleCreationTime(handle)
		if err != nil || created != d.parentCreated {
			log.Printf("桌面父进程身份不匹配，停止监控 PID=%d", d.parentPID)
			return
		}
		result, _, callErr := procWaitForSingleObject.Call(uintptr(handle), uintptr(infiniteWait))
		if uint32(result) != waitObject0 {
			log.Printf("等待桌面父进程 %d 失败：%v", d.parentPID, callErr)
			return
		}
		log.Printf("桌面父进程 %d 已退出，开始清理", d.parentPID)
		d.parentExited.Store(true)
		d.requestClose()
	}()
}

func desktopWindowProc(hwnd uintptr, message uint32, wparam, lparam uintptr) uintptr {
	d := desktopInstance
	if d == nil {
		result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wparam, lparam)
		return result
	}
	switch message {
	case wmActivateInstance:
		// The visible window belongs to the .NET desktop shell. This hidden
		// backend window only exists for lifetime and session-end cleanup.
		return 1
	case wmBackendQuit:
		procPostQuitMessage.Call(0)
		return 0
	case wmClose:
		d.requestClose()
		return 0
	case wmQueryEndSession:
		if !d.smoke && d.Mode() == "local" {
			defaultController.PrepareShutdown()
		}
		return 1
	case wmEndSession:
		if wparam == 0 {
			if !d.smoke && d.Mode() == "local" {
				defaultController.CancelShutdown()
			}
			return 0
		}
		if !d.smoke && d.Mode() == "local" {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := d.closeLocalController(ctx); err != nil {
				log.Printf("系统退出前清理失败：%v", err)
			}
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wparam, lparam)
	return result
}

func runDesktopBackend(dataDir string, smoke bool, serviceOnly bool, parentPID int, parentCreated int64) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	instance, _, _ := procGetModuleHandleW.Call(0)
	className := utf16(desktopHostClassName)
	class := wndClassEx{
		CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		LpfnWndProc:   desktopWindowCallback,
		HInstance:     instance,
		LpszClassName: className,
	}
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		showError("Chrome 翻译修复", fmtDesktopError(err))
		return
	}
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(utf16(appName))), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		showError("Chrome 翻译修复", fmtDesktopError(err))
		return
	}
	d := &desktopRuntime{hwnd: hwnd, dataDir: dataDir, smoke: smoke, parentPID: parentPID, parentCreated: parentCreated, controller: defaultController}
	if smoke {
		d.controller = smokeController{}
	} else if serviceOnly {
		d.controller = serviceViewController{}
		d.serviceOnly = true
	}
	desktopInstance = d
	defer func() { desktopInstance = nil }()
	d.watchParent()
	if ok, _, filterErr := procChangeWindowMessageFilterEx.Call(hwnd, wmActivateInstance, msgfltAllow, 0); ok == 0 {
		log.Printf("警告：无法允许跨权限窗口激活消息：%v", filterErr)
	}

	var services serviceControl = smokeServiceControl{}
	var autostart autostartControl = smokeAutostart{}
	if !smoke {
		services = newDesktopServiceControl(d)
		autostart = newWindowsAutostart()
	}
	ui := newWebUI(d, services, autostart, func() string {
		return readLogTail(filepath.Join(dataDir, "portable.log"))
	}, d.requestClose)
	if smoke {
		ui.token = "smoke"
	}
	web, err := startDesktopWebServer(ui)
	if err != nil {
		showError("Chrome 翻译修复", "无法启动本地管理界面：\n\n"+err.Error())
		return
	}
	d.web = web
	defer web.Close()
	uiURLPath := filepath.Join(dataDir, "ui.url")
	if err := writeFileAtomic(uiURLPath, []byte(web.url), 0600); err != nil {
		log.Printf("写入 UI 地址失败：%v", err)
	}
	defer os.Remove(uiURLPath)
	log.Printf("本地 Web UI 已启动：%s", web.listener.Addr())
	// The .NET shell starts this process with redirected stdout and navigates
	// its embedded WebView2 to this one-time URL. Never launch an external
	// browser from the backend.
	fmt.Fprintf(os.Stdout, "CTR_UI_URL=%s\n", web.url)

	if !smoke && !serviceOnly {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := d.Recover(ctx); err != nil {
				log.Printf("启动清理失败：%v", err)
			}
		}()
		go func() {
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for range ticker.C {
				snapshot := d.Snapshot()
				if snapshot.Failure != nil && snapshot.Phase == phaseEnabled {
					log.Printf("检测到 HTTPS 服务异常，自动关闭翻译：%v", snapshot.Failure)
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					_, _ = d.Disable(ctx)
					cancel()
				}
			}
		}()
	}

	var message winMessage
	for {
		result, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			if int32(result) < 0 {
				log.Printf("GetMessage 失败：%v", err)
			}
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
	}
	if !smoke && d.Mode() == "local" && d.Snapshot().Phase != phaseClosed {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := d.closeLocalController(ctx); err != nil {
			log.Printf("最终退出清理失败：%v", err)
		}
		cancel()
	}
}

func fmtDesktopError(err error) string {
	if err == nil {
		return "未知错误"
	}
	return err.Error()
}
