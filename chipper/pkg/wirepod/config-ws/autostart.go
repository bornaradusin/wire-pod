package webserver

import (
	"encoding/json"
	"net/http"

	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/autostart"
)

// Settings page: start wire-pod when the computer starts
func handleGetAutostart(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(autostart.Get())
}

func handleSetAutostart(w http.ResponseWriter, r *http.Request) {
	if !webguard.RequireJSON(w, r) {
		return
	}
	var req struct {
		On bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := autostart.Set(req.On); err != nil {
		w.Write([]byte("error: " + err.Error()))
		return
	}
	w.Write([]byte("success"))
}
