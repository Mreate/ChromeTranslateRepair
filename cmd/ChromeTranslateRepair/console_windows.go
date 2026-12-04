package main

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

var (
	procGetConsoleMode = kernel32.NewProc("GetConsoleMode")
	procWriteConsoleW  = kernel32.NewProc("WriteConsoleW")
)

type windowsConsoleWriter struct {
	file   *os.File
	handle syscall.Handle
}

func newWindowsConsoleWriter(file *os.File) io.Writer {
	return &windowsConsoleWriter{file: file, handle: syscall.Handle(file.Fd())}
}

func (w *windowsConsoleWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	var mode uint32
	ok, _, _ := procGetConsoleMode.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&mode)))
	if ok == 0 {
		return w.file.Write(data)
	}
	text, err := syscall.UTF16FromString(string(data))
	if err != nil {
		return 0, err
	}
	if len(text) < 2 {
		return len(data), nil
	}
	// UTF16FromString appends a NUL terminator; WriteConsoleW takes an explicit
	// character count, so writing len(text) would emit a stray NUL to the console.
	var written uint32
	result, _, callErr := procWriteConsoleW.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&written)), 0)
	if result == 0 {
		return 0, callErr
	}
	return len(data), nil
}
