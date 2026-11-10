package maintenance

import (
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

// cpOEMCP is the special MultiByteToWideChar code-page value that selects the
// system's current OEM code page (GetOEMCP) without an extra syscall.
const cpOEMCP = 1

// DecodeOutput decodes raw command output bytes into a string. Windows tools
// emit output in one of three encodings, detected in order:
//
//  1. UTF-16LE, when a byte-order mark is present or when NUL bytes dominate
//     the odd positions (BOM-less ASCII UTF-16LE, e.g. powercfg/vssadmin);
//  2. UTF-8, when the bytes are valid UTF-8;
//  3. the system OEM code page (e.g. GBK) as a fallback.
func DecodeOutput(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	if isUTF16LE(data) {
		return decodeUTF16LE(data)
	}
	if utf8.Valid(data) {
		return string(data)
	}
	return decodeOEM(data)
}

// isUTF16LE reports whether data looks like UTF-16LE: either it starts with a
// little-endian BOM, or it has the odd-position NUL signature of BOM-less
// ASCII/mostly-ASCII UTF-16LE text.
func isUTF16LE(data []byte) bool {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		return true
	}
	if len(data) < 4 || len(data)%2 != 0 {
		return false
	}
	var nul, total int
	for i := 1; i < len(data); i += 2 {
		total++
		if data[i] == 0 {
			nul++
		}
	}
	// Require a clear NUL majority in the high bytes so that ordinary 8-bit
	// encodings (whose high bytes are non-NUL) are not misclassified.
	return total >= 2 && nul*2 >= total
}

func decodeUTF16LE(data []byte) string {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		data = data[2:]
	}
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	u := make([]uint16, len(data)/2)
	for i := range u {
		u[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

func decodeOEM(data []byte) string {
	n, err := windows.MultiByteToWideChar(cpOEMCP, 0, &data[0], int32(len(data)), nil, 0)
	if err != nil || n <= 0 {
		return string(data)
	}
	buf := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(cpOEMCP, 0, &data[0], int32(len(data)), &buf[0], int32(len(buf))); err != nil {
		return string(data)
	}
	return string(utf16.Decode(buf))
}
