package webserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/scripting"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/localization"
	processreqs "github.com/kercre123/wire-pod/chipper/pkg/wirepod/preqs"
	botsetup "github.com/kercre123/wire-pod/chipper/pkg/wirepod/setup"
)

var SttInitFunc func() error

func alarmAPI(w http.ResponseWriter, r *http.Request) {
	engine := alarms.Default()
	if engine == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/alarms/enabled" {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	engine.ServeAPI(w, r, strings.TrimPrefix(r.URL.Path, "/api/alarms/"))
}

func apiHandler(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/api/") {
	case "add_custom_intent":
		handleAddCustomIntent(w, r)
	case "edit_custom_intent":
		handleEditCustomIntent(w, r)
	case "get_custom_intents_json":
		handleGetCustomIntentsJSON(w)
	case "remove_custom_intent":
		handleRemoveCustomIntent(w, r)
	case "set_weather_api":
		handleSetWeatherAPI(w, r)
	case "get_weather_api":
		handleGetWeatherAPI(w)
	case "set_kg_api":
		handleSetKGAPI(w, r)
	case "get_kg_api":
		handleGetKGAPI(w)
	case "set_test_features":
		handleSetTestFeatures(w, r)
	case "get_test_features":
		handleGetTestFeatures(w)
	case "set_stt_info":
		handleSetSTTInfo(w, r)
	case "get_download_status":
		handleGetDownloadStatus(w)
	case "get_stt_info":
		handleGetSTTInfo(w)
	case "get_config":
		handleGetConfig(w)
	case "get_logs":
		handleGetLogs(w)
	case "get_debug_logs":
		handleGetDebugLogs(w)
	case "is_running":
		handleIsRunning(w)
	case "delete_chats":
		handleDeleteChats(w)
	case "get_version_info":
		handleGetVersionInfo(w)
	case "update_now":
		handleUpdateNow(w, r)
	case "generate_certs":
		handleGenerateCerts(w)
	case "is_api_v3":
		fmt.Fprintf(w, "it is!")
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func handleAddCustomIntent(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var intent vars.CustomIntent
	if err := json.NewDecoder(r.Body).Decode(&intent); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if anyEmpty(intent.Name, intent.Description, intent.Intent) || len(intent.Utterances) == 0 {
		http.Error(w, "missing required field (name, description, utterances, and intent are required)", http.StatusBadRequest)
		return
	}
	intent.LuaScript = strings.TrimSpace(intent.LuaScript)
	if intent.LuaScript != "" {
		if err := scripting.ValidateLuaScript(intent.LuaScript); err != nil {
			http.Error(w, "lua validation error: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := vars.AddCustomIntent(intent); err != nil {
		http.Error(w, "error saving intent: "+err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprint(w, "Intent added successfully.")
}

func handleEditCustomIntent(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var request struct {
		Number int `json:"number"`
		vars.CustomIntent
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if request.LuaScript != "" {
		if err := scripting.ValidateLuaScript(request.LuaScript); err != nil {
			http.Error(w, "lua validation error: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	err := vars.EditCustomIntent(request.Number, func(intent *vars.CustomIntent) error {
		if request.Name != "" {
			intent.Name = request.Name
		}
		if request.Description != "" {
			intent.Description = request.Description
		}
		if len(request.Utterances) != 0 {
			intent.Utterances = request.Utterances
		}
		if request.Intent != "" {
			intent.Intent = request.Intent
		}
		if request.Params.ParamName != "" {
			intent.Params.ParamName = request.Params.ParamName
		}
		if request.Params.ParamValue != "" {
			intent.Params.ParamValue = request.Params.ParamValue
		}
		if request.Exec != "" {
			intent.Exec = request.Exec
		}
		if request.LuaScript != "" {
			intent.LuaScript = request.LuaScript
		}
		if len(request.ExecArgs) != 0 {
			intent.ExecArgs = request.ExecArgs
		}
		intent.IsSystemIntent = false
		return nil
	})
	if errors.Is(err, vars.ErrNoSuchIntent) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "error saving intent: "+err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprint(w, "Intent edited successfully.")
}

func handleGetCustomIntentsJSON(w http.ResponseWriter) {
	if !vars.CustomIntentsExist() {
		http.Error(w, "you must create an intent first", http.StatusBadRequest)
		return
	}
	customIntentJSON, err := json.Marshal(vars.GetCustomIntents())
	if err != nil {
		http.Error(w, "could not marshal custom intents", http.StatusInternalServerError)
		logger.Println(err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(customIntentJSON)
}

func handleRemoveCustomIntent(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var request struct {
		Number int `json:"number"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	err := vars.RemoveCustomIntent(request.Number)
	if errors.Is(err, vars.ErrNoSuchIntent) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "error saving intents: "+err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprint(w, "Intent removed successfully.")
}

func handleSetWeatherAPI(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var config struct {
		Provider string `json:"provider"`
		Key      string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&config); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if config.Provider == "" {
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.Weather.Enable = false
		})
	} else {
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.Weather.Enable = true
			if config.Provider != "environment-canada" {
				c.Weather.Key = unmaskKey(strings.TrimSpace(config.Key), c.Weather.Key)
			}
			c.Weather.Provider = config.Provider
		})
	}
	vars.WriteConfigToDisk()
	fmt.Fprint(w, "Changes successfully applied.")
}

func handleGetWeatherAPI(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	weather := vars.Config().Weather
	weather.Key = maskKey(weather.Key)
	json.NewEncoder(w).Encode(weather)
}

func handleSetKGAPI(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	kg := vars.Config().Knowledge
	if err := json.NewDecoder(r.Body).Decode(&kg); err != nil {
		fmt.Println(err)
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	vars.UpdateConfig(func(c *vars.APIConfig) {
		kg.Key = unmaskKey(kg.Key, c.Knowledge.Key)
		c.Knowledge = kg
	})
	vars.WriteConfigToDisk()
	fmt.Fprint(w, "Changes successfully applied.")
}

func handleGetKGAPI(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	kg := vars.Config().Knowledge
	kg.Key = maskKey(kg.Key)
	json.NewEncoder(w).Encode(kg)
}

func handleSetSTTInfo(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var request struct {
		Language string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if vars.Config().STT.Service == "vosk" {
		if !isValidLanguage(request.Language, localization.ValidVoskModels) {
			http.Error(w, "language not valid", http.StatusBadRequest)
			return
		}
		if !vars.IsVoskModelDownloaded(request.Language) {
			go localization.DownloadVoskModel(request.Language)
			fmt.Fprint(w, "downloading language model...")
			return
		}
	} else if vars.Config().STT.Service == "whisper.cpp" {
		if !isValidLanguage(request.Language, localization.ValidVoskModels) {
			http.Error(w, "language not valid", http.StatusBadRequest)
			return
		}
	} else {
		http.Error(w, "service must be vosk or whisper", http.StatusBadRequest)
		return
	}
	vars.UpdateConfig(func(c *vars.APIConfig) {
		c.STT.Language = request.Language
		c.PastInitialSetup = true
	})
	vars.WriteConfigToDisk()
	processreqs.ReloadVosk()
	logger.Println("Reloaded voice processor successfully")
	fmt.Fprint(w, "Language switched successfully.")
}

func handleGetDownloadStatus(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(localization.TakeDownloadStatus()))
}

func handleGetSTTInfo(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(vars.Config().STT)
}

func handleGetConfig(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	cfg := vars.Config()
	cfg.Weather.Key = maskKey(cfg.Weather.Key)
	cfg.Knowledge.Key = maskKey(cfg.Knowledge.Key)
	cfg.Access = vars.AccessConfig{}
	json.NewEncoder(w).Encode(cfg)
}

func handleGetLogs(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(logger.GetLogs()))
}

func handleGetDebugLogs(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte(logger.GetDebugLogs()))
}

func handleIsRunning(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("true"))
}

func handleDeleteChats(w http.ResponseWriter) {
	vars.ClearRememberedChats()
	fmt.Fprint(w, "done")
}

// updateAvailable: latest is a newer version than installed. Versions that aren't numbers only have to differ.
func updateAvailable(installed, latest string) bool {
	a, b := strings.Split(installed, "."), strings.Split(latest, ".")
	for i := 0; i < len(a) && i < len(b); i++ {
		x, errX := strconv.Atoi(a[i])
		y, errY := strconv.Atoi(b[i])
		if errX != nil || errY != nil {
			return installed != latest
		}
		if x != y {
			return y > x
		}
	}
	return len(b) > len(a)
}

// appDownload is where the newest Android, Windows or Mac app is; empty where wire-pod updates itself
func appDownload() string {
	const latest = "https://github.com/bornaradusin/wire-pod/releases/latest/download/"
	switch {
	case runtime.GOOS == "android":
		return latest + "WirePod-android.apk"
	case runtime.GOOS == "windows" && vars.Packaged:
		return latest + "WirePodInstaller.exe"
	case runtime.GOOS == "darwin" && vars.Packaged:
		return latest + "WirePod-mac.dmg"
	}
	return ""
}

func handleGetVersionInfo(w http.ResponseWriter) {
	// a release build of this fork compares itself with this fork's newest release, not the
	// original wire-pod's newest commit (which a fork never matches)
	if vars.Version != "" {
		latest, err := GetLatestReleaseTag("bornaradusin", "wire-pod")
		if err != nil {
			http.Error(w, "error communicating with github (ver): "+err.Error(), http.StatusInternalServerError)
			return
		}
		latest = strings.TrimPrefix(strings.TrimSpace(latest), "v")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"fromsource":       false,
			"installedversion": vars.Version,
			"installedcommit":  vars.CommitSHA,
			"currentversion":   latest,
			"currentcommit":    "",
			"avail":            updateAvailable(vars.Version, latest),
			"download":         appDownload(),
		})
		return
	}
	var installedVer string
	ver, err := os.ReadFile(vars.VersionFile)
	if err == nil {
		installedVer = strings.TrimSpace(string(ver))
	}
	currentVer, err := GetLatestReleaseTag("bornaradusin", "wire-pod")
	if err != nil {
		http.Error(w, "error communicating with github (ver): "+err.Error(), http.StatusInternalServerError)
		return
	}
	currentCommit, err := GetLatestCommitSha()
	if err != nil {
		http.Error(w, "error communicating with github (commit): "+err.Error(), http.StatusInternalServerError)
		return
	}
	type VersionInfo struct {
		FromSource      bool   `json:"fromsource"`
		InstalledVer    string `json:"installedversion"`
		InstalledCommit string `json:"installedcommit"`
		CurrentVer      string `json:"currentversion"`
		CurrentCommit   string `json:"currentcommit"`
		UpdateAvailable bool   `json:"avail"`
	}
	var fromSource bool
	if installedVer == "" {
		fromSource = true
	}
	var uAvail bool
	if fromSource {
		uAvail = !sameCommit(vars.CommitSHA, currentCommit)
	} else {
		uAvail = updateAvailable(strings.TrimPrefix(installedVer, "v"), strings.TrimPrefix(strings.TrimSpace(currentVer), "v"))
	}
	verInfo := VersionInfo{
		FromSource:      fromSource,
		InstalledVer:    installedVer,
		InstalledCommit: vars.CommitSHA,
		CurrentVer:      strings.TrimSpace(currentVer),
		CurrentCommit:   strings.TrimSpace(currentCommit),
		UpdateAvailable: uAvail,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(verInfo)
}

// sameCommit compares two commit ids that may be shortened to different lengths
func sameCommit(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return a == b
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func handleGenerateCerts(w http.ResponseWriter) {
	if err := botsetup.CreateCertCombo(); err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	fmt.Fprint(w, "done")
}

func DisableCachingAndSniffing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate, max-age=0")
		w.Header().Set("pragma", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Expires", "0")
		next.ServeHTTP(w, r)
	})
}

func StartWebServer() {
	botsetup.RegisterSSHAPI()
	botsetup.RegisterBLEAPI()
	botsetup.RegisterWallyOSAPI()
	http.HandleFunc("/api/", apiHandler)
	http.HandleFunc("/api/alarms/", alarmAPI)
	http.HandleFunc("/api-auth/", webguard.AccessAPI)
	http.HandleFunc("/session-certs/", certHandler)
	var webRoot http.Handler
	if runtime.GOOS == "darwin" && vars.Packaged {
		appPath, _ := os.Executable()
		webRoot = http.FileServer(http.Dir(filepath.Dir(appPath) + "/../Resources/chipper/webroot"))
	} else if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		webRoot = http.FileServer(http.Dir(vars.AndroidPath + "/static/webroot"))
	} else {
		webRoot = http.FileServer(http.Dir("./webroot"))
	}
	http.Handle("/", DisableCachingAndSniffing(webRoot))
	fmt.Printf("Starting webserver at port " + vars.WebPort + " (http://localhost:" + vars.WebPort + ")\n")
	srv := &http.Server{
		Addr:              ":" + vars.WebPort,
		Handler:           webguard.Guard(http.DefaultServeMux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if err := srv.ListenAndServe(); err != nil {
		logger.Println("Error binding to " + vars.WebPort + ": " + err.Error())
		if vars.Packaged {
			logger.ErrMsg("FATAL: Wire-pod was unable to bind to port " + vars.WebPort + ". Another process is likely using it. Exiting.")
		}
		os.Exit(1)
	}
}

func GetLatestCommitSha() (string, error) {
	client := &http.Client{}
	req, err := http.NewRequest("GET", "https://api.github.com/repos/bornaradusin/wire-pod/commits", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to get commits: %s", resp.Status)
	}
	type Commit struct {
		Sha string `json:"sha"`
	}
	var commits []Commit
	if err := json.NewDecoder(resp.Body).Decode(&commits); err != nil {
		return "", err
	}
	if len(commits) == 0 {
		return "", fmt.Errorf("no commits found")
	}
	return commits[0].Sha[:7], nil
}

func GetLatestReleaseTag(owner, repo string) (string, error) {
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", owner, repo)

	resp, err := http.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	type Release struct {
		TagName string `json:"tag_name"`
	}
	var release Release
	if err := json.Unmarshal(body, &release); err != nil {
		return "", err
	}

	return release.TagName, nil
}

func certHandler(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.Contains(r.URL.Path, "/session-certs/"):
		split := strings.Split(r.URL.Path, "/")
		if len(split) < 3 {
			http.Error(w, "must request a cert by esn (ex. /session-certs/00e20145)", http.StatusBadRequest)
			return
		}
		esn := split[2]
		if !vars.ValidESN(esn) {
			http.Error(w, "invalid esn", http.StatusBadRequest)
			return
		}
		fileBytes, err := os.ReadFile(path.Join(vars.SessionCertPath, esn))
		if err != nil {
			http.Error(w, "cert does not exist", http.StatusNotFound)
			return
		}
		w.Write(fileBytes)
	}
}

func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "********"
	}
	return "********" + key[len(key)-4:]
}

func unmaskKey(submitted, current string) string {
	if submitted != "" && submitted == maskKey(current) {
		return current
	}
	return submitted
}

func anyEmpty(values ...string) bool {
	for _, v := range values {
		if v == "" {
			return true
		}
	}
	return false
}

func isValidLanguage(language string, validLanguages []string) bool {
	for _, lang := range validLanguages {
		if lang == language {
			return true
		}
	}
	return false
}
