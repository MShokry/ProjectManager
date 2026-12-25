//go:build windows

package ingest

import (
	"os"
	"strings"
	"syscall"
)

func openRegular(root *os.Root, name string) (*os.File, error) { return root.Open(name) }
func samePath(a, b string) bool                                { return strings.EqualFold(a, b) }

func hidden(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_HIDDEN != 0
}
