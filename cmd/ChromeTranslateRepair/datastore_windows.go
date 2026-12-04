package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	fileAttributeDirectory  = 0x00000010
	fileAttributeNormal     = 0x00000080
	fileAttributeReparse    = 0x00000400
	fileReadAttributes      = 0x00000080
	fileListDirectory       = 0x00000001
	fileAppendData          = 0x00000004
	fileShareRead           = 0x00000001
	fileShareWrite          = 0x00000002
	fileFlagBackupSemantics = 0x02000000
	fileFlagOpenReparse     = 0x00200000
	openExisting            = 3
	openAlways              = 4
	volumeNameDOS           = 0
)

var (
	procGetFileInformationByHandle = kernel32.NewProc("GetFileInformationByHandle")
	procGetFinalPathNameByHandleW  = kernel32.NewProc("GetFinalPathNameByHandleW")
	dataDirMu                      sync.Mutex
	activeDataDir                  *pinnedDataDir
)

type pinnedDataDir struct {
	path   string
	id     string
	handle syscall.Handle
}

type byHandleFileInformation struct {
	FileAttributes     uint32
	CreationTimeFile   syscall.Filetime
	LastAccessTimeFile syscall.Filetime
	LastWriteTimeFile  syscall.Filetime
	VolumeSerialNumber uint32
	FileSizeHigh       uint32
	FileSizeLow        uint32
	NumberOfLinks      uint32
	FileIndexHigh      uint32
	FileIndexLow       uint32
}

func openFileNoFollow(path string) (*os.File, error) {
	pointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		pointer,
		fileAppendData,
		fileShareRead|fileShareWrite,
		nil,
		openAlways,
		fileAttributeNormal|fileFlagOpenReparse,
		0,
	)
	if err != nil {
		return nil, err
	}
	var info byHandleFileInformation
	ok, _, callErr := procGetFileInformationByHandle.Call(uintptr(handle), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		_ = syscall.CloseHandle(handle)
		return nil, fmt.Errorf("读取文件属性失败：%v", callErr)
	}
	if info.FileAttributes&fileAttributeReparse != 0 {
		_ = syscall.CloseHandle(handle)
		return nil, fmt.Errorf("拒绝写入重解析点文件：%s", path)
	}
	return os.NewFile(uintptr(handle), path), nil
}

func (p *pinnedDataDir) Close() {
	if p == nil {
		return
	}
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	if activeDataDir == p {
		activeDataDir = nil
	}
	if p.handle != 0 && p.handle != syscall.InvalidHandle {
		_ = syscall.CloseHandle(p.handle)
		p.handle = 0
	}
}

func normalizeFinalPath(path string) string {
	path = strings.TrimPrefix(path, `\\?\`)
	path = strings.TrimPrefix(path, `\??\`)
	return filepath.Clean(path)
}

func openPinnedDataDir(path, expectedID string) (*pinnedDataDir, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	absolute = filepath.Clean(absolute)
	pathPointer, err := syscall.UTF16PtrFromString(absolute)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		pathPointer,
		fileReadAttributes|fileListDirectory,
		fileShareRead|fileShareWrite, // deliberately omit FILE_SHARE_DELETE
		nil,
		openExisting,
		fileFlagBackupSemantics|fileFlagOpenReparse,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("固定数据目录失败：%w", err)
	}
	fail := func(err error) (*pinnedDataDir, error) {
		_ = syscall.CloseHandle(handle)
		return nil, err
	}

	var info byHandleFileInformation
	ok, _, callErr := procGetFileInformationByHandle.Call(uintptr(handle), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return fail(fmt.Errorf("读取数据目录身份失败：%v", callErr))
	}
	if info.FileAttributes&fileAttributeDirectory == 0 {
		return fail(fmt.Errorf("数据路径不是目录：%s", absolute))
	}
	if info.FileAttributes&fileAttributeReparse != 0 {
		return fail(fmt.Errorf("数据目录不允许是 junction、符号链接或其他重解析点：%s", absolute))
	}
	id := fmt.Sprintf("%08X:%08X:%08X", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	if expectedID != "" && expectedID != id {
		return fail(fmt.Errorf("数据目录身份不匹配，拒绝使用：%s", absolute))
	}

	buffer := make([]uint16, 32768)
	written, _, callErr := procGetFinalPathNameByHandleW.Call(
		uintptr(handle), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(volumeNameDOS),
	)
	if written == 0 {
		return fail(fmt.Errorf("读取数据目录最终路径失败：%v", callErr))
	}
	finalPath := normalizeFinalPath(syscall.UTF16ToString(buffer[:written]))
	if !strings.EqualFold(finalPath, absolute) {
		return fail(fmt.Errorf("数据目录路径包含未验证的重定向：%s -> %s", absolute, finalPath))
	}
	return &pinnedDataDir{path: absolute, id: id, handle: handle}, nil
}

func pinDataDir(path, expectedID string) (*pinnedDataDir, error) {
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	if activeDataDir != nil && activeDataDir.path == path && (expectedID == "" || activeDataDir.id == expectedID) {
		return activeDataDir, nil
	}
	pin, err := openPinnedDataDir(path, expectedID)
	if err != nil {
		return nil, err
	}
	if activeDataDir != nil {
		_ = syscall.CloseHandle(activeDataDir.handle)
	}
	activeDataDir = pin
	return pin, nil
}

func closePinnedDataDir() {
	dataDirMu.Lock()
	pin := activeDataDir
	activeDataDir = nil
	dataDirMu.Unlock()
	if pin != nil && pin.handle != 0 && pin.handle != syscall.InvalidHandle {
		_ = syscall.CloseHandle(pin.handle)
	}
}

func currentDataDirPath() string {
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	if activeDataDir == nil {
		return ""
	}
	return activeDataDir.path
}

func currentDataDirID() string {
	dataDirMu.Lock()
	defer dataDirMu.Unlock()
	if activeDataDir == nil {
		return ""
	}
	return activeDataDir.id
}
