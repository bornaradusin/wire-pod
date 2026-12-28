package webserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

func handleGetTestFeatures(w http.ResponseWriter) {
	t := vars.Config().Tests
	t.Tasks.Token, t.Voice.Token = maskKey(t.Tasks.Token), maskKey(t.Voice.Token)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(t)
}

func handleSetTestFeatures(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	old := vars.Config().Tests
	t := old
	t.Tasks.Targets = nil // decoding into the old map would change the live settings and keep removed robots
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&t); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if t.Tasks.Targets == nil {
		t.Tasks.Targets = old.Tasks.Targets
	}
	t.Tasks.Token = unmaskKey(t.Tasks.Token, old.Tasks.Token)
	t.Voice.Token = unmaskKey(t.Voice.Token, old.Voice.Token)
	if err := ttr.CheckTestFeatures(t); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests = t })
	vars.WriteConfigToDisk()
	fmt.Fprint(w, "Changes successfully applied.")
}
