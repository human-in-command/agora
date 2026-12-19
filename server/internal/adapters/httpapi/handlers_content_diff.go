package httpapi

import (
	"fmt"
	"strings"
)

func buildSimpleUnifiedDiff(oldText, newText string) string {
	oldLines := strings.Split(strings.ReplaceAll(oldText, "\r\n", "\n"), "\n")
	newLines := strings.Split(strings.ReplaceAll(newText, "\r\n", "\n"), "\n")
	if oldText == newText {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "@@ -1,%d +1,%d @@\n", len(oldLines), len(newLines))
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	for i := 0; i < prefix; i++ {
		out.WriteString(" " + oldLines[i] + "\n")
	}
	for i := prefix; i < len(oldLines)-suffix; i++ {
		out.WriteString("-" + oldLines[i] + "\n")
	}
	for i := prefix; i < len(newLines)-suffix; i++ {
		out.WriteString("+" + newLines[i] + "\n")
	}
	for i := len(oldLines) - suffix; i < len(oldLines); i++ {
		out.WriteString(" " + oldLines[i] + "\n")
	}
	return out.String()
}
