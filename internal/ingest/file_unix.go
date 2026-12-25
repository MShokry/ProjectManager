//go:build unix

package ingest

import (
	"os"
	"syscall"
)

func openRegular(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}

func samePath(a, b string) bool { return a == b }

func hidden(info os.FileInfo) bool { return false }
