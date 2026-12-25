//go:build !windows

package agent

import (
	"os/exec"
	"sync"

	"syscall"
)

// setGroup puts the CLI in its own process group, so its children can be
// stopped with it.
func setGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func interrupt(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) }

// killTree ends the whole group; an empty group is not an error worth keeping.
func killTree(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

func startTree(cmd *exec.Cmd) (func(), error) {
	setGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	cleanup := func() { killTree(cmd) }
	return sync.OnceFunc(cleanup), nil
}
