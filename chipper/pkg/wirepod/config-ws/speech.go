package webserver

// Voice & AI: which speech engine and language wire-pod uses. Picking one downloads its model if
// needed and switches over without a restart; if the new one doesn't load, the old one stays.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/localization"
	processreqs "github.com/kercre123/wire-pod/chipper/pkg/wirepod/preqs"
	pick "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/pick"
	remote "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/whisper"
	local "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/whisper.cpp"
)

var sttSwitchMu sync.Mutex // one change at a time

type sttInfo struct {
	Provider      string `json:"provider"`
	Language      string `json:"language"`
	WhisperURL    string `json:"whisper_url"`
	WhisperKey    string `json:"whisper_key"`
	CanSwitch     bool   `json:"can_switch"`
	HereAvailable bool   `json:"here_available"`
	HereReady     bool   `json:"here_ready"`
	VoskReady     bool   `json:"vosk_ready"`
}

func handleGetSTTInfo(w http.ResponseWriter) {
	c := vars.Config().STT
	w.Header().Set("Content-Type", "application/json")
	// The Whisper server and key shown are the ones in use, also when they come from the
	// WHISPER_URL / OPENAI_KEY settings.
	json.NewEncoder(w).Encode(sttInfo{
		Provider:      c.Service,
		Language:      c.Language,
		WhisperURL:    remote.ConfiguredURL(),
		WhisperKey:    maskKey(remote.ConfiguredKey()),
		CanSwitch:     processreqs.CanSwitchSpeech(),
		HereAvailable: pick.WhisperHereAvailable(),
		HereReady:     pick.WhisperHereReady(c.Language),
		VoskReady:     vars.IsVoskModelDownloaded(c.Language),
	})
}

type sttRequest struct {
	Engine     string  `json:"engine"`
	Language   string  `json:"language"`
	WhisperURL *string `json:"whisper_url"`
	WhisperKey *string `json:"whisper_key"`
}

func handleSetSTTInfo(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var req sttRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	cur := vars.Config().STT
	if req.Engine == "" {
		req.Engine = cur.Service
	}
	if req.Language == "" {
		req.Language = cur.Language
		if req.Language == "" {
			req.Language = "en-US"
		}
	}
	if !vars.SwitchableSTT(req.Engine) {
		http.Error(w, "The language can be changed only with Vosk or Whisper.", http.StatusBadRequest)
		return
	}
	if req.Engine != cur.Service && !processreqs.CanSwitchSpeech() {
		http.Error(w, "This wire-pod can't switch speech engines.", http.StatusBadRequest)
		return
	}
	if !isValidLanguage(req.Language, localization.ValidVoskModels) {
		http.Error(w, "language not valid", http.StatusBadRequest)
		return
	}
	if req.Engine == pick.WhisperHere && !pick.WhisperHereAvailable() {
		http.Error(w, "Whisper on this computer isn't available here: it isn't part of this wire-pod build, or the processor is too old for it.", http.StatusBadRequest)
		return
	}
	newURL, newKey := cur.WhisperURL, cur.WhisperKey
	if req.WhisperURL != nil {
		newURL = strings.TrimSpace(*req.WhisperURL)
		if newURL != "" {
			if u, err := url.Parse(newURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				http.Error(w, "The server address must start with http:// or https://", http.StatusBadRequest)
				return
			}
		}
	}
	if req.WhisperKey != nil {
		// the page shows the key in use masked, which can be one from the OPENAI_KEY setting
		newKey = unmaskKey(strings.TrimSpace(*req.WhisperKey), remote.ConfiguredKey())
	}
	// What came from the WHISPER_URL / OPENAI_KEY settings stays there and isn't copied into the config,
	// so changing the setting later still works.
	if cur.WhisperURL == "" && newURL == os.Getenv("WHISPER_URL") {
		newURL = ""
	}
	if cur.WhisperKey == "" && newKey == os.Getenv("OPENAI_KEY") {
		newKey = ""
	}
	if !sttSwitchMu.TryLock() {
		http.Error(w, "A change is already being made. Wait a moment.", http.StatusConflict)
		return
	}
	needVosk := req.Engine == pick.Vosk && !vars.IsVoskModelDownloaded(req.Language)
	needWhisper := req.Engine == pick.WhisperHere && !local.Ready(req.Language)
	if !needVosk && !needWhisper {
		defer sttSwitchMu.Unlock()
		if err := applySTT(req.Engine, req.Language, newURL, newKey); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, "Saved successfully. "+engineLabel(req.Engine)+" is in use.")
		return
	}
	if !localization.BeginDownload() {
		sttSwitchMu.Unlock()
		http.Error(w, "A model is already downloading. Wait a moment.", http.StatusConflict)
		return
	}
	localization.SetDownloadStatus("Starting the download…")
	go func() {
		defer sttSwitchMu.Unlock()
		defer localization.EndDownload()
		var err error
		if needVosk {
			err = localization.FetchVoskModel(req.Language)
		} else {
			err = local.Download(context.Background(), req.Language, func(pct int) {
				localization.SetDownloadStatus(fmt.Sprintf("Downloading the Whisper model: %d%%", pct))
			})
		}
		if err == nil {
			localization.SetDownloadStatus("Loading " + engineLabel(req.Engine) + "…")
			err = applySTT(req.Engine, req.Language, newURL, newKey)
		}
		if err != nil {
			logger.Println("Speech engine change failed: " + err.Error())
			localization.SetDownloadStatus("error: " + err.Error())
			return
		}
		localization.SetDownloadStatus("success: " + engineLabel(req.Engine) + " is in use.")
	}()
	fmt.Fprint(w, "downloading the model...")
}

// applySTT saves the pick and loads it; if it doesn't load, the old settings come back
func applySTT(engine, language, whisperURL, whisperKey string) error {
	old := vars.Config().STT
	vars.UpdateConfig(func(c *vars.APIConfig) {
		c.STT.Service = engine
		c.STT.Language = language
		c.STT.WhisperURL = whisperURL
		c.STT.WhisperKey = whisperKey
		c.PastInitialSetup = true
	})
	if _, err := processreqs.ReloadSpeech(); err != nil {
		vars.UpdateConfig(func(c *vars.APIConfig) { c.STT = old })
		if _, err2 := processreqs.ReloadSpeech(); err2 != nil {
			logger.Println("The old speech engine didn't load again either: " + err2.Error())
		}
		return fmt.Errorf("%s didn't load (%v), so nothing changed", engineLabel(engine), err)
	}
	vars.WriteConfigToDisk()
	logger.Println("Speech engine: " + engine + ", language " + language)
	return nil
}

func engineLabel(engine string) string {
	switch engine {
	case pick.WhisperHere:
		return "Whisper on this computer"
	case pick.WhisperOwn:
		return "Your Whisper server"
	}
	return "Vosk"
}
