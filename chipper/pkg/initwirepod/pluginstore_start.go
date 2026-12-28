package initwirepod

import (
	"fmt"
	"path/filepath"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/pluginstore"
)

// startPluginStore brings up the content-only plugin store next to customIntents.json.
// A failure is logged and leaves the rest of wire-pod running without the store.
func startPluginStore() {
	dir, err := filepath.Abs(filepath.Dir(vars.CustomIntentsPath))
	if err != nil {
		logger.Println("pluginstore: not started: " + err.Error())
		return
	}
	pluginstore.Logf = func(format string, args ...any) {
		logger.Println(fmt.Sprintf("pluginstore: "+format, args...))
	}
	store, err := pluginstore.OpenStore(dir)
	if err != nil {
		logger.Println("pluginstore: not started: " + err.Error())
		return
	}
	if msg := store.LoadError(); msg != "" {
		logger.Println("pluginstore: WARNING " + msg)
	}
	svc := pluginstore.NewService(store, nil)
	pluginstore.SetDefault(svc)
	logger.Println("pluginstore: running; data in " + dir)
}
