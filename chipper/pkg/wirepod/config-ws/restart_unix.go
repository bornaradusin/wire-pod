//go:build !windows

package webserver

import (
	"os"
	"syscall"
)

// restartSelf starts wire-pod again in the same process (same PID, so systemd and Docker see no change)
func restartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}
