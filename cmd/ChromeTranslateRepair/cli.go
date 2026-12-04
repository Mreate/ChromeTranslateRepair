package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Keep these values stable: scripts and service recovery tooling rely on them.
const (
	exitOK       = 0
	exitFailure  = 1
	exitUsage    = 2
	exitDenied   = 3
	exitCanceled = 4
	exitTimeout  = 5
)

type cliAction int

const (
	cliNone cliAction = iota
	cliHelp
	cliStart
	cliStop
	cliStatus
	cliInstallService
	cliUninstallService
	cliStartService
	cliStopService
	cliRestartService
	// cliService is the hidden process entrypoint used by the Windows SCM.
	cliService
)

type cliOptions struct {
	dataDir string
	dataID  string
	json    bool
}

const cliUsage = `Chrome 翻译修复 · 命令行工具

用法：
  ChromeTranslateRepair.CLI.exe <命令> [选项]

命令：
  start                 开启翻译（前台运行；按 Ctrl+C 停止并自动清理，需要管理员）
  stop                  停止翻译；Windows 服务正在运行时会先停止服务（需要管理员）
  status                查看运行状态（只读）
  service <操作>        管理 Windows 服务（需要管理员）
                        操作：install / uninstall / start / stop / restart
  help                  显示本帮助

选项：
  --json                输出单行 JSON，方便脚本读取
  --data-dir <路径>     指定数据目录（高级）
  --data-id <标识>      校验数据目录身份（高级）

示例：
  ChromeTranslateRepair.CLI.exe status
  ChromeTranslateRepair.CLI.exe status --json
  ChromeTranslateRepair.CLI.exe service install
`

var (
	errAdapterAlreadyRunning           = errors.New("已有翻译程序在运行，请先关闭其他实例")
	cliStdout                io.Writer = os.Stdout
	cliStderr                io.Writer = os.Stderr
)

// parseCLI exposes only the documented commands. Internal entrypoints used by
// the desktop shell, watchdog and SCM are recognised but never advertised.
func parseCLI(args []string) (cliOptions, cliAction, bool, error) {
	var opts cliOptions
	if len(args) == 0 {
		return opts, cliHelp, true, nil
	}
	if isDesktopBackendArgs(args) {
		return opts, cliNone, false, nil
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return opts, cliHelp, true, nil
	}
	for _, arg := range args[1:] {
		if arg == "--help" || arg == "-h" {
			return opts, cliHelp, true, nil
		}
	}
	if strings.HasPrefix(args[0], "-") {
		return parseInternalCLI(args)
	}
	return parseSubcommand(args)
}

func isDesktopBackendArgs(args []string) bool {
	for _, arg := range args {
		if arg == "--desktop-backend" {
			return true
		}
	}
	return false
}

func parseSubcommand(args []string) (cliOptions, cliAction, bool, error) {
	var opts cliOptions
	command := args[0]
	action := cliNone
	rest := args[1:]
	switch command {
	case "start":
		action = cliStart
	case "stop":
		action = cliStop
	case "status":
		action = cliStatus
	case "service":
		if len(args) < 2 {
			return opts, cliNone, true, errors.New("service 需要指定操作：install / uninstall / start / stop / restart")
		}
		var err error
		action, err = parseServiceSubcommand(args[1])
		if err != nil {
			return opts, cliNone, true, err
		}
		rest = args[2:]
	default:
		return opts, cliNone, true, fmt.Errorf("无法识别的命令 %q；可用命令：start / stop / status / service / help", command)
	}
	if err := parseCommonOptions(&opts, rest); err != nil {
		return opts, cliNone, true, err
	}
	return opts, action, true, nil
}

func parseServiceSubcommand(action string) (cliAction, error) {
	switch action {
	case "install":
		return cliInstallService, nil
	case "uninstall":
		return cliUninstallService, nil
	case "start":
		return cliStartService, nil
	case "stop":
		return cliStopService, nil
	case "restart":
		return cliRestartService, nil
	default:
		return cliNone, fmt.Errorf("无法识别的服务操作 %q；可用操作：install / uninstall / start / stop / restart", action)
	}
}

func parseCommonOptions(opts *cliOptions, args []string) error {
	fs := flag.NewFlagSet(appName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.dataDir, "data-dir", "", "")
	fs.StringVar(&opts.dataID, "data-id", "", "")
	fs.BoolVar(&opts.json, "json", false, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("无法识别的参数：%v；请运行 help 查看用法", err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("多余的参数 %q；请运行 help 查看用法", fs.Arg(0))
	}
	return nil
}

// parseInternalCLI accepts only the hidden --service process entrypoint. The
// SCM installs it in binPath; it is intentionally absent from the help text.
func parseInternalCLI(args []string) (cliOptions, cliAction, bool, error) {
	var opts cliOptions
	fs := flag.NewFlagSet(appName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	service := false
	fs.BoolVar(&service, "service", false, "")
	fs.StringVar(&opts.dataDir, "data-dir", "", "")
	fs.StringVar(&opts.dataID, "data-id", "", "")
	if err := fs.Parse(args); err != nil {
		return opts, cliNone, true, errors.New("此参数组合仅供程序内部使用；请运行 help 查看可用命令")
	}
	if fs.NArg() != 0 {
		return opts, cliNone, true, errors.New("此参数组合仅供程序内部使用；请运行 help 查看可用命令")
	}
	if !service {
		return opts, cliNone, true, errors.New("请指定命令；不带参数时显示帮助，或运行 help 查看可用命令")
	}
	return opts, cliService, true, nil
}

// runCLI is the single entry point main.go needs. handled is false only when
// the arguments belong to the existing desktop UI path.
func runCLI(args []string) (exitCode int, handled bool) {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, _ = fmt.Fprintln(cliStdout, strings.TrimSpace(cliUsage))
		return exitOK, true
	}
	opts, action, handled, err := parseCLI(args)
	if !handled {
		return exitOK, false
	}
	if err != nil {
		writeCLIError(cliStderr, err)
		_, _ = fmt.Fprintln(cliStderr, strings.TrimSpace(cliUsage))
		return exitUsage, true
	}
	if action == cliHelp {
		_, _ = fmt.Fprintln(cliStdout, strings.TrimSpace(cliUsage))
		return exitOK, true
	}

	ctx, cancel := newHeadlessContext()
	defer cancel()

	if action == cliStatus {
		serviceSummary, serviceErr := queryWindowsServiceStatus(ctx)
		if errors.Is(serviceErr, errServiceNotInstalled) {
			serviceSummary = serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}
			serviceErr = nil
		}
		if serviceErr != nil {
			writeCLIError(cliStderr, serviceErr)
			return exitCodeForError(serviceErr), true
		}
		if serviceSummary.State != serviceStateNotInstalled && serviceSummary.State != serviceStateStopped {
			snapshot := runtimeSnapshot{Phase: phaseExternal}
			if err := writeRuntimeStatus(cliStdout, snapshot, "", serviceSummary, opts.json); err != nil {
				writeCLIError(cliStderr, err)
				return exitFailure, true
			}
			return exitOK, true
		}
		if strings.TrimSpace(opts.dataDir) == "" {
			snapshot := runtimeSnapshot{Phase: phaseUnknown}
			if err := writeRuntimeStatus(cliStdout, snapshot, "", serviceSummary, opts.json); err != nil {
				writeCLIError(cliStderr, err)
				return exitFailure, true
			}
			return exitOK, true
		}
		controller, dataDir, cleanup, err := prepareCLIController(opts)
		if err != nil {
			writeCLIError(cliStderr, err)
			return exitCodeForError(err), true
		}
		defer cleanup()
		if err := writeRuntimeStatus(cliStdout, controller.Snapshot(), dataDir, serviceSummary, opts.json); err != nil {
			writeCLIError(cliStderr, err)
			return exitFailure, true
		}
		return exitOK, true
	}

	if isServiceAction(action) {
		if !isAdministrator() {
			writeCLIError(cliStderr, errors.New("管理服务需要管理员权限"))
			return exitDenied, true
		}
		summary, err := runServiceCLIAction(ctx, action, opts)
		if err != nil {
			writeCLIError(cliStderr, err)
			return exitCodeForError(err), true
		}
		if err := writeServiceStatus(cliStdout, stringAction(action), summary, opts.json); err != nil {
			writeCLIError(cliStderr, err)
			return exitFailure, true
		}
		return exitOK, true
	}

	if !isAdministrator() {
		writeCLIError(cliStderr, errors.New("翻译操作需要管理员权限"))
		return exitDenied, true
	}
	if action == cliStop {
		summary, serviceErr := queryWindowsServiceStatus(ctx)
		if serviceErr == nil && summary.State != serviceStateNotInstalled && summary.State != serviceStateStopped {
			summary, serviceErr = stopWindowsService(ctx)
			if serviceErr == nil {
				serviceErr = writeServiceStatus(cliStdout, "stop", summary, opts.json)
			}
			if serviceErr != nil {
				writeCLIError(cliStderr, serviceErr)
				return exitCodeForError(serviceErr), true
			}
			return exitOK, true
		}
	}
	controller, dataDir, cleanup, err := prepareCLIController(opts)
	if err != nil {
		writeCLIError(cliStderr, err)
		return exitCodeForError(err), true
	}
	defer cleanup()
	if err := acquireAdapterInstance(ctx); err != nil {
		writeCLIError(cliStderr, err)
		return exitCodeForError(err), true
	}

	switch action {
	case cliService:
		err = runWindowsService(controller)
	case cliStart:
		err = runHeadlessContext(ctx, controller, true, opts.json, cliStdout)
	case cliStop:
		err = runDisableOnce(ctx, controller, dataDir, opts.json, cliStdout)
	default:
		err = errors.New("不支持的命令")
	}
	if err != nil {
		writeCLIError(cliStderr, err)
		return exitCodeForError(err), true
	}
	return exitOK, true
}

func isServiceAction(action cliAction) bool {
	switch action {
	case cliInstallService, cliUninstallService, cliStartService, cliStopService, cliRestartService:
		return true
	default:
		return false
	}
}

func stringAction(action cliAction) string {
	switch action {
	case cliInstallService:
		return "install"
	case cliUninstallService:
		return "uninstall"
	case cliStartService:
		return "start"
	case cliStopService:
		return "stop"
	case cliRestartService:
		return "restart"
	default:
		return "unknown"
	}
}

func runServiceCLIAction(ctx context.Context, action cliAction, opts cliOptions) (serviceStatusSummary, error) {
	switch action {
	case cliInstallService:
		if strings.TrimSpace(opts.dataDir) == "" {
			opts.dataDir = filepath.Join(programDataDirectory(), appName, "state")
		}
		_, dataDir, cleanup, err := prepareCLIController(opts)
		if err != nil {
			return serviceStatusSummary{}, err
		}
		defer cleanup()
		exe, err := os.Executable()
		if err != nil {
			return serviceStatusSummary{}, err
		}
		dataID := currentDataDirID()
		if dataID == "" {
			return serviceStatusSummary{}, errors.New("无法获取数据目录身份标识")
		}
		if err := installWindowsService(ctx, exe, dataDir, dataID); err != nil {
			return serviceStatusSummary{}, err
		}
		summary, err := queryWindowsServiceStatus(ctx)
		if errors.Is(err, errServiceNotInstalled) {
			return serviceStatusSummary{Name: windowsServiceName, State: serviceStateUnknown}, nil
		}
		return summary, err
	case cliUninstallService:
		return uninstallWindowsService(ctx)
	case cliStartService:
		return startWindowsService(ctx)
	case cliStopService:
		return stopWindowsService(ctx)
	case cliRestartService:
		return restartWindowsService(ctx)
	default:
		return serviceStatusSummary{}, errors.New("不支持的服务操作")
	}
}

func prepareCLIController(opts cliOptions) (*runtimeController, string, func(), error) {
	dataDir := strings.TrimSpace(opts.dataDir)
	if dataDir == "" {
		dataDir = portableDataDir()
	}
	if dataDir == "" {
		return nil, "", nil, errors.New("数据目录为空")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, "", nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	if _, err := pinDataDir(dataDir, opts.dataID); err != nil {
		return nil, "", nil, fmt.Errorf("校验数据目录失败：%w", err)
	}
	dataDir = currentDataDirPath()
	if dataDir == "" {
		closePinnedDataDir()
		return nil, "", nil, errors.New("数据目录身份不可用")
	}
	var secureErr error
	if err := secureDataDir(dataDir); err != nil {
		secureErr = err
	}
	setupLogging(dataDir)
	if secureErr != nil {
		logCLIWarning(secureErr)
	}
	controller := newRuntimeController(dataDir)
	defaultController = controller
	cleanup := func() {
		closeActiveLog()
		closePinnedDataDir()
	}
	return controller, filepath.Clean(dataDir), cleanup, nil
}

func acquireAdapterInstance(ctx context.Context) error {
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		running, err := alreadyRunning()
		if err != nil {
			return err
		}
		if !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errAdapterAlreadyRunning
		case <-ticker.C:
		}
	}
}

func runDisableOnce(ctx context.Context, controller *runtimeController, dataDir string, jsonOutput bool, out io.Writer) (err error) {
	operationCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	defer func() {
		closeErr := closeRuntimeController(controller, 20*time.Second)
		if closeErr != nil {
			err = errors.Join(err, fmt.Errorf("关闭运行时失败：%w", closeErr))
		}
	}()

	if err = controller.Recover(operationCtx); err != nil {
		return err
	}
	if _, err = controller.Disable(operationCtx); err != nil {
		return err
	}
	return writeRuntimeStatus(out, controller.Snapshot(), dataDir, serviceStatusSummary{}, jsonOutput)
}

type serviceStatusSummary struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type runtimeStatus struct {
	Application  string                `json:"application"`
	Version      string                `json:"version"`
	Phase        string                `json:"phase"`
	Enabled      bool                  `json:"enabled"`
	Address      string                `json:"address,omitempty"`
	IP           string                `json:"ip,omitempty"`
	DataDir      string                `json:"data_dir,omitempty"`
	Closing      bool                  `json:"closing"`
	Failure      string                `json:"failure,omitempty"`
	CleanupError string                `json:"cleanup_error,omitempty"`
	Service      *serviceStatusSummary `json:"service,omitempty"`
}

func makeRuntimeStatus(snapshot runtimeSnapshot, dataDir string, service serviceStatusSummary) runtimeStatus {
	status := runtimeStatus{
		Application:  appName,
		Version:      appVersion,
		Phase:        safeRuntimePhase(snapshot.Phase),
		Enabled:      (snapshot.Phase == phaseEnabled || (snapshot.Phase == phaseExternal && serviceActive(service.State))) && !snapshot.Closing,
		Address:      safeListenerAddress(snapshot.Address),
		IP:           safeIP(snapshot.IP),
		DataDir:      sanitizeStatusText(dataDir, 1024),
		Closing:      snapshot.Closing,
		Failure:      sanitizeStatusError(snapshot.Failure),
		CleanupError: sanitizeStatusError(snapshot.CleanupErr),
	}
	if service.Name != "" || service.State != "" {
		status.Service = &serviceStatusSummary{
			Name:  sanitizeStatusText(service.Name, 128),
			State: sanitizeStatusText(service.State, 64),
		}
	}
	return status
}

func formatRuntimeStatus(snapshot runtimeSnapshot, dataDir string, service serviceStatusSummary, jsonOutput bool) (string, error) {
	status := makeRuntimeStatus(snapshot, dataDir, service)
	if jsonOutput {
		data, err := json.Marshal(status)
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "运行状态：%s\n", runtimeStatusLabel(status))
	if serviceActive(status.serviceState()) {
		builder.WriteString("运行模式：Windows 服务模式\n")
	} else {
		builder.WriteString("运行模式：桌面本地模式\n")
	}
	if status.Address != "" {
		fmt.Fprintf(&builder, "监听地址：https://%s\n", status.Address)
	}
	if status.Service != nil {
		fmt.Fprintf(&builder, "Windows 服务：%s（%s）\n", status.Service.Name, serviceStateLabel(status.Service.State))
	} else {
		builder.WriteString("Windows 服务：未安装\n")
	}
	if status.DataDir != "" {
		fmt.Fprintf(&builder, "数据目录：%s\n", status.DataDir)
	}
	if status.Failure != "" {
		fmt.Fprintf(&builder, "错误信息：%s\n", status.Failure)
	}
	if status.CleanupError != "" {
		fmt.Fprintf(&builder, "清理错误：%s\n", status.CleanupError)
	}
	return builder.String(), nil
}

func (s runtimeStatus) serviceState() string {
	if s.Service == nil {
		return serviceStateNotInstalled
	}
	return s.Service.State
}

func runtimeStatusLabel(status runtimeStatus) string {
	switch status.Phase {
	case string(phaseEnabled):
		if serviceActive(status.serviceState()) {
			return "翻译已开启（由 Windows 服务管理）"
		}
		return "翻译已开启"
	case string(phaseDisabled):
		return "翻译已关闭"
	case string(phaseRecover):
		return "正在清理残留"
	case string(phaseEnabling):
		return "正在开启翻译"
	case string(phaseDisabling):
		return "正在关闭翻译"
	case string(phaseFaulted):
		return "需要处理，请查看错误信息"
	case string(phaseClosed):
		return "正在退出"
	case string(phaseExternal):
		return "Windows 服务正在管理翻译"
	default:
		return "状态未知"
	}
}

func serviceActive(state string) bool {
	switch state {
	case serviceStateRunning, serviceStateStartPending, serviceStateStopPending,
		serviceStateContinuePending, serviceStatePausePending, serviceStatePaused:
		return true
	default:
		return false
	}
}

func serviceStateLabel(state string) string {
	switch state {
	case serviceStateNotInstalled:
		return "未安装"
	case serviceStateStopped:
		return "已停止"
	case serviceStateRunning:
		return "正在运行"
	case serviceStateStartPending:
		return "正在启动"
	case serviceStateStopPending:
		return "正在停止"
	case serviceStateContinuePending:
		return "正在继续"
	case serviceStatePausePending:
		return "正在暂停"
	case serviceStatePaused:
		return "已暂停"
	default:
		return "状态未知"
	}
}

func serviceActionLabel(action string) string {
	switch action {
	case "install":
		return "安装服务"
	case "uninstall":
		return "卸载服务"
	case "start":
		return "启动服务"
	case "stop":
		return "停止服务"
	case "restart":
		return "重启服务"
	case "status":
		return "查询服务状态"
	default:
		return "服务操作"
	}
}

func writeRuntimeStatus(out io.Writer, snapshot runtimeSnapshot, dataDir string, service serviceStatusSummary, jsonOutput bool) error {
	text, err := formatRuntimeStatus(snapshot, dataDir, service, jsonOutput)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, text)
	return err
}

func formatServiceStatus(summary serviceStatusSummary, jsonOutput bool) (string, error) {
	summary.Name = sanitizeStatusText(summary.Name, 128)
	summary.State = sanitizeStatusText(summary.State, 64)
	if jsonOutput {
		data, err := json.Marshal(struct {
			Service string `json:"service"`
			State   string `json:"state"`
		}{Service: summary.Name, State: summary.State})
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	}
	return fmt.Sprintf("Windows 服务：%s（%s）\n", summary.Name, serviceStateLabel(summary.State)), nil
}

func writeServiceStatus(out io.Writer, action string, summary serviceStatusSummary, jsonOutput bool) error {
	if jsonOutput {
		text, err := formatServiceStatus(summary, true)
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, text)
		return err
	}
	_, err := fmt.Fprintf(out, "%s：%s（%s）\n",
		serviceActionLabel(sanitizeStatusText(action, 32)),
		sanitizeStatusText(summary.Name, 128),
		serviceStateLabel(sanitizeStatusText(summary.State, 64)))
	return err
}

func safeRuntimePhase(phase runtimePhase) string {
	switch phase {
	case phaseIdle, phaseRecover, phaseEnabling, phaseEnabled, phaseDisabling, phaseDisabled, phaseFaulted, phaseClosed, phaseExternal, phaseUnknown:
		return string(phase)
	default:
		return "unknown"
	}
}

func safeListenerAddress(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil {
		return ""
	}
	return sanitizeStatusText(address, 128)
}

func safeIP(address string) string {
	if net.ParseIP(address) == nil {
		return ""
	}
	return address
}

func sanitizeStatusError(err error) string {
	if err == nil {
		return ""
	}
	return sanitizeStatusText(err.Error(), 512)
}

func sanitizeStatusText(value string, maxRunes int) string {
	value = strings.ToValidUTF8(value, "?")
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if maxRunes > 0 {
		runes := []rune(value)
		if len(runes) > maxRunes {
			value = string(runes[:maxRunes])
		}
	}
	return value
}

func exitCodeForError(err error) int {
	if err == nil {
		return exitOK
	}
	if errors.Is(err, context.Canceled) {
		return exitCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return exitTimeout
	}
	if errors.Is(err, syscall.Errno(5)) || errors.Is(err, syscall.Errno(1314)) {
		return exitDenied
	}
	return exitFailure
}

func writeCLIError(out io.Writer, err error) {
	if err == nil {
		return
	}
	_, _ = fmt.Fprintf(out, "错误：%s\n", sanitizeStatusText(err.Error(), 1024))
}

func logCLIWarning(err error) {
	// setupLogging is installed before this warning so it is captured in portable.log.
	log.Printf("警告：无法收紧数据目录 ACL：%v", err)
}
