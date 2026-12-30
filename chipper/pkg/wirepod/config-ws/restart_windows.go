//go:build windows

package webserver

import (
	"os"
	"os/exec"
)

// restartSelf starts a new wire-pod and ends this one (wire-pod run by hand on Windows; the app asks instead)
func restartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
