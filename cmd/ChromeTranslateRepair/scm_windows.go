package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	windowsServiceName        = "ChromeTranslateRepair"
	windowsServiceDisplayName = "Chrome Translate Repair"
	serviceCreateNoWindow     = 0x08000000

	serviceStateUnknown         = "unknown"
	serviceStateNotInstalled    = "not_installed"
	serviceStateStopped         = "stopped"
	serviceStateStartPending    = "start_pending"
	serviceStateStopPending     = "stop_pending"
	serviceStateRunning         = "running"
	serviceStateContinuePending = "continue_pending"
	serviceStatePausePending    = "pause_pending"
	serviceStatePaused          = "paused"
)

var (
	errServiceNotInstalled = errors.New("Windows service is not installed")
	errServiceNotActive    = errors.New("Windows service is not active")
	scmAdvapi32            = syscall.NewLazyDLL("advapi32.dll")

	procStartServiceCtrlDispatcherW   = scmAdvapi32.NewProc("StartServiceCtrlDispatcherW")
	procRegisterServiceCtrlHandlerExW = scmAdvapi32.NewProc("RegisterServiceCtrlHandlerExW")
	procSetServiceStatus              = scmAdvapi32.NewProc("SetServiceStatus")
)

const (
	svcTypeWin32OwnProcess = 0x00000010

	svcStateStopped      = 0x00000001
	svcStateStartPending = 0x00000002
	svcStateStopPending  = 0x00000003
	svcStateRunning      = 0x00000004

	svcAcceptStop     = 0x00000001
	svcAcceptShutdown = 0x00000004

	svcControlStop        = 0x00000001
	svcControlInterrogate = 0x00000004
	svcControlShutdown    = 0x00000005

	errorServiceSpecific = 0x0000042A
)

type serviceTableEntry struct {
	serviceName *uint16
	serviceProc uintptr
}

type win32ServiceStatus struct {
	serviceType         uint32
	currentState        uint32
	controlsAccepted    uint32
	win32ExitCode       uint32
	serviceSpecificCode uint32
	checkPoint          uint32
	waitHint            uint32
}

func scExePath() (string, error) {
	path := filepath.Join(systemWindowsDirectory(), "System32", "sc.exe")
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("find sc.exe: %w", err)
	}
	return path, nil
}

func runSC(ctx context.Context, args ...string) (string, error) {
	path, err := scExePath()
	if err != nil {
		return "", err
	}
	command := exec.CommandContext(ctx, path, args...)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: serviceCreateNoWindow,
	}
	output, err := command.CombinedOutput()
	decoded := decodeWindowsToolOutput(output)
	if err == nil {
		return decoded, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		switch exitError.ExitCode() {
		case 1060:
			return decoded, errServiceNotInstalled
		case 1062:
			return decoded, errServiceNotActive
		}
	}
	detail := windowsOutputDetail(output)
	if detail != "" {
		return decoded, fmt.Errorf("sc.exe %s failed: %w: %s", args[0], err, detail)
	}
	return decoded, fmt.Errorf("sc.exe %s failed: %w", args[0], err)
}

func defaultDataDir() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		exe = os.Args[0]
	}
	if absolute, err := filepath.Abs(exe); err == nil {
		exe = absolute
	}
	return filepath.Join(filepath.Dir(exe), "data")
}

func defaultServiceDataDir() string {
	return defaultDataDir()
}

func setWindowsServiceStartType(ctx context.Context, startType string) error {
	if startType != "auto" && startType != "demand" {
		return fmt.Errorf("unsupported service start type %q", startType)
	}
	_, err := runSC(ctx, "config", windowsServiceName, "start=", startType)
	return err
}

func queryWindowsServiceStartType(ctx context.Context) (string, error) {
	output, err := runSC(ctx, "qc", windowsServiceName)
	if err != nil {
		return "", err
	}
	return parseWindowsServiceStartType(output), nil
}

func parseWindowsServiceStartType(output string) string {
	// The value tokens are stable across locales; prefer them over numeric
	// codes, which could also appear on unrelated lines.
	for _, line := range strings.Split(output, "\n") {
		upper := strings.ToUpper(line)
		switch {
		case strings.Contains(upper, "AUTO_START"):
			return "auto"
		case strings.Contains(upper, "DEMAND_START"):
			return "demand"
		case strings.Contains(upper, "DISABLED"):
			return "disabled"
		}
	}
	// sc.exe localizes the label but not the numeric Win32 start type.
	for _, line := range strings.Split(output, "\n") {
		upper := strings.ToUpper(line)
		if !strings.Contains(upper, "START_TYPE") && !strings.Contains(line, "启动类型") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "2":
			return "auto"
		case "3":
			return "demand"
		case "4":
			return "disabled"
		}
	}
	return "unknown"
}

func installWindowsService(ctx context.Context, executable, dataDir, dataID string) error {
	summary, err := queryWindowsServiceStatus(ctx)
	if errors.Is(err, errServiceNotInstalled) {
		_, err = runSC(ctx, buildSCInstallArgs(executable, dataDir, dataID)...)
		return err
	}
	if err != nil {
		return err
	}
	if summary.State != serviceStateStopped {
		if _, err := stopWindowsService(ctx); err != nil {
			return err
		}
	}
	// Keep an existing autostart preference across an upgrade. A fresh
	// service is created manual-start; the UI checkbox controls it later.
	startType := "demand"
	if existing, err := queryWindowsServiceStartType(ctx); err == nil {
		switch existing {
		case "auto", "demand", "disabled":
			startType = existing
		}
	}
	_, err = runSC(ctx, buildSCConfigArgs(executable, dataDir, dataID, startType)...)
	return err
}

func buildSCInstallArgs(executable, dataDir, dataID string) []string {
	return append([]string{"create", windowsServiceName},
		buildSCCommonArgs(executable, dataDir, dataID, "demand")...)
}

func buildSCConfigArgs(executable, dataDir, dataID, startType string) []string {
	return append([]string{"config", windowsServiceName},
		buildSCCommonArgs(executable, dataDir, dataID, startType)...)
}

func buildSCCommonArgs(executable, dataDir, dataID, startType string) []string {
	binPath := quoteWindowsArg(executable) + " --service --data-dir " + quoteWindowsArg(dataDir) + " --data-id " + quoteWindowsArg(dataID)
	return []string{
		"type=", "own",
		"start=", startType,
		"error=", "normal",
		"binPath=", binPath,
		"DisplayName=", windowsServiceDisplayName,
		"obj=", "LocalSystem",
	}
}

func uninstallWindowsService(ctx context.Context) (serviceStatusSummary, error) {
	summary, err := queryWindowsServiceStatus(ctx)
	if errors.Is(err, errServiceNotInstalled) {
		return serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, nil
	}
	if err != nil {
		return serviceStatusSummary{}, err
	}
	if summary.State != serviceStateStopped {
		if _, err := stopWindowsService(ctx); err != nil {
			return serviceStatusSummary{}, err
		}
	}
	if _, err := runSC(ctx, "delete", windowsServiceName); err != nil && !errors.Is(err, errServiceNotInstalled) {
		return serviceStatusSummary{}, err
	}
	return serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, nil
}

func startWindowsService(ctx context.Context) (serviceStatusSummary, error) {
	if _, err := runSC(ctx, "start", windowsServiceName); err != nil {
		if summary, queryErr := queryWindowsServiceStatus(ctx); queryErr == nil && summary.State == serviceStateRunning {
			return summary, nil
		}
		return serviceStatusSummary{}, err
	}
	return waitWindowsServiceRunning(ctx, 35*time.Second)
}

func waitWindowsServiceRunning(ctx context.Context, timeout time.Duration) (serviceStatusSummary, error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		summary, err := queryWindowsServiceStatus(waitCtx)
		if errors.Is(err, errServiceNotInstalled) {
			return serviceStatusSummary{}, errServiceNotInstalled
		}
		if err != nil {
			return serviceStatusSummary{}, err
		}
		if summary.State == serviceStateRunning {
			return summary, nil
		}
		if summary.State == serviceStateStopped {
			return serviceStatusSummary{}, fmt.Errorf("Windows 服务启动失败，当前状态为已停止")
		}
		select {
		case <-waitCtx.Done():
			return serviceStatusSummary{}, waitCtx.Err()
		case <-ticker.C:
		}
	}
}

func stopWindowsService(ctx context.Context) (serviceStatusSummary, error) {
	summary, err := queryWindowsServiceStatus(ctx)
	if errors.Is(err, errServiceNotInstalled) {
		return serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, nil
	}
	if err != nil {
		return serviceStatusSummary{}, err
	}
	if summary.State == serviceStateStopped {
		return summary, nil
	}
	if _, err := runSC(ctx, "stop", windowsServiceName); err != nil && !errors.Is(err, errServiceNotActive) {
		return serviceStatusSummary{}, err
	}
	return waitWindowsServiceStopped(ctx, 35*time.Second)
}

func restartWindowsService(ctx context.Context) (serviceStatusSummary, error) {
	if _, err := stopWindowsService(ctx); err != nil {
		return serviceStatusSummary{}, err
	}
	return startWindowsService(ctx)
}

func queryWindowsServiceStatus(ctx context.Context) (serviceStatusSummary, error) {
	output, err := runSC(ctx, "query", windowsServiceName)
	if err != nil {
		return serviceStatusSummary{}, err
	}
	return serviceStatusSummary{Name: windowsServiceName, State: parseWindowsServiceState(output)}, nil
}

func waitWindowsServiceStopped(ctx context.Context, timeout time.Duration) (serviceStatusSummary, error) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		summary, err := queryWindowsServiceStatus(waitCtx)
		if errors.Is(err, errServiceNotInstalled) {
			return serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, nil
		}
		if err != nil {
			return serviceStatusSummary{}, err
		}
		if summary.State == serviceStateStopped {
			return summary, nil
		}
		select {
		case <-waitCtx.Done():
			return serviceStatusSummary{}, waitCtx.Err()
		case <-ticker.C:
		}
	}
}

func parseWindowsServiceState(output string) string {
	// sc.exe localizes the labels but not the numeric Win32 service state.
	for _, line := range strings.Split(output, "\n") {
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) == 0 {
			continue
		}
		code, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		switch code {
		case 1:
			return serviceStateStopped
		case 2:
			return serviceStateStartPending
		case 3:
			return serviceStateStopPending
		case 4:
			return serviceStateRunning
		case 5:
			return serviceStateContinuePending
		case 6:
			return serviceStatePausePending
		case 7:
			return serviceStatePaused
		}
	}

	upper := strings.ToUpper(output)
	// Check pending states before their terminal counterparts.
	states := []struct {
		needles []string
		state   string
	}{
		{[]string{"START_PENDING", "正在启动"}, serviceStateStartPending},
		{[]string{"STOP_PENDING", "正在停止"}, serviceStateStopPending},
		{[]string{"RUNNING", "正在运行"}, serviceStateRunning},
		{[]string{"STOPPED", "已停止"}, serviceStateStopped},
		{[]string{"PAUSED", "已暂停"}, serviceStatePaused},
		{[]string{"CONTINUE_PENDING", "正在继续"}, serviceStateContinuePending},
		{[]string{"PAUSE_PENDING", "正在暂停"}, serviceStatePausePending},
	}
	for _, candidate := range states {
		for _, needle := range candidate.needles {
			if strings.Contains(upper, needle) {
				return candidate.state
			}
		}
	}
	return serviceStateUnknown
}

// quoteWindowsArg follows the CommandLineToArgvW escaping rules. sc.exe parses
// binPath itself, so the executable and path/identity values stay quoted.
func quoteWindowsArg(arg string) string {
	var builder strings.Builder
	builder.Grow(len(arg) + 2)
	builder.WriteByte('"')
	backslashes := 0
	for _, r := range arg {
		if r == '\\' {
			backslashes++
			continue
		}
		if r == '"' {
			builder.WriteString(strings.Repeat("\\", backslashes*2+1))
			builder.WriteByte('"')
			backslashes = 0
			continue
		}
		builder.WriteString(strings.Repeat("\\", backslashes))
		builder.WriteRune(r)
		backslashes = 0
	}
	builder.WriteString(strings.Repeat("\\", backslashes*2))
	builder.WriteByte('"')
	return builder.String()
}

type scmRuntime struct {
	controller *runtimeController
	handle     syscall.Handle
	cancel     context.CancelFunc

	mu         sync.Mutex
	state      uint32
	checkpoint uint32
	stopped    bool
	runErr     error
	stop       chan struct{}
	stopOnce   sync.Once
}

func runWindowsService(controller *runtimeController) error {
	if controller == nil {
		return errors.New("runtime controller is nil")
	}
	name, err := syscall.UTF16PtrFromString(windowsServiceName)
	if err != nil {
		return err
	}
	service := &scmRuntime{controller: controller, stop: make(chan struct{})}
	controlHandler := syscall.NewCallback(func(control, eventType uint32, eventData, context uintptr) uintptr {
		switch control {
		case svcControlStop, svcControlShutdown:
			service.requestStop()
		case svcControlInterrogate:
			_ = service.reportCurrent()
		}
		return 0
	})
	serviceMain := syscall.NewCallback(func(argc uint32, argv **uint16) uintptr {
		return service.serviceMain(name, controlHandler)
	})

	table := []serviceTableEntry{
		{serviceName: name, serviceProc: serviceMain},
		{},
	}
	ok, _, callErr := procStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0])))
	runtime.KeepAlive(table)
	runtime.KeepAlive(name)
	if ok == 0 {
		return fmt.Errorf("StartServiceCtrlDispatcher failed (run with --service from SCM): %v", callErr)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.runErr
}

func (s *scmRuntime) serviceMain(name *uint16, handler uintptr) uintptr {
	startupCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	defer cancel()
	handle, _, callErr := procRegisterServiceCtrlHandlerExW.Call(
		uintptr(unsafe.Pointer(name)), handler, 0,
	)
	if handle == 0 {
		s.setRunErr(fmt.Errorf("RegisterServiceCtrlHandlerEx failed: %v", callErr))
		return 0
	}
	s.mu.Lock()
	s.handle = syscall.Handle(handle)
	s.mu.Unlock()
	if err := s.report(svcStateStartPending, 1, 120000); err != nil {
		s.setRunErr(fmt.Errorf("report START_PENDING: %w", err))
		return 0
	}

	select {
	case <-s.stop:
		cancel()
	default:
	}

	if err := s.controller.Recover(startupCtx); err != nil {
		if s.stopRequested() && errors.Is(err, context.Canceled) {
			s.finish(false, nil)
			return 0
		}
		s.finish(false, fmt.Errorf("service recovery: %w", err))
		return 0
	}
	if s.stopRequested() {
		s.finish(false, nil)
		return 0
	}
	if err := s.report(svcStateStartPending, 2, 120000); err != nil {
		s.finish(false, fmt.Errorf("report START_PENDING checkpoint: %w", err))
		return 0
	}
	if _, err := s.controller.Enable(startupCtx); err != nil {
		if s.stopRequested() || errors.Is(err, context.Canceled) {
			s.finish(false, nil)
			return 0
		}
		s.finish(false, fmt.Errorf("service enable: %w", err))
		return 0
	}
	if s.stopRequested() {
		s.finish(false, nil)
		return 0
	}
	if err := s.report(svcStateRunning, 0, 0); err != nil {
		s.finish(false, fmt.Errorf("report RUNNING: %w", err))
		return 0
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			s.finish(false, nil)
			return 0
		case <-ticker.C:
			snapshot := s.controller.Snapshot()
			if snapshot.Failure != nil && snapshot.Phase == phaseEnabled {
				_, disableErr := s.controller.Disable(startupCtx)
				s.finish(false, errors.Join(snapshot.Failure, disableErr))
				return 0
			}
		}
	}
}

func (s *scmRuntime) finish(failed bool, cause error) {
	if cause != nil {
		failed = true
		s.setRunErr(cause)
	}
	if closeErr := closeRuntimeController(s.controller, runtimeCloseTimeout); closeErr != nil {
		failed = true
		s.setRunErr(fmt.Errorf("service close: %w", closeErr))
	}
	s.reportStopped(failed)
}

func (s *scmRuntime) requestStop() {
	s.stopOnce.Do(func() {
		s.controller.PrepareShutdown()
		if s.cancel != nil {
			s.cancel()
		}
		close(s.stop)
	})
	_ = s.report(svcStateStopPending, 2, 120000)
}

func (s *scmRuntime) stopRequested() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

func (s *scmRuntime) reportCurrent() error {
	s.mu.Lock()
	state := s.state
	checkpoint := s.checkpoint
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return nil
	}
	return s.report(state, checkpoint, 120000)
}

func (s *scmRuntime) report(state, checkpoint uint32, waitHint uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.handle == 0 {
		return nil
	}
	if s.stopRequested() && state != svcStateStopped {
		state = svcStateStopPending
		checkpoint++
		waitHint = 120000
	}
	s.state = state
	s.checkpoint = checkpoint
	controls := uint32(0)
	if state == svcStateRunning {
		controls = svcAcceptStop | svcAcceptShutdown
	}
	status := win32ServiceStatus{
		serviceType:      svcTypeWin32OwnProcess,
		currentState:     state,
		controlsAccepted: controls,
		checkPoint:       checkpoint,
		waitHint:         waitHint,
	}
	ok, _, callErr := procSetServiceStatus.Call(uintptr(s.handle), uintptr(unsafe.Pointer(&status)))
	if ok == 0 {
		return fmt.Errorf("SetServiceStatus(%d) failed: %v", state, callErr)
	}
	return nil
}

func (s *scmRuntime) reportStopped(failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	s.state = svcStateStopped
	s.checkpoint = 0
	status := win32ServiceStatus{
		serviceType:  svcTypeWin32OwnProcess,
		currentState: svcStateStopped,
	}
	if failed {
		status.win32ExitCode = errorServiceSpecific
		status.serviceSpecificCode = 1
	}
	if s.handle != 0 {
		_, _, _ = procSetServiceStatus.Call(uintptr(s.handle), uintptr(unsafe.Pointer(&status)))
	}
}

func (s *scmRuntime) setRunErr(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runErr == nil {
		s.runErr = err
	} else {
		s.runErr = errors.Join(s.runErr, err)
	}
}
