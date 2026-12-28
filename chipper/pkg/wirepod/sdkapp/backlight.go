package sdkapp

// Face backlight of one Vector.
//
// GET  /api-sdk/backlight?serial=<esn>            reads the level
// POST /api-sdk/backlight?serial=<esn>&level=<n>  sets it, n from 0 (off) to 20
//
// The robot offers no SDK call for its backlight. It is a pair of LED controls on the robot
// itself, so this goes in over the robot's own root SSH login and writes them. That login only
// exists on developer and OSKR robots. Both ROBOT_SSH_KEY_PATH and
// ROBOT_SSH_KNOWN_HOSTS must be configured.
//
// Only the two fixed commands below are ever sent. The level is checked as a number in range
// before it is placed in the command, and nothing from the request reaches the robot's shell.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	backlightMax       = 20
	backlightLeftPath  = "/sys/class/leds/face-backlight-left/brightness"
	backlightRightPath = "/sys/class/leds/face-backlight-right/brightness"
	backlightReadCmd   = "cat " + backlightLeftPath + " " + backlightRightPath
)

var (
	robotSSHDialTimeout = 4 * time.Second
	robotSSHTimeout     = 8 * time.Second
	errBacklightNoKey   = errors.New("robot_ssh_not_configured")
)

// robotShell runs one fixed command on the robot and returns its output.
type robotShell func(ctx context.Context, ip string, cmd string) (string, error)

func backlightSetCmd(level int) (string, error) {
	if level < 0 || level > backlightMax {
		return "", fmt.Errorf("level must be 0 to %d", backlightMax)
	}
	return fmt.Sprintf("echo %d > %s && echo %d > %s && %s",
		level, backlightLeftPath, level, backlightRightPath, backlightReadCmd), nil
}

// parseBacklight reads the two levels the robot printed, left then right.
func parseBacklight(out string) (int, int, error) {
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("expected two levels, got %d", len(fields))
	}
	left, errL := strconv.Atoi(fields[0])
	right, errR := strconv.Atoi(fields[1])
	if errL != nil || errR != nil || left < 0 || right < 0 || left > 255 || right > 255 {
		return 0, 0, errors.New("levels are not numbers in range")
	}
	return left, right, nil
}

type robotCommandOutput struct {
	bytes.Buffer
}

func (b *robotCommandOutput) Write(data []byte) (int, error) {
	if b.Len()+len(data) > 512 {
		return 0, errors.New("robot command returned too much output")
	}
	return b.Buffer.Write(data)
}

func robotSSHFiles() (string, string) {
	return strings.TrimSpace(os.Getenv("ROBOT_SSH_KEY_PATH")),
		strings.TrimSpace(os.Getenv("ROBOT_SSH_KNOWN_HOSTS"))
}

func resolveRobotSettingsTarget(w http.ResponseWriter, r *http.Request) (esn string, ip string, ok bool) {
	keyPath, knownHosts := robotSSHFiles()
	if keyPath == "" || knownHosts == "" {
		http.NotFound(w, r)
		return "", "", false
	}
	if !webguard.Authorized(r) {
		http.Error(w, "robot settings require an access key or a signed-in session", http.StatusUnauthorized)
		return "", "", false
	}
	esn = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("serial")))
	if vars.ValidESN(esn) {
		for _, bot := range vars.GetBotInfo().Robots {
			if strings.EqualFold(bot.Esn, esn) {
				ip := net.ParseIP(vars.HostOnly(bot.IPAddress))
				if ip != nil && !ip.IsUnspecified() && !ip.IsMulticast() {
					return esn, ip.String(), true
				}
				break
			}
		}
	}
	writeRobotSettingJSON(w, http.StatusNotFound, map[string]interface{}{
		"ok": false, "error": "robot_not_found",
	})
	return "", "", false
}

func sshRobotShell(ctx context.Context, ip string, cmd string) (string, error) {
	keyPath, hostsPath := robotSSHFiles()
	if keyPath == "" || hostsPath == "" {
		return "", errBacklightNoKey
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		return "", errBacklightNoKey
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return "", errBacklightNoKey
	}
	verifyHost, err := knownhosts.New(hostsPath)
	if err != nil {
		return "", errBacklightNoKey
	}
	addr := net.JoinHostPort(ip, "22")
	dialer := net.Dialer{Timeout: robotSSHDialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	config := &ssh.ClientConfig{
		User:            "root",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: verifyHost,
	}
	sconn, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		return "", err
	}
	client := ssh.NewClient(sconn, chans, reqs)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var out robotCommandOutput
	session.Stdout = &out
	err = session.Run(cmd)
	return out.String(), err
}

func writeRobotSettingJSON(w http.ResponseWriter, code int, body map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func backlightPayload(esn string, left int, right int) map[string]interface{} {
	level := left
	if right < level {
		level = right
	}
	return map[string]interface{}{
		"ok": true, "serial": esn, "level": level, "left": left, "right": right, "max": backlightMax,
	}
}

func handleBacklight(w http.ResponseWriter, r *http.Request) {
	if esn, ip, ok := resolveRobotSettingsTarget(w, r); ok {
		handleBacklightWith(w, r, esn, ip, sshRobotShell)
	}
}

func handleBacklightWith(w http.ResponseWriter, r *http.Request, esn string, ip string, shell robotShell) {
	cmd := backlightReadCmd
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		level, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("level")))
		if err != nil {
			writeRobotSettingJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "level must be a whole number"})
			return
		}
		cmd, err = backlightSetCmd(level)
		if err != nil {
			writeRobotSettingJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
			return
		}
	default:
		writeRobotSettingJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "use GET or POST"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), robotSSHTimeout)
	defer cancel()
	out, err := shell(ctx, ip, cmd)
	if errors.Is(err, errBacklightNoKey) {
		writeRobotSettingJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"ok": false, "error": errBacklightNoKey.Error()})
		return
	}
	if err != nil {
		writeRobotSettingJSON(w, http.StatusBadGateway, map[string]interface{}{"ok": false, "error": "robot_ssh_failed"})
		return
	}
	left, right, err := parseBacklight(out)
	if err != nil {
		writeRobotSettingJSON(w, http.StatusBadGateway, map[string]interface{}{"ok": false, "error": "robot_answer_not_understood"})
		return
	}
	writeRobotSettingJSON(w, http.StatusOK, backlightPayload(esn, left, right))
}
