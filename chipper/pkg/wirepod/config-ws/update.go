package webserver

// "Update now" on the Version page: runs update-release.sh outside wire-pod's own process, because the
// script restarts wire-pod (and rolls back if the new version doesn't start).

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

var lastUpdateStart time.Time

func updateScript() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	script := filepath.Join(filepath.Dir(wd), "update-release.sh")
	if _, err := os.Stat(script); err != nil {
		return "", fmt.Errorf("update-release.sh not found next to the chipper folder")
	}
	return script, nil
}

func handleUpdateNow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "error: use POST", http.StatusMethodNotAllowed)
		return
	}
	if vars.Version == "" {
		fmt.Fprint(w, "error: this wire-pod runs from source; update it with git")
		return
	}
	if time.Since(lastUpdateStart) < 2*time.Minute {
		fmt.Fprint(w, "started")
		return
	}
	script, err := updateScript()
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	var cmd *exec.Cmd
	switch {
	case exec.Command("systemctl", "cat", "wire-pod-update.service").Run() == nil:
		// the installed update service (also used by the weekly timer)
		cmd = exec.Command("systemctl", "start", "--no-block", "wire-pod-update.service")
	case exec.Command("sh", "-c", "command -v systemd-run").Run() == nil:
		cmd = exec.Command("systemd-run", "--unit=wire-pod-update-now", "--collect", script)
	default:
		cmd = exec.Command("setsid", "nohup", script)
		cmd.Stdout, cmd.Stderr = nil, nil
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprint(w, "error: couldn't start the update: "+err.Error())
		return
	}
	go cmd.Wait()
	lastUpdateStart = time.Now()
	logger.Println("Update started from the web page")
	fmt.Fprint(w, "started")
}
