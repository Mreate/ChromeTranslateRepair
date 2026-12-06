package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	desktopExe = "ChromeTranslateRepair.Desktop.exe"
	title      = "Chrome 翻译修复"
)

// These files are required before the .NET shell can start. The check runs
// before UAC so a ZIP that was not fully extracted produces a useful message
// instead of the .NET host error dialog.
var requiredFiles = []string{
	desktopExe,
	"ChromeTranslateRepair.Desktop.dll",
	"ChromeTranslateRepair.Desktop.deps.json",
	"ChromeTranslateRepair.Desktop.runtimeconfig.json",
	"ChromeTranslateRepair.Backend.exe",
	"Microsoft.Web.WebView2.Core.dll",
	"Microsoft.Web.WebView2.WinForms.dll",
	"WebView2Loader.dll",
	filepath.Join("runtimes", "win-x64", "native", "WebView2Loader.dll"),
}

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	shell32         = syscall.NewLazyDLL("shell32.dll")
	procMessageBoxW = user32.NewProc("MessageBoxW")
	procShellExecW  = shell32.NewProc("ShellExecuteW")
)

func utf16Ptr(value string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(value)
	return p
}

func missingFiles(directory string) []string {
	missing := make([]string, 0, len(requiredFiles))
	for _, name := range requiredFiles {
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil || info.IsDir() {
			missing = append(missing, name)
		}
	}
	return missing
}

func messageBox(text string, flags uintptr) {
	procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		flags,
	)
}

func showFileError(missing []string) {
	messageBox(
		"程序文件不完整，缺少以下文件：\n\n"+
			strings.Join(missing, "\n")+
			"\n\n如果是便携版：请先将整个 ZIP 完整解压到一个文件夹，再运行 ChromeTranslateRepair.exe；不要直接在压缩包预览窗口中运行。\n"+
			"如果是安装版：请重新运行安装程序修复安装。",
		0x00000010, // MB_ICONERROR
	)
}

func launchElevated(target, directory, arguments string) error {
	verb := utf16Ptr("runas")
	file := utf16Ptr(target)
	params := utf16Ptr(arguments)
	workingDir := utf16Ptr(directory)
	result, _, callErr := procShellExecW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)),
		uintptr(unsafe.Pointer(workingDir)),
		1, // SW_SHOWNORMAL
	)
	if result <= 32 {
		return fmt.Errorf("ShellExecuteW failed with result %d: %v", result, callErr)
	}
	return nil
}

func buildArguments(args []string) string {
	if len(args) == 0 {
		return ""
	}
	escaped := make([]string, len(args))
	for i, arg := range args {
		escaped[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(escaped, " ")
}

func main() {
	executable, err := os.Executable()
	if err != nil || executable == "" {
		messageBox("无法确定程序所在目录，请重新解压后再试。", 0x00000010)
		return
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		messageBox("无法确定程序所在目录，请重新解压后再试。", 0x00000010)
		return
	}
	directory := filepath.Dir(executable)
	missing := missingFiles(directory)
	if len(missing) > 0 {
		showFileError(missing)
		return
	}

	target := filepath.Join(directory, desktopExe)
	if err := launchElevated(target, directory, buildArguments(os.Args[1:])); err != nil {
		messageBox(
			"无法启动管理界面。\n\n请确认已批准管理员权限（UAC），并且程序文件完整。\n"+
				"如果仍然失败，请重新解压整个 ZIP 后再试。",
			0x00000010,
		)
	}
}
