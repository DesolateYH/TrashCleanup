package maintenance

import (
	"testing"

	"golang.org/x/sys/windows"
)

var (
	kernel32DLL  = windows.NewLazySystemDLL("kernel32.dll")
	procGetOEMCP = kernel32DLL.NewProc("GetOEMCP")
)

// getOEMCP returns the system's current OEM code page (kernel32 GetOEMCP).
func getOEMCP() uint32 {
	r, _, _ := procGetOEMCP.Call()
	return uint32(r)
}

func TestDecodeOutputUTF16LE(t *testing.T) {
	data := []byte{0xFF, 0xFE, 'O', 0, 'K', 0, '\r', 0, '\n', 0}
	if got := DecodeOutput(data); got != "OK\r\n" {
		t.Fatalf("got %q", got)
	}
}

func TestDecodeOutputUTF8(t *testing.T) {
	if got := DecodeOutput([]byte("中文")); got != "中文" {
		t.Fatalf("got %q", got)
	}
}

func TestDecodeOutputOEM(t *testing.T) {
	if getOEMCP() != 936 {
		t.Skip("OEM code page is not 936")
	}
	data := []byte{0xD6, 0xD0, 0xCE, 0xC4} // “中文” in GBK
	if got := DecodeOutput(data); got != "中文" {
		t.Fatalf("got %q", got)
	}
}
