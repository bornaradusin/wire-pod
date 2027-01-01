package sdkapp

// The rest of what Home Assistant offers for a robot: the robot page's buttons, a camera picture, volume, eye
// colour and lifetime statistics. None of it needs WallyOS.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

// ---- commands ----

// the robot page's buttons, with the same intents; "listen" goes through makeHimListen ("Hey Wally")
var haCommandIntents = map[string]string{
	"explore":    "explore_start",
	"dance":      "intent_imperative_dance",
	"fetch_cube": "intent_imperative_fetchcube",
	"go_home":    "intent_system_charger",
	"sleep":      "intent_system_sleep",
	"listen":     "",
}

func haCommandList() []string {
	out := make([]string, 0, len(haCommandIntents))
	for c := range haCommandIntents {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

func haSendCommand(ctx context.Context, esn, command string) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	if command == "listen" {
		return makeHimListen(robot, true)
	}
	ctx, cancel := sdkRequestContext(ctx, robot.Ctx, sdkIntentTimeout)
	defer cancel()
	resp, err := robot.Vector.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{Intent: haCommandIntents[command]})
	if err != nil {
		return err
	}
	if resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		return errors.New("the robot didn't accept it")
	}
	return nil
}

func haCommandHandlerFor(w http.ResponseWriter, r *http.Request, known func(string) (string, bool), send func(ctx context.Context, esn, command string) error) {
	if r.Method != http.MethodPost {
		haErr(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	var body struct {
		Serial  string `json:"serial"`
		Command string `json:"command"`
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
	if _, ok := haCommandIntents[body.Command]; !ok {
		haErr(w, http.StatusBadRequest, "unknown command")
		return
	}
	if err := send(r.Context(), esn, body.Command); err != nil {
		logger.Println("Home Assistant " + body.Command + " for " + esn + " failed: " + err.Error())
		haErr(w, http.StatusBadGateway, err.Error())
		return
	}
	logger.Println("Home Assistant: " + body.Command + " for " + esn)
	haJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- camera ----

const haCameraTimeout = 12 * time.Second

// haCameraPicture: one JPEG from the same feed the robot page shows. His camera is on only while someone looks.
func haCameraPicture(ctx context.Context, esn string) ([]byte, error) {
	robot, err := getRobot(esn)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, haCameraTimeout)
	defer cancel()
	frames, unsubscribe, err := robot.subscribeCam(ctx)
	if err != nil {
		return nil, err
	}
	defer unsubscribe()
	select {
	case frame, ok := <-frames:
		if !ok {
			return nil, errors.New("camera did not provide a frame")
		}
		return frame, nil
	case <-ctx.Done():
		return nil, errors.New("camera did not provide a frame in time")
	}
}

func haCameraHandlerFor(w http.ResponseWriter, r *http.Request, known func(string) (string, bool), picture func(ctx context.Context, esn string) ([]byte, error)) {
	if r.Method != http.MethodGet {
		haErr(w, http.StatusMethodNotAllowed, "use GET")
		return
	}
	esn, ok := known(r.FormValue("serial"))
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	img, err := picture(r.Context(), esn)
	if err != nil {
		haErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.Write(img)
}

// ---- volume and eye colour ----

// eye colours in the order of the SDK's settings.proto
var eyeColorNames = []string{"teal", "orange", "yellow", "lime", "sapphire", "purple", "green"}

const eyeColorCustom = "custom"

type basicSettings struct {
	Available bool     `json:"available"` // wire-pod has the robot's settings
	Volume    int      `json:"volume"`    // 0 (mute) to 5
	EyeColor  string   `json:"eye_color"` // an entry of eye_colors, or "custom"
	EyeColors []string `json:"eye_colors"`
}

// robotBasics reads the settings the robot last sent to wire-pod (he isn't asked)
func robotBasics(esn string) basicSettings {
	out := basicSettings{EyeColors: eyeColorNames}
	doc, ok := vars.GetJdoc("vic:"+strings.ToLower(esn), "vic.RobotSettings")
	if !ok {
		return out
	}
	var s struct {
		Volume *int `json:"master_volume"`
		Eye    *int `json:"eye_color"`
		Custom struct {
			Enabled bool `json:"enabled"`
		} `json:"custom_eye_color"`
	}
	if json.Unmarshal([]byte(doc.JsonDoc), &s) != nil || s.Volume == nil || s.Eye == nil {
		return out
	}
	out.Available, out.Volume = true, *s.Volume
	switch {
	case s.Custom.Enabled:
		out.EyeColor = eyeColorCustom
	case *s.Eye >= 0 && *s.Eye < len(eyeColorNames):
		out.EyeColor = eyeColorNames[*s.Eye]
	}
	return out
}

// basicChange turns a change from Home Assistant into the robot's own settings (nil: nothing to change)
func basicChange(ch settingsChange, quiet bool) (map[string]any, error) {
	out := map[string]any{}
	if ch.Volume != nil {
		if *ch.Volume < 0 || *ch.Volume > 5 {
			return nil, errors.New("the volume is 0 to 5")
		}
		if quiet {
			return nil, errors.New("he is in Quiet mode, switch it off first")
		}
		out["master_volume"] = *ch.Volume
	}
	if ch.EyeColor != nil {
		i := slices.Index(eyeColorNames, *ch.EyeColor)
		if i < 0 {
			return nil, errors.New("unknown eye colour")
		}
		out["custom_eye_color"] = map[string]any{"enabled": false}
		out["eye_color"] = i
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func applyBasics(esn string, change map[string]any) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	if err := updateSettings(robot, change); err != nil {
		return err
	}
	// read them back, so Home Assistant shows what he really has
	ctx, cancel := context.WithTimeout(robot.Ctx, sdkJdocTimeout)
	defer cancel()
	doc, err := pullSDKJdoc(ctx, robot.Vector.Conn, vectorpb.JdocType_ROBOT_SETTINGS)
	if err != nil || strings.Contains(doc.GetJsonDoc(), "BStat.ReactedToTriggerWord") {
		return nil // changed; he sends the settings himself a little later
	}
	storeSDKSettings(robot.ESN, doc)
	return nil
}

// ---- lifetime statistics ----

// haStatsEvery: how often a robot is asked for his statistics at most, however often Home Assistant asks
const haStatsEvery = 30 * time.Minute

type haStats struct {
	TimeOnS   *float64 `json:"time_on_s"`  // switched on, all together
	PettedS   *float64 `json:"petted_s"`   // petted, all together
	DistanceM *float64 `json:"distance_m"` // driven
	WakeWords *float64 `json:"wake_words"` // times he reacted to his wake word
}

func parseStats(doc string) (haStats, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(doc), &raw); err != nil {
		return haStats{}, err
	}
	num := func(key string, scale float64) *float64 {
		v, ok := raw[key].(float64)
		if !ok {
			return nil
		}
		return ptr(v / scale)
	}
	return haStats{
		TimeOnS:   num("Alive.seconds", 1),
		PettedS:   num("Pet.ms", 1000),
		DistanceM: num("Odom.Body", 100000*1000), // mm, as fixed point with 100000
		WakeWords: num("BStat.ReactedToTriggerWord", 1),
	}, nil
}

func pullStats(esn string) (haStats, error) {
	robot, err := getRobot(esn)
	if err != nil {
		return haStats{}, err
	}
	ctx, cancel := context.WithTimeout(robot.Ctx, sdkJdocTimeout)
	defer cancel()
	doc, err := pullSDKJdoc(ctx, robot.Vector.Conn, vectorpb.JdocType_ROBOT_LIFETIME_STATS)
	if err != nil {
		return haStats{}, err
	}
	s, err := parseStats(doc.GetJsonDoc())
	if err == nil && s.TimeOnS == nil && s.PettedS == nil && s.DistanceM == nil && s.WakeWords == nil {
		// not his statistics (the robot sometimes answers with another doc); keep the last good ones
		return haStats{}, errors.New("no statistics in his answer")
	}
	return s, err
}

// statsCache keeps each robot's last statistics; they stay readable while he is off
type statsCache struct {
	mu    sync.Mutex
	stats map[string]haStats
	asked map[string]time.Time
}

var haStatsCache = &statsCache{}

func (c *statsCache) get(esn string, online bool, now time.Time, pull func(string) (haStats, error)) (haStats, bool) {
	c.mu.Lock()
	if c.stats == nil {
		c.stats, c.asked = map[string]haStats{}, map[string]time.Time{}
	}
	last, asked := c.asked[esn]
	due := online && (!asked || now.Sub(last) >= haStatsEvery)
	if due {
		c.asked[esn] = now
	}
	c.mu.Unlock()
	// the robot is asked without the lock, so one slow robot doesn't hold up the others
	if due {
		s, err := pull(esn)
		c.mu.Lock()
		if err == nil {
			c.stats[esn] = s
		} else {
			// try again in a minute, not after the full wait
			c.asked[esn] = now.Add(time.Minute - haStatsEvery)
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.stats[esn]
	return s, ok
}

func haStatsHandler(w http.ResponseWriter, r *http.Request) {
	esn, ok := haKnownRobot(r.FormValue("serial"))
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	s, _ := haStatsCache.get(esn, haOnline(esn), time.Now(), pullStats)
	haJSON(w, http.StatusOK, s)
}
