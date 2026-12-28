package initwirepod

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarmrobot"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
)

// startAlarms brings up the pod-hosted alarm system next to the custom intents file. A failure is
// logged and leaves the rest of wire-pod running without alarms.
func startAlarms() {
	if !strings.EqualFold(os.Getenv("WIREPOD_ALARMS"), "true") && os.Getenv("WIREPOD_ALARMS") != "1" {
		return
	}
	dir, err := filepath.Abs(filepath.Dir(vars.CustomIntentsPath))
	if err != nil {
		logger.Println("alarms: not started: " + err.Error())
		return
	}
	alarms.Logf = func(format string, args ...any) { logger.Println(fmt.Sprintf("alarms: "+format, args...)) }
	store, err := alarms.OpenStore(dir)
	if err != nil {
		logger.Println("alarms: not started: " + err.Error())
		return
	}
	if msg := store.LoadError(); msg != "" {
		logger.Println("alarms: WARNING a data file was unreadable and has been kept aside:" + msg)
	}
	tones, err := alarms.NewToneLibrary(dir)
	if err != nil {
		logger.Println("alarms: not started: " + err.Error())
		return
	}
	eng := alarms.NewEngine(store, tones, alarmrobot.New(), nil)
	if err = eng.Start(context.Background()); err != nil {
		logger.Println("alarms: not started: " + err.Error())
		return
	}
	alarms.SetDefault(eng)
	logger.Println("alarms: running; data in " + dir)
}
