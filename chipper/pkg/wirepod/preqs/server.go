package processreqs

import (
	"fmt"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
	ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

// Server stores the config
type Server struct{}

var VoiceProcessor = ""

type JsonIntent struct {
	Name              string   `json:"name"`
	Keyphrases        []string `json:"keyphrases"`
	RequireExactMatch bool     `json:"requiresexact"`
}

var sttLanguage string = "en-US"

// speech-to-text
var sttHandler func(sr.SpeechRequest) (string, error)

// speech-to-intent (rhino)
var stiHandler func(sr.SpeechRequest) (string, map[string]string, error)

var isSti bool = false

func ReloadVosk() {
	if _, err := ReloadSpeech(); err != nil {
		logger.Println("Speech engine didn't load: " + err.Error())
	}
}

// canSwitch: this wire-pod has the engine picker (not a single-engine build such as Houndify)
var canSwitch bool

// CanSwitchSpeech: the speech engine can be changed in Voice & AI
func CanSwitchSpeech() bool { return canSwitch }

// ReloadSpeech loads the speech engine and language saved in the settings again
func ReloadSpeech() (string, error) {
	s := vars.Config().STT.Service
	if !canSwitch || !vars.SwitchableSTT(s) {
		return VoiceProcessor, nil
	}
	err := vars.SttInitFunc()
	vars.IntentList, _ = vars.LoadIntents()
	if err == nil {
		VoiceProcessor = s
	}
	return VoiceProcessor, err
}

// New returns a new server
func New(InitFunc func() error, SttHandler interface{}, voiceProcessor string) (*Server, error) {

	// "pick": the engine saved in the settings (Vosk, Whisper on this computer or the user's own Whisper server)
	if voiceProcessor == "pick" {
		canSwitch = true
		voiceProcessor = vars.Config().STT.Service
		if !vars.SwitchableSTT(voiceProcessor) {
			voiceProcessor = "vosk"
			vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Service = "vosk" })
		}
	}
	// Decide the TTS language
	if voiceProcessor != "vosk" && voiceProcessor != "whisper.cpp" && voiceProcessor != "whisper" {
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.STT.Language = "en-US"
		})
	}
	sttLanguage = vars.Config().STT.Language
	vars.IntentList, _ = vars.LoadIntents()
	logger.Println("Initiating " + voiceProcessor + " voice processor with language " + sttLanguage)
	vars.SttInitFunc = InitFunc
	err := InitFunc()
	if err != nil && canSwitch && voiceProcessor != "vosk" {
		// e.g. the Whisper model was deleted: carry on with Vosk rather than not starting
		logger.Println("The " + voiceProcessor + " speech engine didn't load (" + err.Error() + "), using Vosk")
		voiceProcessor = "vosk"
		vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Service = "vosk" })
		vars.WriteConfigToDisk()
		err = InitFunc()
	}
	if err != nil {
		return nil, err
	}

	// SttHandler can either be `func(sr.SpeechRequest) (string, error)` or `func (sr.SpeechRequest) (string, map[string]string, error)`
	// second one exists to accomodate Rhino

	// check function type
	if str, is := SttHandler.(func(sr.SpeechRequest) (string, error)); is {
		sttHandler = str
	} else if str, is := SttHandler.(func(sr.SpeechRequest) (string, map[string]string, error)); is {
		stiHandler = str
		isSti = true
	} else {
		return nil, fmt.Errorf("stthandler not of correct type")
	}

	// Initiating the chosen voice processor and load intents from json
	VoiceProcessor = voiceProcessor

	// Load plugins
	ttr.LoadPlugins()

	return &Server{}, err
}
