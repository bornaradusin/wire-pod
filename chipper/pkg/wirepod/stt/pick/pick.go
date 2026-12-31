// Package wirepod_pick runs whichever speech engine is picked in Voice & AI: Vosk, Whisper on this
// computer or the user's own Whisper server. Switching frees the old engine; no restart, no reinstall.
package wirepod_pick

import (
	"fmt"
	"sync"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
	vosk "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/vosk"
	remote "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/whisper"
	local "github.com/kercre123/wire-pod/chipper/pkg/wirepod/stt/whisper.cpp"
)

const (
	Vosk        = "vosk"
	WhisperHere = "whisper.cpp"
	WhisperOwn  = "whisper"
)

// Name tells wire-pod to use the saved pick (see processreqs.New)
var Name = "pick"

var (
	mu      sync.RWMutex // STT holds it for reading, so an engine isn't freed mid-sentence
	current string
)

// Engine: the picked engine, Vosk if none
func Engine() string {
	if s := vars.Config().STT.Service; vars.SwitchableSTT(s) {
		return s
	}
	return Vosk
}

// Current: the engine loaded now ("" before the first one loads)
func Current() string {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// WhisperHereAvailable: this build has Whisper on this computer in it
func WhisperHereAvailable() bool { return local.Available() }

// WhisperHereReady: its model for the language is downloaded
func WhisperHereReady(language string) bool { return local.Ready(language) }

// Init loads the picked engine for the picked language, freeing another engine first
func Init() error {
	e := Engine()
	if e == WhisperHere && !local.Available() {
		return fmt.Errorf("Whisper on this computer isn't part of this build, or this computer's processor is too old for it")
	}
	mu.Lock()
	defer mu.Unlock()
	if current != "" && current != e {
		logger.Println("Speech engine: switching from " + current + " to " + e)
		closeEngine(current)
		vosk.ReleaseMemory()
	}
	var err error
	switch e {
	case WhisperHere:
		err = local.Init()
	case WhisperOwn:
		err = remote.Init()
	default:
		err = vosk.Init()
	}
	if err != nil {
		current = ""
		return err
	}
	current = e
	return nil
}

func closeEngine(e string) {
	switch e {
	case Vosk:
		vosk.Close()
	case WhisperHere:
		local.Close()
	}
}

// STT hands the sentence to the engine loaded now
func STT(req sr.SpeechRequest) (string, error) {
	mu.RLock()
	defer mu.RUnlock()
	switch current {
	case Vosk:
		return vosk.STT(req)
	case WhisperHere:
		return local.STT(req)
	case WhisperOwn:
		return remote.STT(req)
	}
	return "", fmt.Errorf("no speech engine is loaded; pick one in Voice & AI")
}
