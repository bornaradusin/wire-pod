package sdkapp

// Messages and announcements, and the events WallyOS robots send (POST /api-sdk/wally_event).
//
// WallyOS 1.3.4+ (features has "notify"): app intent intent_wally_notify, param "<kind>|<flags>|<text>",
// at most 255 bytes; the robot plays it as soon as it arrives (after a voice command he's in the middle of).
// Other robots: wire-pod says the text with SayText right away, day or night.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

// cutText shortens text to fit max bytes, at a character boundary, at a word if it can
func cutText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := 0
	for i := range s {
		if i > max {
			break
		}
		cut = i
	}
	if sp := strings.LastIndexFunc(s[:cut], unicode.IsSpace); sp > cut/2 {
		cut = sp
	}
	return strings.TrimSpace(s[:cut])
}

func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func notifyParam(kind string, urgent bool, text string) string {
	head := kind + "|"
	if urgent {
		head += "urgent"
	}
	head += "|"
	return head + cutText(text, maxIntentParam-len(head))
}

func sendNotifyIntent(esn, kind string, urgent bool, text string) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	_, err = robot.Vector.Conn.AppIntent(robot.Ctx, &vectorpb.AppIntentRequest{
		Intent: "intent_wally_notify",
		Param:  notifyParam(kind, urgent, text),
	})
	return err
}

// haDeliver sends a message or an announcement; the result is sent or spoken
func haDeliver(esn, kind, text string, urgent bool) (string, error) {
	text = cleanText(text)
	if text == "" {
		return "", errors.New("empty text")
	}
	if hasFeature(wallyReport(esn), "notify") {
		if err := sendNotifyIntent(esn, kind, urgent, text); err != nil {
			return "", err
		}
		return "sent", nil
	}
	if kind == "announce" {
		text = "Announcement: " + text
	}
	text = cutText(text, 600)
	if err := haSayText(esn, text, urgent); err != nil {
		return "", err
	}
	return "spoken", nil
}

// ---- robot -> wire-pod events ----

// POST /api-sdk/wally_event?serial=ESN, body "key=value" lines (from the robot)
func wallyEventHandler(w http.ResponseWriter, r *http.Request) {
	serial := strings.ToLower(r.URL.Query().Get("serial"))
	if r.Method != http.MethodPost || !wallySerialRe.MatchString(serial) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if _, ok := haKnownRobot(serial); !ok {
		http.Error(w, "unknown robot", http.StatusNotFound)
		return
	}
	vars.MarkBotSeen(serial) // he just sent an event himself: he is online
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	w.Write([]byte("ok"))
	for _, line := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "asleep":
			if v == "on" || v == "off" {
				haUpdateState(serial, func(s *haRobotState) { s.Online = true; s.Asleep = ptr(v == "on") })
			}
		case "temp_c":
			if t, err := strconv.Atoi(v); err == nil && t > -40 && t < 120 {
				haUpdateState(serial, func(s *haRobotState) { s.Online = true; s.TemperatureC = ptr(float64(t)) })
			}
		case "cpu_temp_c":
			if t, ok := parseCPUTemp(v); ok {
				haUpdateState(serial, func(s *haRobotState) { s.Online = true; s.CPUTemperatureC = ptr(t) })
			}
		case "head_temp_c":
			if t, ok := parseCPUTemp(v); ok {
				haUpdateState(serial, func(s *haRobotState) { s.Online = true; s.HeadTemperatureC = ptr(t) })
			}
		case "touched", "picked_up", "charging", "on_charger":
			// WallyOS 1.3.5+ (features has "state_push"): sent when they change and every minute, in place of
			// wire-pod's robot_state stream
			if v == "on" || v == "off" {
				on := v == "on"
				haNoteStatePush(serial)
				haUpdateState(serial, func(s *haRobotState) {
					s.Online = true
					switch k {
					case "touched":
						s.Touched = ptr(on)
					case "picked_up":
						s.PickedUp = ptr(on)
					case "charging":
						s.Charging = ptr(on)
					case "on_charger":
						s.OnCharger = ptr(on)
					}
				})
			}
		case "face":
			// WallyOS 1.4.9 robot friends: he recognised this person (only sent while robot friends is on)
			if utf8.ValidString(v) && len(v) <= 64 {
				go friendsFaceSeen(serial, v)
			}
		case "charger_flicker":
			// WallyOS: the charger contact dropped while he sat still and charging, and came back
			go bhFlicker(serial, time.Now())
		case "button":
			go wallyButton(serial, v)
		case "notify":
			kind, res, _ := strings.Cut(v, ":")
			if utf8.ValidString(v) && len(v) <= 40 {
				haPublish("notify", map[string]string{"serial": serial, "kind": kind, "result": res})
			}
		}
	}
}

func wallyButton(esn, what string) {
	switch what {
	case "home_assistant":
		action := haButtonAction(esn)
		if action == "" || haSubscriberCount() == 0 {
			logger.Println("Back button on " + esn + ": Home Assistant action not set or Home Assistant not connected")
			return
		}
		haPublish("button", map[string]string{"serial": esn, "action": action})
	case "time_weather":
		if err := sendNotifyIntent(esn, "say", false, timeWeatherText(esn)); err != nil {
			logger.Println("Back button on " + esn + ": couldn't answer: " + err.Error())
		}
	}
}

// timeWeatherText: the time in the robot's time zone and, if wire-pod has weather set up, the weather
func timeWeatherText(esn string) string {
	var rs struct {
		TimeZone   string `json:"time_zone"`
		Clock24    bool   `json:"clock_24_hour"`
		Fahrenheit bool   `json:"temp_is_fahrenheit"`
		Location   string `json:"default_location"`
	}
	if j, ok := vars.GetJdoc("vic:"+esn, "vic.RobotSettings"); ok {
		json.Unmarshal([]byte(j.JsonDoc), &rs)
	}
	now := time.Now()
	if loc, err := time.LoadLocation(rs.TimeZone); err == nil && rs.TimeZone != "" {
		now = now.In(loc)
	}
	clock := now.Format("3:04 PM")
	if rs.Clock24 {
		clock = now.Format("15:04")
	}
	text := "It's " + clock + "."
	units := "C"
	if rs.Fahrenheit {
		units = "F"
	}
	if cond, temp, ok := wirepod_ttr.CurrentWeather(rs.Location, units); ok {
		text += fmt.Sprintf(" %s degrees and %s.", temp, strings.ToLower(cond))
	}
	return text
}

// parseCPUTemp: a temperature the robot reports (CPU, head) in °C (whole or with decimals), rounded to 0.1
func parseCPUTemp(v string) (float64, bool) {
	t, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(t) || t <= -40 || t >= 150 {
		return 0, false
	}
	return math.Round(t*10) / 10, true
}
