//go:build !windows

package agent

import (
	"os"
	"syscall"
)

func signal0(p *os.Process) bool { return p.Signal(syscall.Signal(0)) == nil }
