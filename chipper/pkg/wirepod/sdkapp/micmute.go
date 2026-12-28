package sdkapp

// Microphone mute of one Vector.
//
// GET  /api-sdk/mic_mute?serial=<esn>                   reads whether the microphones are muted
// POST /api-sdk/mic_mute?serial=<esn>&muted=true|false  mutes or unmutes them
//
// This is the robot's own privacy mute, the one a double press of the back button toggles while
// the robot is off its charger (on the charger the same press starts pairing). While muted, the
// animation process stops passing microphone audio to its processor and wake-word recognizers and
// shows the muted backpack lights. It records the mute as a file named micMuted in its persistent
// folder, and when it starts it mutes itself again if that file is there.
//
// The robot offers no call to toggle it. This goes in over the robot's own root SSH login, as
// backlight.go does, creates or deletes that file, and restarts the robot's programs
// (anki-robot.target) so the animation process reads it. The restart is asked for without waiting
// for it; until the programs are back the camera and every SDK call fail. A read only tests for the
// file and restarts nothing. Only the fixed commands below are ever sent; nothing from the request
// reaches the robot's shell.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
)

const (
	micMuteFile    = "/data/data/com.anki.victor/persistent/micMuted"
	micMuteRestart = "systemctl --no-block restart anki-robot.target"
	micMuteReadCmd = "if [ -e " + micMuteFile + " ]; then echo muted; else echo live; fi"
	micMuteCreate  = "touch " + micMuteFile + " && chown anki:anki " + micMuteFile + " && chmod 660 " + micMuteFile
	micMuteRemove  = "rm -f " + micMuteFile
	micMuteOnCmd   = "if [ -e " + micMuteFile + " ]; then echo muted; elif " + micMuteCreate +
		" && " + micMuteRestart + "; then echo muted restarting; else " + micMuteRemove +
		" && echo live restart_failed; fi"
	micMuteOffCmd = "if [ ! -e " + micMuteFile + " ]; then echo live; elif " + micMuteRemove +
		"; then if " + micMuteRestart + "; then echo live restarting; else " + micMuteCreate +
		" && echo muted restart_failed; fi; else exit 1; fi"
)

// One change at a time per pod, so two quick requests cannot both restart the robot.
var micMuteMu sync.Mutex

type micMuteAnswer struct {
	muted         bool
	restarting    bool
	restartFailed bool
}

// parseMicMute reads what one of the three commands printed: "muted" or "live", optionally
// followed by "restarting" or "restart_failed".
func parseMicMute(out string) (micMuteAnswer, error) {
	var ans micMuteAnswer
	fields := strings.Fields(out)
	if len(fields) < 1 || len(fields) > 2 {
		return ans, errors.New("expected one or two words")
	}
	switch fields[0] {
	case "muted":
		ans.muted = true
	case "live":
	default:
		return ans, errors.New("unknown state")
	}
	if len(fields) == 2 {
		switch fields[1] {
		case "restarting":
			ans.restarting = true
		case "restart_failed":
			ans.restartFailed = true
		default:
			return ans, errors.New("unknown outcome")
		}
	}
	return ans, nil
}

func handleMicMute(w http.ResponseWriter, r *http.Request) {
	if esn, ip, ok := resolveRobotSettingsTarget(w, r); ok {
		handleMicMuteWith(w, r, esn, ip, sshRobotShell)
	}
}

func handleMicMuteWith(w http.ResponseWriter, r *http.Request, esn string, ip string, shell robotShell) {
	cmd, wantMuted, isSet := micMuteReadCmd, false, false
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		switch strings.TrimSpace(r.URL.Query().Get("muted")) {
		case "true":
			cmd, wantMuted, isSet = micMuteOnCmd, true, true
		case "false":
			cmd, wantMuted, isSet = micMuteOffCmd, false, true
		default:
			writeRobotSettingJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "muted must be true or false"})
			return
		}
	default:
		writeRobotSettingJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "use GET or POST"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), robotSSHTimeout)
	defer cancel()
	micMuteMu.Lock()
	defer micMuteMu.Unlock()
	if ctx.Err() != nil {
		writeRobotSettingJSON(w, http.StatusGatewayTimeout, map[string]interface{}{"ok": false, "error": "robot_ssh_timeout"})
		return
	}
	out, err := shell(ctx, ip, cmd)
	if errors.Is(err, errBacklightNoKey) {
		writeRobotSettingJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"ok": false, "error": errBacklightNoKey.Error()})
		return
	}
	if err != nil {
		writeRobotSettingJSON(w, http.StatusBadGateway, map[string]interface{}{"ok": false, "error": "robot_ssh_failed"})
		return
	}
	ans, err := parseMicMute(out)
	// A read never restarts anything, and a change must end in the state asked for.
	if err != nil || (!isSet && (ans.restarting || ans.restartFailed)) || (isSet && !ans.restartFailed && ans.muted != wantMuted) {
		writeRobotSettingJSON(w, http.StatusBadGateway, map[string]interface{}{"ok": false, "error": "robot_answer_not_understood"})
		return
	}
	if ans.restartFailed {
		// The command restored the old file state, allowing the change to be retried.
		writeRobotSettingJSON(w, http.StatusBadGateway, map[string]interface{}{
			"ok": false, "error": "restart_failed", "serial": esn, "muted": ans.muted})
		return
	}
	writeRobotSettingJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "serial": esn, "muted": ans.muted, "restarting": ans.restarting})
}
