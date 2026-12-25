//go:build !windows

package update

import (
	"os"
	"os/exec"
	"syscall"
)

func hideConsole(*exec.Cmd) {}

func Restart(path string, args []string) error {
	return syscall.Exec(path, append([]string{path}, args...), os.Environ())
}
