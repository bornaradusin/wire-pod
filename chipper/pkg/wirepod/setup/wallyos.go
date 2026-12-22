package botsetup

// WallyOS setup helpers: find the newest WallyOS release, serve it to robots over plain http
// (BLE OTA needs http), check what a robot runs over SSH and install WallyOS over SSH.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"golang.org/x/crypto/ssh"
)

// The community unlock for locked production robots, from websetup.skittle.dev (Froggitti and kercre123).
// The robot downloads it straight from there. If that server can't be reached, it downloads the copy
// the WallyOS setup keeps (same file, plain http for robots).
const UnlockProdOTAURL = "http://websetup.skittle.dev/static/firmware/utility/Unlock-Prod.ota"
const UnlockProdMirrorURL = "http://wallyos-dl.pc5-results.workers.dev/unlock/Unlock-Prod.ota"

// unlockOTAURL returns the first unlock address that answers: Froggitti's first, then the WallyOS copy
func unlockOTAURL() string {
	cl := &http.Client{Timeout: 10 * time.Second}
	for _, u := range []string{UnlockProdOTAURL, UnlockProdMirrorURL} {
		resp, err := cl.Head(u)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && resp.ContentLength > 1<<20 {
				return u
			}
			err = fmt.Errorf("%s", resp.Status)
		}
		logger.Println("Unlock download not available at " + u + ": " + err.Error())
	}
	return UnlockProdOTAURL
}

const wallyOSReleaseAPI = "https://api.github.com/repos/bornaradusin/WallyOS/releases/latest"

type WallyOSRelease struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	Asset   string `json:"asset"`
	URL     string `json:"url"`
	Size    int64  `json:"size"`
}

var (
	wallyRelMu     sync.Mutex
	wallyRel       *WallyOSRelease
	wallyRelLoaded time.Time
)

var wallyAssetRe = regexp.MustCompile(`^wallyos-.+\.ota$`)

// LatestWallyOS returns the newest published WallyOS release (cached for 10 minutes)
func LatestWallyOS() (*WallyOSRelease, error) {
	wallyRelMu.Lock()
	defer wallyRelMu.Unlock()
	if wallyRel != nil && time.Since(wallyRelLoaded) < 10*time.Minute {
		return wallyRel, nil
	}
	cl := &http.Client{Timeout: 20 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, wallyOSReleaseAPI, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github returned %s", resp.Status)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Name    string `json:"name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	for _, a := range rel.Assets {
		if wallyAssetRe.MatchString(a.Name) {
			wallyRel = &WallyOSRelease{
				Version: strings.TrimPrefix(rel.TagName, "v"),
				Name:    rel.Name,
				Asset:   a.Name,
				URL:     a.URL,
				Size:    a.Size,
			}
			wallyRelLoaded = time.Now()
			return wallyRel, nil
		}
	}
	return nil, errors.New("the latest WallyOS release has no .ota file")
}

// WallyOSLocalOTAURL is the plain-http address robots can download the newest WallyOS from
func WallyOSLocalOTAURL() string {
	return "http://" + net.JoinHostPort(vars.GetOutboundIP().String(), vars.WebPort) + "/api-wallyos/wallyos.ota"
}

func serveWallyOSOTA(w http.ResponseWriter, r *http.Request) {
	rel, err := LatestWallyOS()
	if err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusBadGateway)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, rel.URL, nil)
	if err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(resp.StatusCode)
	logger.Println("Serving WallyOS " + rel.Version + " to " + r.RemoteAddr)
	if _, err := io.Copy(w, resp.Body); err != nil {
		logger.Println("WallyOS download to " + r.RemoteAddr + " stopped: " + err.Error())
	}
}

func dialRobot(ip string, key []byte) (*ssh.Client, error) {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return nil, errors.New("invalid IP address")
	}
	// robots are on the local network: never SSH out to the internet from here
	if !(parsed.IsPrivate() || parsed.IsLinkLocalUnicast()) {
		return nil, errors.New("the robot's address must be on your local network")
	}
	signer, err := sshSigner(key)
	if err != nil {
		return nil, err
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(ip, "22"), &ssh.ClientConfig{
		User:              "root",
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   ssh.InsecureIgnoreHostKey(),
		HostKeyAlgorithms: []string{"ssh-rsa", "ecdsa-sha2-nistp256"},
		Timeout:           5 * time.Second,
	})
	if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
		return nil, errors.New(ErrSSHKeyRejected)
	}
	return client, err
}

// key=value lines -> map
func parseKV(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

const robotCheckCmd = `echo "esn=$(emr-cat e 2>/dev/null)"; ` +
	`echo "version=$(getprop ro.anki.version 2>/dev/null)"; ` +
	`echo "wallyos=$(cat /etc/wallyos-version 2>/dev/null)"; ` +
	`grep -q 'bornaradusin/WallyOS' /anki/etc/update-engine.env 2>/dev/null && echo "wallyos_updates=1"; ` +
	`grep -q 'anki.dev' /proc/cmdline 2>/dev/null && echo "dev=1"; ` +
	`uname -a | grep -q Vector && echo "vector=1"; true`

func checkRobot(ip string, key []byte) (map[string]any, error) {
	client, err := dialRobot(ip, key)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	out, err := runCmd(client, robotCheckCmd)
	if err != nil {
		return nil, err
	}
	kv := parseKV(out)
	if kv["vector"] != "1" {
		return nil, errors.New("the remote device is not a vector")
	}
	return map[string]any{
		"esn":             strings.ToLower(kv["esn"]),
		"version":         kv["version"],
		"wallyos":         kv["wallyos"] != "" || kv["wallyos_updates"] == "1",
		"wallyos_version": kv["wallyos"],
		"dev":             kv["dev"] == "1",
	}, nil
}

const updateStatusCmd = `d=/run/update-engine; ` +
	`echo "progress=$(cat $d/progress 2>/dev/null)"; ` +
	`echo "expected=$(cat $d/expected-size 2>/dev/null)"; ` +
	`echo "error=$(cat $d/error 2>/dev/null | head -n1)"; ` +
	`test -f $d/done && echo "done=1"; ` +
	`(pgrep -f '[u]pdate-os' >/dev/null || systemctl -q is-active update-engine) && echo "running=1"; true`

func startSSHInstall(ip string, key []byte, url string) error {
	if strings.ContainsAny(url, "'\"`$\\ \n") {
		return errors.New("invalid OTA URL")
	}
	client, err := dialRobot(ip, key)
	if err != nil {
		return err
	}
	defer client.Close()
	if out, err := runCmd(client, "command -v update-os || true"); err != nil || strings.TrimSpace(out) == "" {
		return errors.New("this robot has no update-os command, install WallyOS over Bluetooth instead")
	}
	// clear the last run's status files so the progress poll only sees this install
	cmd := "rm -f /run/update-engine/done /run/update-engine/error /run/update-engine/progress /run/update-engine/expected-size; " +
		"setsid nohup update-os '" + url + "' >/run/wallyos-install.log 2>&1 </dev/null & sleep 1; true"
	if _, err := runCmd(client, cmd); err != nil {
		return err
	}
	logger.Println("Started a WallyOS install over SSH on " + ip)
	return nil
}

func installStatus(ip string, key []byte) map[string]any {
	client, err := dialRobot(ip, key)
	if err != nil {
		// the robot drops off the network while it reboots into the new system
		return map[string]any{"state": "unreachable", "detail": err.Error()}
	}
	defer client.Close()
	out, err := runCmd(client, updateStatusCmd)
	if err != nil {
		return map[string]any{"state": "unreachable", "detail": err.Error()}
	}
	kv := parseKV(out)
	progress, _ := strconv.ParseInt(kv["progress"], 10, 64)
	expected, _ := strconv.ParseInt(kv["expected"], 10, 64)
	res := map[string]any{"progress": progress, "expected": expected}
	switch {
	case kv["error"] != "" && kv["error"] != "Unclean exit" && kv["running"] != "1":
		res["state"] = "error"
		res["detail"] = kv["error"]
	case kv["done"] == "1":
		res["state"] = "rebooting"
	case kv["running"] == "1":
		res["state"] = "installing"
	default:
		res["state"] = "idle"
	}
	return res
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func WallyOSAPI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api-wallyos/wallyos.ota":
		serveWallyOSOTA(w, r)
		return
	case "/api-wallyos/latest":
		rel, err := LatestWallyOS()
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		writeJSON(w, rel)
		return
	case "/api-wallyos/server_info":
		writeJSON(w, map[string]any{
			"epconfig": vars.Config().Server.EPConfig,
			"language": vars.Config().STT.Language,
			"unit":     vars.Config().Weather.Unit,
		})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	key, err := readOptionalKey(r)
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	ip := strings.TrimSpace(r.FormValue("ip"))
	switch r.URL.Path {
	case "/api-wallyos/check":
		info, err := checkRobot(ip, key)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		writeJSON(w, info)
	case "/api-wallyos/install_ssh":
		rel, err := LatestWallyOS()
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		if err := startSSHInstall(ip, key, rel.URL); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprint(w, "running")
	case "/api-wallyos/install_status":
		writeJSON(w, installStatus(ip, key))
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func RegisterWallyOSAPI() {
	http.HandleFunc("/api-wallyos/", WallyOSAPI)
}
