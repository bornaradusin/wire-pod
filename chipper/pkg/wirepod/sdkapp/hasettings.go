package sdkapp

// Back-button option and back-light packs for WallyOS robots (WallyOS 1.3.4 or later, see
// docs/wirepod-interface.md in the WallyOS repo). Set with the app intent intent_wally_setting
// (param "key=value", at most 255 bytes); the robot reports them back in wally_report.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

const maxIntentParam = 255

type lightPack struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Credit string `json:"credit"`
}

var lightPacks = []lightPack{
	{"wallyos", "WallyOS", "WallyOS, on Viccyware patterns"},
	{"anki", "Anki (original)", "Anki Vector original lights"},
	{"wireos", "WireOS", "os-vector/wire-os-victor (kercre123, Switch-modder)"},
	{"viccyware", "Viccyware", "The Viccyware Group"},
	{"purplos", "purplOS", "purpl-org/purplOS (froggitti)"},
	{"redos", "redOS", "purpl-org/redOS (froggitti)"},
	{"rainbos", "RainbOS", "gamingtimevr/new-victor, RainbOS branch"},
	{"claudos", "ClaudOS", "Claudix29/claud-os-victor"},
	{"custom", "Custom", "Your colour and pattern per state"},
}

const lightCredits = "Light packs from Anki, WireOS (kercre123, Switch-modder), Viccyware (The Viccyware Group), " +
	"purplOS and redOS (froggitti), RainbOS (gamingtimevr) and ClaudOS (claudix29). GPL-3.0 except the Anki originals."

type lightPattern struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Credit string `json:"credit"`
	Swap   bool   `json:"swap,omitempty"` // colour-swap pattern: color2 is the second colour
}

var lightPatterns = []lightPattern{
	{"p001", "Off", "Anki", false}, {"p002", "Steady", "Anki", false}, {"p003", "Shimmer", "Anki", false},
	{"p004", "Fill up", "Anki", false}, {"p005", "Top light pulse", "Anki", false}, {"p006", "Slow blink", "Anki", false},
	{"p007", "Beat flash", "Anki", false}, {"p008", "Ripple", "Anki", false}, {"p009", "Steady, no fade", "Anki", false},
	{"p010", "Dim with a flash", "Anki", false}, {"p011", "Middle flicker", "WireOS", false},
	{"p012", "Slow alternate", "WireOS", false}, {"p013", "Rare wink", "WireOS", false},
	{"p014", "Outer sweep", "Viccyware", false}, {"p015", "Soft alternate", "Viccyware", false},
	{"p016", "Chase", "Viccyware", false}, {"p017", "Slow sweep", "Viccyware", false},
	{"p018", "Fast sweep", "Viccyware", false}, {"p019", "Soft steady", "Viccyware", false},
	{"p020", "Gentle wave", "Viccyware", false}, {"p021", "Slow pulse", "Viccyware", false},
	{"p022", "Soft middle flicker", "purplOS", false}, {"p023", "Reverse chase", "purplOS", false},
	{"p024", "Ends blink", "purplOS", false}, {"p025", "Quick chase", "purplOS", false},
	{"p026", "Long sweep", "redOS", false}, {"p027", "Snappy sweep", "redOS", false},
	{"p028", "Gentle sweep", "redOS", false}, {"p029", "Breathe", "redOS", false},
	{"p030", "Colour wave", "RainbOS", true}, {"p031", "Strong middle flicker", "RainbOS", false},
	{"p032", "Fill up, dimmed", "RainbOS", false}, {"p033", "Colour chase", "RainbOS", true},
	{"p034", "Very slow breathe", "RainbOS", false}, {"p035", "Fade pulse", "RainbOS", false},
	{"p036", "Half pulse", "RainbOS", false}, {"p037", "Slow bounce", "ClaudOS", false},
	{"p038", "Seesaw", "ClaudOS", false}, {"p039", "Slow alternate glow", "ClaudOS", false},
	{"p040", "Running lights", "WallyOS", false}, {"p041", "Colour flicker", "WallyOS", true},
	{"p042", "Sleepy pulse", "WallyOS", false},
}

type lightState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var lightStates = []lightState{
	{"off", "Idle"}, {"streaming", "Listening"}, {"workingOnIt", "Thinking"}, {"charging", "Charging"},
	{"badCharger", "Low battery"}, {"muted", "Microphones muted"}, {"offline", "No connection"},
	{"petting", "Being petted"}, {"sleeping", "Asleep"}, {"danceToTheBeat", "Dancing to music"},
	{"meetVictor", "Learning a face"},
}

var buttonOptions = []string{"listen", "home_assistant", "mute", "time_weather"}

type customLight struct {
	Color   string `json:"color"`
	Pattern string `json:"pattern"`
	Color2  string `json:"color2,omitempty"`
}

var hexColour = regexp.MustCompile(`^#?[0-9A-Fa-f]{6}$`)

func validPattern(id string) bool {
	return slices.ContainsFunc(lightPatterns, func(p lightPattern) bool { return p.ID == id })
}

func validLightState(id string) bool {
	return slices.ContainsFunc(lightStates, func(s lightState) bool { return s.ID == id })
}

// parseLightCustom checks custom light states; colours come back as upper-case RRGGBB
func parseLightCustom(s string) (map[string]customLight, error) {
	in := map[string]customLight{}
	if err := json.Unmarshal([]byte(s), &in); err != nil {
		return nil, errors.New("custom lights must be a JSON object")
	}
	out := map[string]customLight{}
	for state, c := range in {
		if !validLightState(state) {
			return nil, errors.New("unknown light state " + state)
		}
		if !hexColour.MatchString(c.Color) || !validPattern(c.Pattern) || (c.Color2 != "" && !hexColour.MatchString(c.Color2)) {
			return nil, errors.New("bad colour or pattern for " + state)
		}
		c.Color = strings.ToUpper(strings.TrimPrefix(c.Color, "#"))
		c.Color2 = strings.ToUpper(strings.TrimPrefix(c.Color2, "#"))
		out[state] = c
	}
	return out, nil
}

// ---- the Home Assistant action per robot (kept by wire-pod) ----

const haSettingsFile = "./ha-settings.json"

type haRobotSettings struct {
	ButtonAction string `json:"button_action"`
}

var (
	haSetMu sync.Mutex
	haSet   map[string]haRobotSettings
)

func loadHASettingsLocked() {
	if haSet != nil {
		return
	}
	haSet = map[string]haRobotSettings{}
	if b, err := os.ReadFile(haSettingsFile); err == nil {
		json.Unmarshal(b, &haSet)
	}
}

func haButtonAction(esn string) string {
	haSetMu.Lock()
	defer haSetMu.Unlock()
	loadHASettingsLocked()
	return haSet[strings.ToLower(esn)].ButtonAction
}

func setHAButtonAction(esn, action string) error {
	haSetMu.Lock()
	defer haSetMu.Unlock()
	loadHASettingsLocked()
	s := haSet[strings.ToLower(esn)]
	s.ButtonAction = action
	haSet[strings.ToLower(esn)] = s
	b, _ := json.Marshal(haSet)
	return os.WriteFile(haSettingsFile, b, 0600)
}

// ---- settings as wire-pod shows them ----

func hasFeature(rep map[string]string, f string) bool {
	return slices.Contains(strings.Split(rep["features"], ","), f)
}

type optionID struct {
	ID string `json:"id"`
}

type robotLightSettings struct {
	BackButton struct {
		Value      string     `json:"value"`
		Action     string     `json:"action"`
		ActionName string     `json:"action_name"`
		Options    []optionID `json:"options"`
	} `json:"back_button"`
	LightPack struct {
		Value   string      `json:"value"`
		Options []lightPack `json:"options"`
		Credits string      `json:"credits"`
	} `json:"light_pack"`
	Habitat struct {
		Value     string `json:"value"`     // on / off
		Available bool   `json:"available"` // the robot has habitat mode (WallyOS 1.3.5 or later)
	} `json:"habitat"`
	LightCustom map[string]customLight `json:"light_custom"`
	Patterns    []lightPattern         `json:"patterns"`
	States      []lightState           `json:"states"`
	HA          bool                   `json:"home_assistant"` // Home Assistant is connected
	Version     string                 `json:"version"`
}

// robotSettings: options are empty when the robot doesn't have the feature
func robotSettings(esn string) robotLightSettings {
	rep := wallyReport(esn)
	var s robotLightSettings
	s.HA = haConnected()
	s.Version = rep["version"]
	s.BackButton.Value = rep["button_press"]
	if s.BackButton.Value == "" {
		s.BackButton.Value = "listen"
	}
	s.BackButton.Action = haButtonAction(esn)
	for _, a := range haActionList() {
		if a.EntityID == s.BackButton.Action {
			s.BackButton.ActionName = a.Name
		}
	}
	s.BackButton.Options = []optionID{}
	if hasFeature(rep, "button_press") {
		for _, o := range buttonOptions {
			// the Home Assistant option only while Home Assistant is connected (or already chosen)
			if o == "home_assistant" && !s.HA && s.BackButton.Value != o {
				continue
			}
			s.BackButton.Options = append(s.BackButton.Options, optionID{o})
		}
	}
	s.LightPack.Value = rep["light_pack"]
	if s.LightPack.Value == "" {
		s.LightPack.Value = "wallyos"
	}
	s.LightPack.Options = []lightPack{}
	if hasFeature(rep, "light_packs") {
		s.LightPack.Options = lightPacks
		s.LightPack.Credits = lightCredits
	}
	s.Habitat.Value = rep["habitat"]
	if s.Habitat.Value != "on" {
		s.Habitat.Value = "off"
	}
	s.Habitat.Available = hasFeature(rep, "habitat")
	s.LightCustom = map[string]customLight{}
	if c, err := parseLightCustom(rep["light_custom"]); err == nil {
		s.LightCustom = c
	}
	s.Patterns = lightPatterns
	s.States = lightStates
	return s
}

func haPublishSettings(esn string) {
	haPublish("settings", map[string]any{"serial": strings.ToLower(esn), "settings": robotSettings(esn)})
}

func sendWallySetting(esn, key, value string) error {
	param := key + "=" + value
	if len(param) > maxIntentParam {
		return errors.New("setting too long for the robot")
	}
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	_, err = robot.Vector.Conn.AppIntent(robot.Ctx, &vectorpb.AppIntentRequest{Intent: "intent_wally_setting", Param: param})
	return err
}

// splitCustom packs custom states into as few light_custom=<json> intents as fit in 255 bytes
func splitCustom(c map[string]customLight) []string {
	var out []string
	cur := map[string]customLight{}
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		cur[k] = c[k]
		b, _ := json.Marshal(cur)
		if len("light_custom=")+len(b) > maxIntentParam && len(cur) > 1 {
			delete(cur, k)
			prev, _ := json.Marshal(cur)
			out = append(out, string(prev))
			cur = map[string]customLight{k: c[k]}
		}
	}
	if len(cur) > 0 {
		b, _ := json.Marshal(cur)
		out = append(out, string(b))
	}
	return out
}

type settingsChange struct {
	Serial           string                  `json:"serial"`
	BackButton       *string                 `json:"back_button"`
	BackButtonAction *string                 `json:"back_button_action"`
	LightPack        *string                 `json:"light_pack"`
	LightCustom      *map[string]customLight `json:"light_custom"`
	LightCustomReset bool                    `json:"light_custom_reset"`
	Habitat          *string                 `json:"habitat"`
}

func applySettings(esn string, ch settingsChange) error {
	rep := wallyReport(esn)
	if ch.BackButtonAction != nil {
		a := strings.TrimSpace(*ch.BackButtonAction)
		if a != "" && !validActionID(a) {
			return errors.New("the action must be a script, scene or switch")
		}
		if err := setHAButtonAction(esn, a); err != nil {
			return err
		}
	}
	if ch.BackButton != nil {
		v := *ch.BackButton
		if !slices.Contains(buttonOptions, v) {
			return errors.New("unknown back-button option")
		}
		if !hasFeature(rep, "button_press") {
			return errors.New("this robot doesn't have this option (needs WallyOS 1.3.4 or later)")
		}
		if v == "home_assistant" && haButtonAction(esn) == "" {
			return errors.New("choose the Home Assistant action first")
		}
		if err := sendWallySetting(esn, "button_press", v); err != nil {
			return err
		}
		noteWallySetting(esn, "button_press", v)
	}
	if ch.LightPack != nil {
		v := *ch.LightPack
		if !slices.ContainsFunc(lightPacks, func(p lightPack) bool { return p.ID == v }) {
			return errors.New("unknown light pack")
		}
		if !hasFeature(rep, "light_packs") {
			return errors.New("this robot doesn't have light packs (needs WallyOS 1.3.4 or later)")
		}
		if err := sendWallySetting(esn, "light_pack", v); err != nil {
			return err
		}
		noteWallySetting(esn, "light_pack", v)
	}
	if ch.Habitat != nil {
		v := *ch.Habitat
		if v != "on" && v != "off" {
			return errors.New("habitat mode is on or off")
		}
		if !hasFeature(rep, "habitat") {
			return errors.New("this robot doesn't have habitat mode (needs WallyOS 1.3.5 or later)")
		}
		if err := sendWallySetting(esn, "habitat", v); err != nil {
			return err
		}
		noteWallySetting(esn, "habitat", v)
	}
	if ch.LightCustomReset || ch.LightCustom != nil {
		if !hasFeature(rep, "light_packs") {
			return errors.New("this robot doesn't have light packs (needs WallyOS 1.3.4 or later)")
		}
	}
	if ch.LightCustomReset {
		if err := sendWallySetting(esn, "light_custom", "reset"); err != nil {
			return err
		}
		noteWallySetting(esn, "light_custom", "{}")
	}
	if ch.LightCustom != nil {
		b, _ := json.Marshal(*ch.LightCustom)
		c, err := parseLightCustom(string(b))
		if err != nil {
			return err
		}
		for _, part := range splitCustom(c) {
			if err := sendWallySetting(esn, "light_custom", part); err != nil {
				return err
			}
		}
		merged := map[string]customLight{}
		if old, err := parseLightCustom(rep["light_custom"]); err == nil {
			merged = old
		}
		for k, v := range c {
			merged[k] = v
		}
		mb, _ := json.Marshal(merged)
		noteWallySetting(esn, "light_custom", string(mb))
	}
	haPublishSettings(esn)
	return nil
}

// GET ?serial= or POST {serial, ...}: used by /api-ha/settings and the page's /api-sdk/robot_extras
func haSettingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		esn, ok := haKnownRobot(r.FormValue("serial"))
		if !ok {
			haErr(w, http.StatusNotFound, "unknown robot")
			return
		}
		haJSON(w, http.StatusOK, robotSettings(esn))
		return
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	var ch settingsChange
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&ch); err != nil {
		haErr(w, http.StatusBadRequest, "bad request")
		return
	}
	esn, ok := haKnownRobot(ch.Serial)
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	if err := applySettings(esn, ch); err != nil {
		haErr(w, http.StatusBadRequest, err.Error())
		return
	}
	haJSON(w, http.StatusOK, robotSettings(esn))
}
