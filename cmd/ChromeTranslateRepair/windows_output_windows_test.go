package main

import (
	"strings"
	"testing"
	unicodeutf16 "unicode/utf16"
	"unicode/utf8"
)

func TestDecodeWindowsToolOutputCP936(t *testing.T) {
	output := []byte{0xd6, 0xb8, 0xb6, 0xa8, 0xb5, 0xc4, 0xb7, 0xfe, 0xce, 0xf1, 0xce, 0xb4, 0xb0, 0xb2, 0xd7, 0xb0, 0xa1, 0xa3}
	if got := decodeWindowsOutputWithCodePage(output, 936); got != "指定的服务未安装。" {
		t.Fatalf("decoded = %q", got)
	}
}

func TestCP936BytesCanPassUTF8Validation(t *testing.T) {
	// Two CP936 Chinese characters form a valid UTF-8 sequence. Decoding with
	// utf8.Valid() first was the root cause of mojibake on Chinese Windows.
	output := []byte{0xd6, 0xb8} // CP936 指, also valid UTF-8 U+05F8
	if !utf8.Valid(output) {
		t.Fatal("test premise: byte sequence must be valid UTF-8")
	}
	if got := decodeWindowsOutputWithCodePage(output, 936); got != "指" {
		t.Fatalf("decoded = %q; want 指", got)
	}
}

func TestDecodeWindowsToolOutputUTF16LE(t *testing.T) {
	const text = "任务计划"
	data := []byte{0xFF, 0xFE}
	for _, unit := range unicodeutf16.Encode([]rune(text)) {
		data = append(data, byte(unit), byte(unit>>8))
	}
	if got := decodeWindowsToolOutput(data); got != text {
		t.Fatalf("decoded = %q; want %q", got, text)
	}
}

func TestDecodeCLIOutputPreservesUTF8(t *testing.T) {
	text := "错误：指定的服务未安装。"
	if got := decodeCLIOutput([]byte(text)); got != text {
		t.Fatalf("decoded = %q; want %q", got, text)
	}
	bom := append([]byte("\xef\xbb\xbf"), []byte(text)...)
	if got := decodeCLIOutput(bom); got != text {
		t.Fatalf("decoded BOM output = %q; want %q", got, text)
	}
}

func TestWindowsOutputDetailIsBoundedSingleLine(t *testing.T) {
	detail := windowsOutputDetail([]byte(strings.Repeat("x", 500) + "\r\nmore"))
	if len(detail) != 400 || strings.ContainsAny(detail, "\r\n") {
		t.Fatalf("detail length=%d value=%q", len(detail), detail)
	}
}
