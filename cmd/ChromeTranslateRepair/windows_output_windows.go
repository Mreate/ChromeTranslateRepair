package main

import (
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

var (
	procGetConsoleOutputCP  = kernel32.NewProc("GetConsoleOutputCP")
	procGetACP              = kernel32.NewProc("GetACP")
	procGetOEMCP            = kernel32.NewProc("GetOEMCP")
	procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")
)

const (
	codePageUTF8      = 65001
	mbErrInvalidChars = 0x00000008
	utf8BOM           = "\xef\xbb\xbf"
)

// decodeWindowsToolOutput decodes bytes written by legacy Windows tools into
// redirected pipes. Tools such as sc.exe, icacls.exe and netsh.exe emit ANSI
// bytes regardless of the console code page. Their Chinese (CP936) byte pairs
// frequently form *valid* UTF-8 sequences, so a utf8.Valid() check produces
// plausible-looking mojibake; decode with the system ANSI code page first.
func decodeWindowsToolOutput(output []byte) string {
	if len(output) == 0 {
		return ""
	}
	if strings.HasPrefix(string(output), utf8BOM) {
		return string(output[len(utf8BOM):])
	}
	codePage, _, _ := procGetACP.Call()
	if codePage == 0 || codePage == codePageUTF8 {
		codePage, _, _ = procGetOEMCP.Call()
	}
	if codePage == 0 {
		codePage, _, _ = procGetConsoleOutputCP.Call()
	}
	decoded := decodeWindowsOutputWithCodePage(output, codePage)
	if decoded == "" {
		return string(output)
	}
	// A tool that really emits UTF-8 (rather than ANSI) is still readable: if
	// the ANSI decode contains replacement characters, prefer valid UTF-8.
	if strings.ContainsRune(decoded, utf8.RuneError) && utf8.Valid(output) {
		return strings.TrimPrefix(string(output), utf8BOM)
	}
	return decoded
}

func decodeWindowsOutputWithCodePage(output []byte, codePage uintptr) string {
	if len(output) == 0 {
		return ""
	}
	if codePage == 0 || codePage == codePageUTF8 {
		return string(output)
	}
	// Strict decoding avoids silently replacing bytes from the wrong code page.
	// Some code pages do not support MB_ERR_INVALID_CHARS, hence the fallback.
	if decoded, ok := multiByteToWide(output, codePage, mbErrInvalidChars); ok {
		return decoded
	}
	if decoded, ok := multiByteToWide(output, codePage, 0); ok {
		return decoded
	}
	return string(output)
}

func multiByteToWide(output []byte, codePage uintptr, flags uintptr) (string, bool) {
	if len(output) == 0 {
		return "", false
	}
	length, _, _ := procMultiByteToWideChar.Call(codePage, flags,
		uintptr(unsafe.Pointer(&output[0])), uintptr(len(output)), 0, 0)
	if length == 0 {
		return "", false
	}
	buffer := make([]uint16, length)
	written, _, _ := procMultiByteToWideChar.Call(codePage, flags,
		uintptr(unsafe.Pointer(&output[0])), uintptr(len(output)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if written == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buffer[:written]), true
}

// decodeCLIOutput is for output produced by this program's CLI, which is
// always UTF-8. It must not be decoded with the ANSI code page: the CLI's own
// Chinese messages would turn into mojibake.
func decodeCLIOutput(output []byte) string {
	if len(output) == 0 {
		return ""
	}
	if strings.HasPrefix(string(output), utf8BOM) {
		output = output[len(utf8BOM):]
	}
	return strings.ToValidUTF8(string(output), "?")
}

func cliOutputDetail(output []byte) string {
	return singleLineDetail(sanitizeErrorBody(decodeCLIOutput(output)))
}

func windowsOutputDetail(output []byte) string {
	return singleLineDetail(sanitizeErrorBody(decodeWindowsToolOutput(output)))
}

func singleLineDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	detail = strings.ReplaceAll(detail, "\r", " ")
	detail = strings.ReplaceAll(detail, "\n", " ")
	if len(detail) > 400 {
		detail = detail[:400]
	}
	return strings.TrimSpace(detail)
}
