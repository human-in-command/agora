package main

// The text read from standard input, or from a file.
//
// On Windows, what a pipe brings to `agora` is not always UTF-8: PowerShell
// 5.1 adds a BOM when `$OutputEncoding` is UTF-8, and cmd sends the bytes of
// the console's OEM code page (cp850 in France). On Linux and macOS, nothing
// changes (`entryPages` returns nothing).

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var utf8BOM = []byte{0xef, 0xbb, 0xbf}

// codePageTable: the upper half of the code page, nil if it is not known.
func codePageTable(page int) *[128]rune {
	switch page {
	case 437:
		return &cp437Table
	case 850:
		return &cp850Table
	case 858:
		return &cp858Table
	case 1252:
		return &cp1252Table
	}
	return nil
}

// decodeInput: the UTF-8 BOM removed; valid UTF-8 stays as is; otherwise
// the bytes are read in the first of the known pages (the console input
// page, then the ANSI page), failing that replaced as before.
func decodeInput(raw []byte, pages []int) string {
	raw = []byte(strings.TrimPrefix(string(raw), string(utf8BOM)))
	if utf8.Valid(raw) {
		return string(raw)
	}
	for _, p := range pages {
		if t := codePageTable(p); t != nil {
			var s strings.Builder
			for _, b := range raw {
				if b < 0x80 {
					s.WriteByte(b)
				} else {
					s.WriteRune(t[b-0x80])
				}
			}
			return s.String()
		}
	}
	return decodeReplace(raw)
}

// readTextFile: the text of `--file` (UTF-8, with or without BOM; the
// UTF-16 that PowerShell 5.1's `>` writes is read too). Errors are told to
// the agent as they are.
func readTextFile(path string, max int, pages []int) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("unreadable file: %s", pathWithoutSystemError(path, err))
	}
	if st.IsDir() {
		return "", fmt.Errorf("unreadable file: %s is a folder", path)
	}
	if st.Size() > int64(max)*2+2 { // UTF-16: two bytes per character
		return "", fmt.Errorf("text too long (%d bytes at most)", max)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("unreadable file: %s", pathWithoutSystemError(path, err))
	}
	if len(raw) >= 2 && (raw[0] == 0xff && raw[1] == 0xfe || raw[0] == 0xfe && raw[1] == 0xff) {
		raw = []byte(decodeUTF16(raw))
	}
	if len(raw) > max {
		return "", fmt.Errorf("text too long (%d bytes at most)", max)
	}
	return decodeInput(raw, pages), nil
}

func pathWithoutSystemError(path string, err error) string {
	if os.IsNotExist(err) {
		return path + ": absent"
	}
	return path + ": " + err.Error()
}

// decodeUTF16: UTF-16 with BOM (little or big endian), BOM removed.
func decodeUTF16(b []byte) string {
	small := b[0] == 0xff
	b = b[2:]
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if small {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		} else {
			u = append(u, uint16(b[i+1])|uint16(b[i])<<8)
		}
	}
	return string(utf16.Decode(u))
}
