// Package autostart: whether wire-pod starts by itself when the computer starts, for the Settings page.
// The Windows and Mac apps and the Android app set Hook; without one, a Linux install that runs as the systemd
// service setup.sh makes is switched with systemctl, and Docker always restarts it.
package autostart

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// Hook is set by an app that manages its own start-up (Windows and Mac tray app, Android)
type Hook struct {
	Kind string      // "windows", "mac", "android"
	Get  func() bool // nil: can't be switched here
	Set  func(on bool) error
	Note string // shown under the switch
}

var App *Hook

// Info is what the Settings page shows
type Info struct {
	Kind      string `json:"kind"`
	CanSwitch bool   `json:"can_switch"`
	On        bool   `json:"on"`
	Note      string `json:"note"`
}

const service = "wire-pod.service"

var (
	inDocker  = func() bool { _, err := os.Stat("/.dockerenv"); return err == nil }
	systemctl = func(args ...string) (string, error) {
		out, err := exec.Command("systemctl", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
)

// linuxService: running as setup.sh's wire-pod service (systemd sets INVOCATION_ID for its services)
func linuxService() bool {
	if os.Getenv("INVOCATION_ID") == "" {
		return false
	}
	_, err := os.Stat("/lib/systemd/system/" + service)
	if err != nil {
		_, err = os.Stat("/etc/systemd/system/" + service)
	}
	return err == nil
}

func Get() Info {
	if App != nil {
		i := Info{Kind: App.Kind, Note: App.Note, CanSwitch: App.Get != nil && App.Set != nil}
		if App.Get != nil {
			i.On = App.Get()
		}
		return i
	}
	if inDocker() {
		return Info{Kind: "docker", On: true}
	}
	if linuxService() {
		out, _ := systemctl("is-enabled", service)
		return Info{Kind: "service", CanSwitch: true, On: out == "enabled"}
	}
	return Info{Kind: "manual", Note: "wire-pod was started by hand here, so it can't start by itself. Install it with setup.sh to run it as a service."}
}

func Set(on bool) error {
	if App != nil {
		if App.Set == nil {
			return errors.New("it can't be changed here")
		}
		return App.Set(on)
	}
	if inDocker() || !linuxService() {
		return errors.New("it can't be changed here")
	}
	cmd := "disable"
	if on {
		cmd = "enable"
	}
	if out, err := systemctl(cmd, service); err != nil {
		if out == "" {
			out = err.Error()
		}
		return errors.New(out)
	}
	return nil
}
