package webserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

// handleEndPause: how long a pause ends a question (seconds, 0.2-1.5), for every robot on this wire-pod.
// GET answers the number; POST takes {"value": 0.6}.
func handleEndPause(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		p := vars.Config().Wally.EndPause
		if p == 0 {
			p = 0.6
		}
		fmt.Fprintf(w, "%.1f", p)
		return
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	var body struct {
		Value float64 `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil || body.Value < 0.2 || body.Value > 1.5 {
		http.Error(w, "the pause goes from 0.2 to 1.5 seconds", http.StatusBadRequest)
		return
	}
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Wally.EndPause = body.Value })
	vars.WriteConfigToDisk()
	fmt.Fprint(w, "success")
}
