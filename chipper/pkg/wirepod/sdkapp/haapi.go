package sdkapp

// Home Assistant API (/api-ha/). Every request needs the access key (see webguard/accesskey.go).
//
//   GET  /api-ha/info                  this wire-pod: id, name, version
//   GET  /api-ha/robots                robots wire-pod knows, with their software version
//   GET  /api-ha/state                 sensor state of every robot
//   POST /api-ha/message   {serial, text}
//   POST /api-ha/announce  {serial, text, urgent}
//   GET  /api-ha/settings?serial=      back button, back lights, habitat, bedtime, test features, scan lines,
//                                      face overlay, WallyOS version and the newest release (update), volume and
//                                      eye colour (basics), and the commands he takes
//   POST /api-ha/settings  {serial, back_button?, back_button_action?, light_pack?, custom_lights?, habitat?,
//                           sleep_times?: {bedtime, wakeup}, test_features?, scanlines?, face_overlay?,
//                           face_overlay_opacity?, volume?, eye_color?}
//   POST /api-ha/update    {serial, action: "update" | "check"}   start the update on the robot (he restarts by himself), or read the
//                                      newest release again; answers with the update part of the settings
//   POST /api-ha/power     {serial, action: "restart" | "power_off"}   restart or power off the robot
//                                      (WallyOS 1.3.6 or later, the settings' power.available)
//   POST /api-ha/actions   {actions: [{entity_id, name}]}   scripts, scenes and switches HA offers
//   POST /api-ha/command   {serial, command}   one of the settings' commands: explore, dance, fetch_cube, go_home,
//                                      sleep, listen (the robot page's buttons)
//   GET  /api-ha/camera?serial=        one picture from his camera (JPEG)
//   GET  /api-ha/stats?serial=         lifetime statistics (he is asked at most every 30 minutes)
//   GET  /api-ha/events                live events (server-sent events)

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

const haMaxText = 500

func haInstanceID() string { return webguard.InstanceID() }

func haJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func haErr(w http.ResponseWriter, code int, msg string) {
	haJSON(w, code, map[string]string{"error": msg})
}

func haVersion() string {
	if vars.Version != "" {
		return vars.Version
	}
	return vars.CommitSHA
}

type haRobot struct {
	Serial  string `json:"serial"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Online  bool   `json:"online"`
	WallyOS bool   `json:"wallyos"` // has the WallyOS extras (reports its settings)
	// software version to show ("WallyOS 1.3.4", or the robot's OS version), and the
	// robot's internal OS build; empty until known
	Version   string `json:"version"`
	OSVersion string `json:"os_version"`
}

func haRobots() []haRobot {
	out := []haRobot{}
	for _, b := range vars.GetBotInfo().Robots {
		esn := strings.ToLower(b.Esn)
		name := b.Name
		if name == "" {
			name = vars.RobotNameForESN(b.Esn)
		}
		shown, internal := robotVersion(esn)
		out = append(out, haRobot{
			Serial:    esn,
			Name:      name,
			IP:        b.IPAddress,
			Online:    haOnline(esn),
			WallyOS:   isWallyOS(esn),
			Version:   shown,
			OSVersion: internal,
		})
	}
	return out
}

func haKnownRobot(serial string) (string, bool) {
	esn := strings.ToLower(strings.TrimSpace(serial))
	for _, b := range vars.GetBotInfo().Robots {
		if strings.EqualFold(b.Esn, esn) {
			return esn, true
		}
	}
	return esn, false
}

func haOnline(esn string) bool {
	haStateMu.Lock()
	defer haStateMu.Unlock()
	if s, ok := haStates[esn]; ok {
		return s.online(esn)
	}
	return vars.BotIsActive(esn)
}

// isWallyOS: the robot has reported its WallyOS settings to this wire-pod
func isWallyOS(esn string) bool {
	wallyReportMu.Lock()
	defer wallyReportMu.Unlock()
	loadWallyReports()
	_, ok := wallyReports[strings.ToLower(esn)]
	return ok
}

// ---- actions Home Assistant offers for the back button ----

type haAction struct {
	EntityID string `json:"entity_id"`
	Name     string `json:"name"`
}

var (
	haActionsMu sync.Mutex
	haActions   []haAction
)

func haActionList() []haAction {
	haActionsMu.Lock()
	defer haActionsMu.Unlock()
	return append([]haAction(nil), haActions...)
}

func haActionKnown(entityID string) bool {
	for _, a := range haActionList() {
		if a.EntityID == entityID {
			return true
		}
	}
	return false
}

func validActionID(id string) bool {
	d, rest, ok := strings.Cut(id, ".")
	if !ok || rest == "" || len(id) > 255 {
		return false
	}
	if d != "script" && d != "scene" && d != "switch" {
		return false
	}
	for _, c := range rest {
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// ---- messages ----

// haSayText: plain spoken text for robots without WallyOS. Takes behaviour control for as long as it talks.
func haSayText(esn, text string, urgent bool) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	prio := vectorpb.ControlRequest_DEFAULT
	if urgent {
		prio = vectorpb.ControlRequest_OVERRIDE_BEHAVIORS
	}
	ctx, cancel := context.WithTimeout(robot.Ctx, 60*time.Second)
	defer cancel()
	stream, err := robot.Vector.Conn.BehaviorControl(ctx)
	if err != nil {
		return err
	}
	if err := stream.Send(&vectorpb.BehaviorControlRequest{
		RequestType: &vectorpb.BehaviorControlRequest_ControlRequest{ControlRequest: &vectorpb.ControlRequest{Priority: prio}},
	}); err != nil {
		return err
	}
	granted := make(chan error, 1)
	go func() {
		for {
			resp, err := stream.Recv()
			if err != nil {
				granted <- err
				return
			}
			if resp.GetControlGrantedResponse() != nil {
				granted <- nil
				return
			}
		}
	}()
	select {
	case err := <-granted:
		if err != nil {
			return err
		}
	case <-time.After(20 * time.Second):
		return errors.New("the robot is busy")
	}
	_, err = robot.Vector.Conn.SayText(ctx, &vectorpb.SayTextRequest{Text: text, UseVectorVoice: true, DurationScalar: 1})
	stream.Send(&vectorpb.BehaviorControlRequest{
		RequestType: &vectorpb.BehaviorControlRequest_ControlRelease{ControlRelease: &vectorpb.ControlRelease{}},
	})
	return err
}

func haTextOK(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > haMaxText {
		return "", false
	}
	return text, true
}

func haSendHandler(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost || !webguard.RequireJSON(w, r) {
		if r.Method != http.MethodPost {
			haErr(w, http.StatusMethodNotAllowed, "use POST")
		}
		return
	}
	var body struct {
		Serial string `json:"serial"`
		Text   string `json:"text"`
		Urgent bool   `json:"urgent"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
		haErr(w, http.StatusBadRequest, "bad request")
		return
	}
	esn, ok := haKnownRobot(body.Serial)
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	text, ok := haTextOK(body.Text)
	if !ok {
		haErr(w, http.StatusBadRequest, "text must be 1 to 500 characters")
		return
	}
	res, err := haDeliver(esn, kind, text, body.Urgent)
	if err != nil {
		logger.Println("Home Assistant " + kind + " to " + esn + " failed: " + err.Error())
		haErr(w, http.StatusBadGateway, err.Error())
		return
	}
	haJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// ---- restart and power off ----

var haPowerIntents = map[string]string{
	"restart":   "intent_wally_restart",
	"power_off": "intent_wally_power_off",
}

// sendWallyIntent sends an app intent without a parameter (the robot page's restart and power off do the same)
func sendWallyIntent(esn, intent string) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	_, err = robot.Vector.Conn.AppIntent(robot.Ctx, &vectorpb.AppIntentRequest{Intent: intent})
	return err
}

func haPowerHandlerFor(w http.ResponseWriter, r *http.Request, known func(string) (string, bool), send func(esn, intent string) error) {
	if r.Method != http.MethodPost {
		haErr(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	var body struct {
		Serial string `json:"serial"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		haErr(w, http.StatusBadRequest, "bad request")
		return
	}
	esn, ok := known(body.Serial)
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	intent, ok := haPowerIntents[body.Action]
	if !ok {
		haErr(w, http.StatusBadRequest, "unknown action")
		return
	}
	if !hasFeature(wallyReport(esn), "power") {
		haErr(w, http.StatusBadRequest, "this robot can't be restarted or powered off from here (needs WallyOS 1.3.6 or later)")
		return
	}
	if err := send(esn, intent); err != nil {
		logger.Println("Home Assistant " + body.Action + " for " + esn + " failed: " + err.Error())
		haErr(w, http.StatusBadGateway, "couldn't reach the robot: "+err.Error())
		return
	}
	logger.Println("Home Assistant: " + body.Action + " for " + esn)
	haJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- handler ----

func haHandler(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/api-ha/") {
	case "info":
		haJSON(w, http.StatusOK, map[string]any{
			"id":      haInstanceID(),
			"name":    "wire-pod",
			"version": haVersion(),
			"api":     1,
		})
	case "robots":
		haJSON(w, http.StatusOK, map[string]any{"robots": haRobots()})
	case "state":
		haJSON(w, http.StatusOK, map[string]any{"robots": haGetStates()})
	case "message":
		haSendHandler(w, r, "message")
	case "announce":
		haSendHandler(w, r, "announce")
	case "settings":
		haSettingsHandler(w, r)
	case "update":
		wallyUpdateHandlerFor(w, r, haKnownRobot)
	case "power":
		haPowerHandlerFor(w, r, haKnownRobot, sendWallyIntent)
	case "command":
		haCommandHandlerFor(w, r, haKnownRobot, haSendCommand)
	case "camera":
		haCameraHandlerFor(w, r, haKnownRobot, haCameraPicture)
	case "stats":
		haStatsHandler(w, r)
	case "actions":
		if r.Method != http.MethodPost {
			haJSON(w, http.StatusOK, map[string]any{"actions": haActionList()})
			return
		}
		if !webguard.RequireJSON(w, r) {
			return
		}
		var body struct {
			Actions []haAction `json:"actions"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
			haErr(w, http.StatusBadRequest, "bad request")
			return
		}
		kept := []haAction{}
		for _, a := range body.Actions {
			if validActionID(a.EntityID) && len(kept) < 2000 {
				name := strings.TrimSpace(a.Name)
				if name == "" || utf8.RuneCountInString(name) > 100 || !utf8.ValidString(name) {
					name = a.EntityID
				}
				kept = append(kept, haAction{a.EntityID, name})
			}
		}
		haActionsMu.Lock()
		haActions = kept
		haActionsMu.Unlock()
		haJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(kept)})
	case "events":
		haEventsHandler(w, r)
	default:
		haErr(w, http.StatusNotFound, "not found")
	}
}

// HAStatus for the settings page: is Home Assistant connected, how many actions it offers
func haStatusHandler(w http.ResponseWriter) {
	haJSON(w, http.StatusOK, map[string]any{
		"connected": haSubscriberCount() > 0,
		"recent":    haConnected(),
		"actions":   haActionList(),
	})
}
