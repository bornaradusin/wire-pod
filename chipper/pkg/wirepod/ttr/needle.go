package wirepod_ttr

// Optional HTTP intent classifier. It runs after built-in phrase matching,
// accepts one validated command above the confidence threshold, and falls
// through on any failure. NEEDLE_URL enables the existing sidecar contract.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

const (
	needleDefaultMinConfidence = 0.7
	needleMaxReplyBytes        = 65536
	needleMaxTextRunes         = 300
	needleMaxTimerSeconds      = 86400
	needleMaxNameRunes         = 40
	needleNoCommand            = "not_a_robot_command"
)

var (
	needleTimeout = 4 * time.Second
	needleClient  = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

// needleCall is one tool call as Needle returns it.
type needleCall struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// needleCommand is one robot command offered to Needle as a tool.
type needleCommand struct {
	Name        string
	Description string
	Properties  map[string]interface{}
	Required    []string
	// Resolve turns checked arguments into the intent to send. ok=false rejects the call.
	Resolve func(args map[string]interface{}) (intent string, params map[string]string, ok bool)
}

func needleFixed(intent string) func(map[string]interface{}) (string, map[string]string, bool) {
	return func(map[string]interface{}) (string, map[string]string, bool) { return intent, nil, true }
}

func needleEnum(values ...string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "enum": values}
}

func needleString(args map[string]interface{}, key string) (string, bool) {
	value, ok := args[key].(string)
	return strings.ToLower(strings.TrimSpace(value)), ok
}

var needleEyeColors = map[string]string{
	"purple": "COLOR_PURPLE", "blue": "COLOR_BLUE", "yellow": "COLOR_YELLOW",
	"teal": "COLOR_TEAL", "green": "COLOR_GREEN", "orange": "COLOR_ORANGE",
}

var needleVolumes = map[string]string{
	"low": "VOLUME_1", "medium_low": "VOLUME_2", "medium": "VOLUME_3", "medium_high": "VOLUME_4", "high": "VOLUME_5",
}

var needleDirections = map[string]string{
	"forward": "intent_imperative_forward", "backward": "intent_imperative_backup", "left": "intent_imperative_turnleft",
	"right": "intent_imperative_turnright", "around": "intent_imperative_turnaround",
}

var needleCubeGames = map[string]string{
	"roll": "intent_play_rollcube", "pick_up": "intent_play_pickupcube", "fetch": "intent_imperative_fetchcube",
	"find": "intent_imperative_findcube", "wheelie": "intent_play_popawheelie", "keepaway": "intent_play_keepaway",
}

func needleLookup(key string, table map[string]string, param string) func(map[string]interface{}) (string, map[string]string, bool) {
	return func(args map[string]interface{}) (string, map[string]string, bool) {
		value, ok := needleString(args, key)
		target, known := table[value]
		if !ok || !known {
			return "", nil, false
		}
		if param == "" {
			return target, nil, true
		}
		return "", map[string]string{param: target}, true
	}
}

func needleWithIntent(intent string, inner func(map[string]interface{}) (string, map[string]string, bool)) func(map[string]interface{}) (string, map[string]string, bool) {
	return func(args map[string]interface{}) (string, map[string]string, bool) {
		_, params, ok := inner(args)
		return intent, params, ok
	}
}

func needleTimer(args map[string]interface{}) (string, map[string]string, bool) {
	// JSON numbers arrive as float64. Only whole seconds in a sane range are accepted.
	seconds, ok := args["seconds"].(float64)
	if !ok || seconds != float64(int(seconds)) || seconds < 1 || seconds > needleMaxTimerSeconds {
		return "", nil, false
	}
	return "intent_clock_settimer_extend", map[string]string{"timer_duration": strconv.Itoa(int(seconds))}, true
}

func needlePhoto(args map[string]interface{}) (string, map[string]string, bool) {
	selfie := ""
	if value, present := args["selfie"]; present {
		flag, ok := value.(bool)
		if !ok {
			return "", nil, false
		}
		if flag {
			selfie = "photo_selfie"
		}
	}
	return "intent_photo_take_extend", map[string]string{"entity_photo_selfie": selfie}, true
}

func needleName(args map[string]interface{}) (string, map[string]string, bool) {
	raw, ok := args["name"].(string)
	name := strings.Join(strings.Fields(raw), " ")
	if !ok || name == "" || len([]rune(name)) > needleMaxNameRunes {
		return "", nil, false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && r != ' ' && r != '-' && r != '\'' {
			return "", nil, false
		}
	}
	return "intent_names_username_extend", map[string]string{"username": name}, true
}

// needleCommands is everything Needle may choose from. A command not listed here cannot be run.
var needleCommands = []needleCommand{
	// First on purpose. A small model leans towards the first tool when unsure; this one does
	// nothing, so a doubtful sentence lands here instead of on a command that moves the robot.
	{Name: needleNoCommand, Description: "The sentence is a general question, small talk, or a request about something other than this robot",
		Resolve: func(map[string]interface{}) (string, map[string]string, bool) { return "", nil, false }},
	{Name: "go_to_charger", Description: "Drive back to the charger, go home, dock and recharge", Resolve: needleFixed("intent_system_charger")},
	{Name: "go_to_sleep", Description: "Go to sleep, take a nap, rest", Resolve: needleFixed("intent_system_sleep")},
	{Name: "set_timer", Description: "Start a countdown timer",
		Properties: map[string]interface{}{"seconds": map[string]interface{}{"type": "integer", "description": "length of the timer in seconds"}},
		Required:   []string{"seconds"}, Resolve: needleTimer},
	{Name: "check_timer", Description: "Say how much time is left on the timer", Resolve: needleFixed("intent_clock_checktimer")},
	{Name: "cancel_timer", Description: "Cancel or stop the running timer",
		Resolve: func(map[string]interface{}) (string, map[string]string, bool) {
			return "intent_global_stop_extend", map[string]string{"what_to_stop": "timer"}, true
		}},
	{Name: "tell_time", Description: "Say the current time of day", Resolve: needleFixed("intent_clock_time")},
	{Name: "take_photo", Description: "Take a photo with the camera",
		Properties: map[string]interface{}{"selfie": map[string]interface{}{"type": "boolean", "description": "true to photograph the person speaking"}},
		Resolve:    needlePhoto},
	{Name: "set_eye_color", Description: "Change the color of the robot's eyes",
		Properties: map[string]interface{}{"color": needleEnum("teal", "orange", "yellow", "blue", "purple", "green")},
		Required:   []string{"color"},
		Resolve:    needleWithIntent("intent_imperative_eyecolor_specific_extend", needleLookup("color", needleEyeColors, "eye_color"))},
	{Name: "set_volume", Description: "Set how loud the robot speaks",
		Properties: map[string]interface{}{"level": needleEnum("low", "medium_low", "medium", "medium_high", "high")},
		Required:   []string{"level"},
		Resolve:    needleWithIntent("intent_imperative_volumelevel_extend", needleLookup("level", needleVolumes, "volume_level"))},
	{Name: "explore", Description: "Start exploring and driving around on its own", Resolve: needleFixed("intent_explore_start")},
	{Name: "come_here", Description: "Come to the person speaking", Resolve: needleFixed("intent_imperative_come")},
	{Name: "look_at_me", Description: "Turn to look at the person speaking", Resolve: needleFixed("intent_imperative_lookatme")},
	{Name: "drive", Description: "Drive or turn in a direction",
		Properties: map[string]interface{}{"direction": needleEnum("forward", "backward", "left", "right", "around")},
		Required:   []string{"direction"}, Resolve: needleLookup("direction", needleDirections, "")},
	{Name: "dance", Description: "Dance", Resolve: needleFixed("intent_imperative_dance")},
	{Name: "fist_bump", Description: "Give a fist bump", Resolve: needleFixed("intent_play_fistbump")},
	{Name: "play_with_cube", Description: "Play with the cube",
		Properties: map[string]interface{}{"game": needleEnum("roll", "pick_up", "fetch", "find", "wheelie", "keepaway")},
		Required:   []string{"game"}, Resolve: needleLookup("game", needleCubeGames, "")},
	{Name: "play_blackjack", Description: "Play a game of blackjack", Resolve: needleFixed("intent_play_blackjack")},
	{Name: "be_quiet", Description: "Stop talking and be quiet", Resolve: needleFixed("intent_imperative_quiet")},
	{Name: "say_my_name", Description: "Say the name of the person speaking", Resolve: needleFixed("intent_names_ask")},
	{Name: "remember_my_name", Description: "Learn the name of the person speaking",
		Properties: map[string]interface{}{"name": map[string]interface{}{"type": "string"}},
		Required:   []string{"name"}, Resolve: needleName},
}

// needleTools is the tool list sent to Needle, in the JSON-schema shape it expects.
func needleTools() []map[string]interface{} {
	tools := make([]map[string]interface{}, 0, len(needleCommands))
	for _, cmd := range needleCommands {
		props := cmd.Properties
		if props == nil {
			props = map[string]interface{}{}
		}
		required := cmd.Required
		if required == nil {
			required = []string{}
		}
		tools = append(tools, map[string]interface{}{
			"name": cmd.Name, "description": cmd.Description,
			"parameters": map[string]interface{}{"type": "object", "properties": props, "required": required},
		})
	}
	return tools
}

// needleResolve maps one tool call onto an intent. ok=false means the call is not usable.
func needleResolve(call needleCall) (intent string, params map[string]string, ok bool) {
	for _, cmd := range needleCommands {
		if cmd.Name != call.Name {
			continue
		}
		args := call.Arguments
		if args == nil {
			args = map[string]interface{}{}
		}
		for key := range args {
			if _, known := cmd.Properties[key]; !known {
				return "", nil, false
			}
		}
		for _, key := range cmd.Required {
			if _, present := args[key]; !present {
				return "", nil, false
			}
		}
		return cmd.Resolve(args)
	}
	return "", nil, false
}

func needleURL() string {
	return strings.TrimSpace(os.Getenv("NEEDLE_URL"))
}

func needleMinConfidence() float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("NEEDLE_MIN_CONFIDENCE")), 64)
	if err != nil || math.IsNaN(value) || value < 0 || value > 1 {
		return needleDefaultMinConfidence
	}
	return value
}

// needleAsk sends one sentence to the sidecar. It returns the calls and the confidence as given.
func needleAsk(ctx context.Context, client *http.Client, url string, text string) ([]needleCall, float64, error) {
	payload, err := json.Marshal(map[string]interface{}{"query": text, "tools": needleTools()})
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, needleTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, errors.New("needle answered " + resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, needleMaxReplyBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(body) > needleMaxReplyBytes {
		return nil, 0, errors.New("intent classifier response was too large")
	}
	var reply struct {
		FunctionCalls []needleCall `json:"function_calls"`
		Confidence    *float64     `json:"confidence"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, 0, errors.New("needle answer is not JSON")
	}
	if reply.Confidence == nil || *reply.Confidence < 0 || *reply.Confidence > 1 {
		return nil, 0, errors.New("invalid intent classifier confidence")
	}
	return reply.FunctionCalls, *reply.Confidence, nil
}

// A short, bounded cache skips repeated confident non-robot requests. It never
// remembers failures, low-confidence replies, or a model response that could
// name an action. Changing the endpoint or confidence floor changes the key.
const needleMissTTL = time.Minute
const needleMissMax = 256

var needleMisses = struct {
	sync.Mutex
	until map[string]time.Time
}{until: make(map[string]time.Time)}

func needleMissKey(url string, floor float64, text string) string {
	return url + "\x00" + strconv.FormatFloat(floor, 'g', -1, 64) + "\x00" + strings.ToLower(strings.TrimSpace(text))
}

func needleMissKnown(key string, now time.Time) bool {
	needleMisses.Lock()
	defer needleMisses.Unlock()
	until, ok := needleMisses.until[key]
	if ok && !now.Before(until) {
		delete(needleMisses.until, key)
		return false
	}
	return ok
}

func needleMissRemember(key string, now time.Time) {
	needleMisses.Lock()
	defer needleMisses.Unlock()
	if len(needleMisses.until) >= needleMissMax {
		var oldest string
		var expiry time.Time
		for k, until := range needleMisses.until {
			if oldest == "" || until.Before(expiry) {
				oldest, expiry = k, until
			}
		}
		delete(needleMisses.until, oldest)
	}
	needleMisses.until[key] = now.Add(needleMissTTL)
}

// needleDecide asks Needle and applies every check. ok=false means "carry on without Needle".
func needleDecide(ctx context.Context, client *http.Client, url string, minConfidence float64, text string) (intent string, params map[string]string, ok bool, err error) {
	text = strings.TrimSpace(text)
	if url == "" || text == "" || len([]rune(text)) > needleMaxTextRunes {
		return "", nil, false, nil
	}
	key := needleMissKey(url, minConfidence, text)
	if needleMissKnown(key, time.Now()) {
		return "", nil, false, nil
	}
	calls, confidence, err := needleAsk(ctx, client, url, text)
	if err != nil {
		return "", nil, false, err
	}
	if len(calls) != 1 || confidence < minConfidence {
		return "", nil, false, nil
	}
	if calls[0].Name == needleNoCommand && len(calls[0].Arguments) == 0 {
		needleMissRemember(key, time.Now())
		return "", nil, false, nil
	}
	intent, params, ok = needleResolve(calls[0])
	return intent, params, ok, nil
}

// needleStage runs the classifier only on native voice intent requests.
func needleStage(req interface{}, voiceText string, botSerial string) bool {
	url := needleURL()
	if url == "" || !strings.HasPrefix(strings.ToLower(vars.Config().STT.Language), "en") {
		return false
	}
	var ctx context.Context
	switch r := req.(type) {
	case *vtt.IntentRequest:
		ctx = r.Stream.Context()
	case *vtt.IntentGraphRequest:
		ctx = r.Stream.Context()
	default:
		return false
	}
	intent, params, ok, err := needleDecide(ctx, needleClient, url, needleMinConfidence(), voiceText)
	if err != nil || ctx.Err() != nil {
		return false
	}
	if !ok {
		observeNeedleMiss(voiceText)
		return false
	}
	if feature := intentFeature[intent]; feature != "" && !RobotHas(botSerial, feature) {
		return false
	}
	logger.Println("Bot " + botSerial + " classifier matched " + intent)
	_, _ = IntentPass(req, intent, voiceText, params, params != nil)
	return true
}
