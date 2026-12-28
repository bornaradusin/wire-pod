package sdkapp

// Runtime Cryosleep mute of one Vector (no anki-robot.target restart, no wake, no privacy LEDs).
//
// GET  /api-sdk/cryo_mute?serial=<esn>                   reads pod gate + runtime console state
// POST /api-sdk/cryo_mute?serial=<esn>&muted=true|false  enforces/clears pod gate + console state
//
// Setting muted=true gates incoming voice requests in preqs for that ESN and calls Vector's
// vic-anim (:8889) and vic-engine (:8888) HTTP console endpoints to suppress wake-word response,
// disable mic data processing, zero Wwise master output, and assert SleepCycleForceSleep
// without touching persistent/micMuted, ROBOT_SETTINGS master_volume JDOC, or restarting
// anki-robot.target, and without sending AppIntent system_sleep (which wakes sleeping robots).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

const (
	cryoAnimPort         = 8889
	cryoEnginePort       = 8888
	cryoConsoleTimeout   = 3 * time.Second
	cryoTotalTimeout     = 8 * time.Second
	cryoMaxBodyBytes     = 4096
	cryoMaxReconcileESNs = 64
	cryoReconcilePeriod  = 30 * time.Second
)

type consoleGetter func(ctx context.Context, ip string, port int, pathQuery string) (int, string, error)

type cryoConsoleStep struct {
	port      int
	pathQuery string
	kind      string
	wantBool  bool
}

var (
	cryoStatePath   = ""
	cryoLoaded      = false
	cryoLoadErr     error
	cryoStartOnce   sync.Once
	cryoGateMu      sync.RWMutex
	cryoMutedESNs   = make(map[string]bool)
	cryoActuateMu   sync.Mutex
	cryoReadQueries = []struct {
		port      int
		pathQuery string
	}{
		{cryoAnimPort, "/consolevarget?key=SuppressTriggerResponse"},
		{cryoAnimPort, "/consolevarget?key=MicData_ForceDisableMicDataProc"},
		{cryoEnginePort, "/consolevarget?key=RespondsToTriggerWord"},
		{cryoEnginePort, "/consolevarget?key=SleepCycleForceSleep"},
	}
	cryoMuteSteps = []cryoConsoleStep{
		{cryoAnimPort, "/consolevarset?key=SuppressTriggerResponse&value=true", "var", true},
		{cryoAnimPort, "/consolevarset?key=MicData_ForceDisableMicDataProc&value=true", "var", true},
		{cryoEnginePort, "/consolevarset?key=RespondsToTriggerWord&value=false", "var", false},
		{cryoAnimPort, "/consolefunccall?func=SetAudioParameter&args=Robot_Vic_Volume_Master+0.0", "func", false},
		{cryoAnimPort, "/consolefunccall?func=StopAllAudioEvents", "func", false},
		{cryoEnginePort, "/consolevarset?key=SleepCycleForceSleep&value=true", "var", true},
	}
	cryoUnmuteSteps = []cryoConsoleStep{
		{cryoEnginePort, "/consolevarset?key=SleepCycleForceSleep&value=false", "var", false},
		{cryoAnimPort, "/consolevarset?key=MicData_ForceDisableMicDataProc&value=false", "var", false},
		{cryoAnimPort, "/consolevarset?key=SuppressTriggerResponse&value=false", "var", false},
		{cryoEnginePort, "/consolevarset?key=RespondsToTriggerWord&value=true", "var", true},
		{cryoAnimPort, "/consolefunccall?func=SetAudioParameter&args=Robot_Vic_Volume_Master+1.0", "func", false},
	}
	errCryoConsoleFailed = errors.New("robot_console_failed")
	errCryoBadAnswer     = errors.New("robot_answer_not_understood")
)

func normalizeCryoESN(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "vic:")
	if !vars.ValidESN(s) {
		return ""
	}
	return s
}

func cryoConfigured() bool {
	setting := os.Getenv("WIREPOD_CRYOSLEEP")
	return setting == "1" || strings.EqualFold(setting, "true")
}

func cryoRobotIP(esn string) (string, error) {
	for _, robot := range vars.GetBotInfo().Robots {
		if esn != "" && strings.EqualFold(robot.Esn, esn) {
			ip := net.ParseIP(strings.TrimSpace(vars.HostOnly(robot.IPAddress)))
			if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
				return "", errors.New("robot has no usable console address")
			}
			return ip.String(), nil
		}
	}
	return "", errors.New("robot not enrolled")
}

func cryoStateFilePath() string {
	if cryoStatePath != "" {
		return cryoStatePath
	}
	if strings.TrimSpace(vars.JdocsDir) == "" {
		return ""
	}
	return filepath.Join(vars.JdocsDir, "cryoMute.json")
}

func ensureCryoLoadedLocked() {
	if cryoLoaded {
		return
	}
	cryoLoaded = true
	path := cryoStateFilePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			cryoLoadErr = errors.New("cannot read Cryosleep state")
		}
		return
	}
	var disk map[string]bool
	if err := json.Unmarshal(raw, &disk); err != nil || disk == nil {
		cryoLoadErr = errors.New("invalid Cryosleep state")
		logger.Println("Cryosleep: saved state is invalid")
		return
	}
	for k, v := range disk {
		if esn := normalizeCryoESN(k); v && esn != "" {
			cryoMutedESNs[esn] = true
		}
	}
}

func saveCryoLocked() error {
	if cryoLoadErr != nil {
		return cryoLoadErr
	}
	path := cryoStateFilePath()
	if path == "" {
		return errors.New("Cryosleep state path is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cryoMutedESNs, "", "  ")
	if err != nil {
		return err
	}
	return vars.WriteFileAtomic(path, append(raw, '\n'), 0o600)
}

// IsCryoMuted reports whether wire-pod is holding Cryosleep voice suppression for serial/device.
func IsCryoMuted(device string) bool {
	if !cryoConfigured() {
		return false
	}
	esn := normalizeCryoESN(device)
	if esn == "" {
		return false
	}
	cryoGateMu.RLock()
	loaded := cryoLoaded
	muted := cryoMutedESNs[esn] || cryoLoadErr != nil
	cryoGateMu.RUnlock()
	if loaded {
		return muted
	}
	cryoGateMu.Lock()
	ensureCryoLoadedLocked()
	muted = cryoMutedESNs[esn] || cryoLoadErr != nil
	cryoGateMu.Unlock()
	return muted
}

func setPodCryoMuted(device string, muted bool) error {
	esn := normalizeCryoESN(device)
	if esn == "" {
		return errors.New("invalid robot serial")
	}
	cryoGateMu.Lock()
	ensureCryoLoadedLocked()
	if cryoLoadErr != nil {
		cryoGateMu.Unlock()
		return cryoLoadErr
	}
	previous := cryoMutedESNs[esn]
	if previous != muted {
		if muted {
			cryoMutedESNs[esn] = true
		} else {
			delete(cryoMutedESNs, esn)
		}
		if err := saveCryoLocked(); err != nil {
			if previous {
				cryoMutedESNs[esn] = true
			} else {
				delete(cryoMutedESNs, esn)
			}
			cryoGateMu.Unlock()
			return err
		}
	}
	cryoGateMu.Unlock()
	if muted {
		ttr.DropQueuedIntent(esn)
		stopCryoCamera(esn)
	}
	return nil
}

func cryoSnapshotESNs() []string {
	cryoGateMu.Lock()
	ensureCryoLoadedLocked()
	esns := make([]string, 0, len(cryoMutedESNs))
	for esn, on := range cryoMutedESNs {
		if on {
			esns = append(esns, esn)
		}
	}
	cryoGateMu.Unlock()
	sort.Strings(esns)
	if len(esns) > cryoMaxReconcileESNs {
		esns = esns[:cryoMaxReconcileESNs]
	}
	return esns
}

func reconcileCryoOnce(ctx context.Context, ipLookup func(string) (string, error), getter consoleGetter) {
	if ctx == nil || ipLookup == nil || getter == nil {
		return
	}
	for _, esn := range cryoSnapshotESNs() {
		ip, err := ipLookup(esn)
		if err != nil || strings.TrimSpace(ip) == "" {
			continue
		}
		cryoActuateMu.Lock()
		if IsCryoMuted(esn) {
			stepCtx, cancel := context.WithTimeout(ctx, cryoTotalTimeout)
			robotMuted, rerr := readRobotCryoMuted(stepCtx, ip, getter)
			if rerr == nil && !robotMuted {
				if serr := runCryoSteps(stepCtx, ip, cryoMuteSteps, getter); serr != nil {
					logger.Println("cryo_mute: reconcile re-mute failed for " + esn + ": " + serr.Error())
				} else {
					logger.Println("cryo_mute: re-applied console mute after robot reboot for " + esn)
				}
			}
			cancel()
		}
		cryoActuateMu.Unlock()
	}
}

// startCryoMuteFromDisk loads persisted Cryosleep gates and keeps robot runtime vars aligned across reboots.
func startCryoMuteFromDisk() {
	cryoStartOnce.Do(func() {
		cryoGateMu.Lock()
		ensureCryoLoadedLocked()
		cryoGateMu.Unlock()
		go func() {
			ticker := time.NewTicker(cryoReconcilePeriod)
			defer ticker.Stop()
			reconcileCryoOnce(context.Background(), cryoRobotIP, httpConsoleGet)
			for range ticker.C {
				reconcileCryoOnce(context.Background(), cryoRobotIP, httpConsoleGet)
			}
		}()
	})
}

func httpConsoleGet(ctx context.Context, ip string, port int, pathQuery string) (int, string, error) {
	hostPort := net.JoinHostPort(ip, strconv.Itoa(port))
	url := fmt.Sprintf("http://%s%s", hostPort, pathQuery)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	client := &http.Client{
		Timeout: cryoConsoleTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, cryoMaxBodyBytes+1))
	if err != nil {
		return resp.StatusCode, "", err
	}
	if len(body) > cryoMaxBodyBytes {
		return resp.StatusCode, "", errors.New("robot console response was too large")
	}
	return resp.StatusCode, string(body), nil
}

func parseConsoleBool(raw string) (bool, error) {
	cleaned := strings.ReplaceAll(raw, "<br>", " ")
	fields := strings.Fields(strings.ToLower(cleaned))
	if len(fields) != 1 {
		return false, errCryoBadAnswer
	}
	switch fields[0] {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errCryoBadAnswer
	}
}

func checkConsoleFuncAnswer(raw string) error {
	low := strings.ToLower(raw)
	for _, bad := range []string{"failed", "not found", "error", "invalid"} {
		if strings.Contains(low, bad) {
			return errCryoBadAnswer
		}
	}
	return nil
}

func readRobotCryoMuted(ctx context.Context, ip string, getter consoleGetter) (bool, error) {
	var vals [4]bool
	for i, q := range cryoReadQueries {
		code, body, err := getter(ctx, ip, q.port, q.pathQuery)
		if err != nil || code != http.StatusOK {
			return false, errCryoConsoleFailed
		}
		v, err := parseConsoleBool(body)
		if err != nil {
			return false, errCryoBadAnswer
		}
		vals[i] = v
	}
	return vals[0] && vals[1] && !vals[2] && vals[3], nil
}

func runCryoSteps(ctx context.Context, ip string, steps []cryoConsoleStep, getter consoleGetter) error {
	for _, step := range steps {
		code, body, err := getter(ctx, ip, step.port, step.pathQuery)
		if err != nil || code != http.StatusOK {
			return errCryoConsoleFailed
		}
		if step.kind == "var" {
			got, err := parseConsoleBool(body)
			if err != nil || got != step.wantBool {
				return errCryoBadAnswer
			}
		} else if err := checkConsoleFuncAnswer(body); err != nil {
			return err
		}
	}
	return nil
}

func handleCryoMute(w http.ResponseWriter, r *http.Request) {
	if !cryoConfigured() {
		http.NotFound(w, r)
		return
	}
	if !webguard.Authorized(r) {
		http.Error(w, "Cryosleep requires an access key or a signed-in session", http.StatusUnauthorized)
		return
	}
	esn := normalizeCryoESN(r.URL.Query().Get("serial"))
	ip, err := cryoRobotIP(esn)
	if err != nil {
		writeCryoJSON(w, http.StatusNotFound, map[string]interface{}{"ok": false, "error": err.Error()})
		return
	}
	handleCryoMuteWith(w, r, esn, ip, httpConsoleGet)
}

func writeCryoJSON(w http.ResponseWriter, status int, body map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeCryoMuteErr(w http.ResponseWriter, esn string, podGated bool, err error) {
	code := errCryoBadAnswer.Error()
	if errors.Is(err, errCryoConsoleFailed) {
		code = errCryoConsoleFailed.Error()
	}
	writeCryoJSON(w, http.StatusBadGateway, map[string]interface{}{
		"ok": false, "error": code, "serial": esn, "pod_gated": podGated,
	})
}

func handleCryoMuteWith(w http.ResponseWriter, r *http.Request, esn string, ip string, getter consoleGetter) {
	isSet, wantMuted := false, false
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		switch strings.TrimSpace(r.URL.Query().Get("muted")) {
		case "true":
			isSet, wantMuted = true, true
		case "false":
			isSet, wantMuted = true, false
		default:
			writeCryoJSON(w, http.StatusBadRequest, map[string]interface{}{"ok": false, "error": "muted must be true or false"})
			return
		}
	default:
		writeCryoJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"ok": false, "error": "use GET or POST"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cryoTotalTimeout)
	defer cancel()
	if !isSet {
		podGated := IsCryoMuted(esn)
		robotMuted, err := readRobotCryoMuted(ctx, ip, getter)
		if err != nil {
			writeCryoMuteErr(w, esn, podGated, err)
			return
		}
		writeCryoJSON(w, http.StatusOK, map[string]interface{}{
			"ok": true, "serial": esn, "muted": podGated && robotMuted,
			"pod_gated": podGated, "robot_muted": robotMuted,
		})
		return
	}
	cryoActuateMu.Lock()
	defer cryoActuateMu.Unlock()
	if err := ctx.Err(); err != nil {
		writeCryoMuteErr(w, esn, IsCryoMuted(esn), errCryoConsoleFailed)
		return
	}
	stateError := func() {
		writeCryoJSON(w, http.StatusInternalServerError, map[string]interface{}{
			"ok": false, "error": "cannot persist Cryosleep state", "serial": esn, "pod_gated": IsCryoMuted(esn),
		})
	}
	steps := cryoUnmuteSteps
	if wantMuted {
		if err := setPodCryoMuted(esn, true); err != nil {
			stateError()
			return
		}
		steps = cryoMuteSteps
	}
	if err := runCryoSteps(ctx, ip, steps, getter); err != nil {
		writeCryoMuteErr(w, esn, IsCryoMuted(esn), err)
		return
	}
	if !wantMuted {
		if err := setPodCryoMuted(esn, false); err != nil {
			stateError()
			return
		}
	}
	writeCryoJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "serial": esn, "muted": wantMuted, "pod_gated": wantMuted, "robot_muted": wantMuted,
	})
}
