package sdkapp

// Sensor state per robot for Home Assistant and the robot page. Battery comes from the robot's SDK (checked
// once a minute); WallyOS robots also report their state themselves (see haapi.go).
// Touched / picked up / charging / on charger: WallyOS 1.3.5+ robots push them when they change (wally_event,
// features "state_push"); for other robots wire-pod reads the SDK's robot_state stream (~48 messages a second).

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

type haRobotState struct {
	Online          bool     `json:"online"`
	BatteryPercent  *int     `json:"battery_percent"` // nil while the battery is full
	BatteryVolts    *float64 `json:"battery_volts"`   // last real battery reading (not taken while full)
	BatteryFull     *bool    `json:"battery_full"`
	BatteryLow      *bool    `json:"battery_low"`
	Charging        *bool    `json:"charging"`
	OnCharger       *bool    `json:"on_charger"`
	Asleep          *bool    `json:"asleep"`
	Touched         *bool    `json:"touched"`
	PickedUp        *bool    `json:"picked_up"`
	TemperatureC    *float64 `json:"temperature_c"`     // battery temperature
	CPUTemperatureC *float64 `json:"cpu_temperature_c"` // hottest CPU thermal zone
	// head (IMU chip) temperature, only from robots that report it
	HeadTemperatureC *float64 `json:"head_temperature_c,omitempty"`
	Updated          string   `json:"updated,omitempty"`

	reached time.Time // last time wire-pod reached the robot itself
}

// robotOnline: the robot checks in with wire-pod, or wire-pod reached it in the last 2 minutes
func (s *haRobotState) online(esn string) bool {
	return vars.BotIsActive(esn) || (!s.reached.IsZero() && time.Since(s.reached) < 2*time.Minute)
}

const haBatteryPoll = time.Minute

var (
	haStateMu   sync.Mutex
	haStates    = map[string]*haRobotState{}
	haStateOnce sync.Once
)

func ptr[T any](v T) *T { return &v }

// haUpdateState changes a robot's state and tells Home Assistant when something changed
func haUpdateState(esn string, fn func(s *haRobotState)) {
	esn = strings.ToLower(esn)
	haStateMu.Lock()
	s, ok := haStates[esn]
	if !ok {
		s = &haRobotState{}
		haStates[esn] = s
	}
	before, _ := json.Marshal(s)
	prev := *s
	fn(s)
	if s.Online {
		s.reached = time.Now()
	}
	s.Online = s.online(esn)
	after, _ := json.Marshal(s)
	changed := string(before) != string(after)
	if changed {
		s.Updated = time.Now().UTC().Format(time.RFC3339)
	}
	cp := *s
	haStateMu.Unlock()
	if changed {
		haPublish("state", map[string]any{"serial": esn, "state": cp})
		friendsOnState(esn, prev, cp)
	}
	bhNote(esn, cp, time.Now())
}

func haGetStates() map[string]haRobotState {
	out := map[string]haRobotState{}
	for _, b := range vars.GetBotInfo().Robots {
		out[strings.ToLower(b.Esn)] = haRobotState{Online: vars.BotIsActive(b.Esn)}
	}
	haStateMu.Lock()
	for esn, s := range haStates {
		if _, known := out[esn]; known {
			cp := *s
			cp.Online = s.online(esn)
			out[esn] = cp
		}
	}
	haStateMu.Unlock()
	return out
}

// haStateStart starts the battery check and the live state streams (once). The battery check runs once a
// minute for the robot page's Battery card; the state streams only while Home Assistant is connected.
func haStateStart() {
	friendsStart()
	haStateOnce.Do(func() {
		go func() {
			var lastPoll time.Time
			for {
				haManageStreams()
				if time.Since(lastPoll) >= haBatteryPoll {
					lastPoll = time.Now()
					haPollRobots()
				}
				time.Sleep(10 * time.Second)
			}
		}()
	})
}

// ---- live touched / picked up / charging from the robot's state stream ----

const (
	statusPickedUp  = 0x8
	statusOnCharger = 0x1000
	statusCharging  = 0x2000
	statusHeld      = 0x10000
	statusWheels    = 0x8000 // ARE_WHEELS_MOVING
)

var (
	haStreamsMu sync.Mutex
	haStreams   = map[string]context.CancelFunc{}
	haStreamTry = map[string]time.Time{}

	haPushMu    sync.Mutex
	haLastPush  = map[string]time.Time{}
	haPushStart = time.Now()
)

// a pushing robot resends its state every minute; after this long without one, wire-pod reads the stream again
const haPushStale = 3 * time.Minute

func haNoteStatePush(esn string) {
	haPushMu.Lock()
	haLastPush[strings.ToLower(esn)] = time.Now()
	haPushMu.Unlock()
}

// haPushesState: the robot sends its own state changes, so it needs no robot_state stream. True when it says so in
// its settings report and hasn't gone quiet (it may have been downgraded); after a wire-pod restart the report is
// trusted until a robot that is online has had time to push.
func haPushesState(esn string) bool {
	esn = strings.ToLower(esn)
	if !hasFeature(wallyReport(esn), "state_push") {
		return false
	}
	haPushMu.Lock()
	last, ok := haLastPush[esn]
	haPushMu.Unlock()
	if ok {
		return time.Since(last) < haPushStale
	}
	return time.Since(haPushStart) < haPushStale || !haOnline(esn)
}

// haManageStreams keeps one state stream per online robot while a Home Assistant client is connected
func haManageStreams() {
	want := haSubscriberCount() > 0
	haStreamsMu.Lock()
	defer haStreamsMu.Unlock()
	if !want {
		for esn, cancel := range haStreams {
			cancel()
			delete(haStreams, esn)
		}
		return
	}
	for _, b := range vars.GetBotInfo().Robots {
		esn := strings.ToLower(b.Esn)
		if haPushesState(esn) {
			if cancel, running := haStreams[esn]; running {
				cancel()
				delete(haStreams, esn)
			}
			continue
		}
		if _, running := haStreams[esn]; running {
			continue
		}
		// an offline robot is tried once a minute
		if !haOnline(esn) && time.Since(haStreamTry[esn]) < time.Minute {
			continue
		}
		haStreamTry[esn] = time.Now()
		robot, err := getRobot(esn)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithCancel(robot.Ctx)
		haStreams[esn] = cancel
		go func() {
			haStateStream(ctx, robot)
			cancel()
			haStreamsMu.Lock()
			delete(haStreams, esn)
			haStreamsMu.Unlock()
		}()
	}
}

func haStateStream(ctx context.Context, robot *Robot) {
	client, err := robot.Vector.Conn.EventStream(ctx, &vectorpb.EventRequest{
		ListType:     &vectorpb.EventRequest_WhiteList{WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}}},
		ConnectionId: "wirepod-ha",
	})
	if err != nil {
		return
	}
	var touchedUntil, pickedUntil time.Time
	type flags struct{ touched, picked, charging, onCharger bool }
	var last *flags
	// charger contact drops while he sits still and charging (not driving off, not picked up): the contact
	// comes back by itself within a minute; a flapping contact counts once a minute
	var stillCharging, lostAt, lastFlicker time.Time
	for {
		resp, err := client.Recv()
		if err != nil {
			return
		}
		rs := resp.GetEvent().GetRobotState()
		if rs == nil {
			continue
		}
		robot.touch()
		now := time.Now()
		// the touch sensor and the cliff/pick-up flags flicker: hold "on" a moment before "off"
		if rs.GetTouchData().GetIsBeingTouched() {
			touchedUntil = now.Add(1500 * time.Millisecond)
		}
		if rs.Status&(statusPickedUp|statusHeld) != 0 {
			pickedUntil = now.Add(time.Second)
		}
		f := flags{
			touched:   now.Before(touchedUntil),
			picked:    now.Before(pickedUntil),
			charging:  rs.Status&statusCharging != 0,
			onCharger: rs.Status&statusOnCharger != 0,
		}
		moving := rs.Status&statusWheels != 0
		switch {
		case f.picked || moving:
			stillCharging, lostAt = time.Time{}, time.Time{}
		case f.onCharger && f.charging:
			if !lostAt.IsZero() && now.Sub(lostAt) <= time.Minute && now.Sub(lastFlicker) >= time.Minute {
				lastFlicker = now
				go bhFlicker(robot.ESN, now)
			}
			lostAt, stillCharging = time.Time{}, now
		case !f.onCharger:
			if lostAt.IsZero() && !stillCharging.IsZero() && now.Sub(stillCharging) <= 2*time.Second {
				lostAt = now
			}
		}
		if last != nil && *last == f {
			continue
		}
		last = &f
		haUpdateState(robot.ESN, func(s *haRobotState) {
			s.Online = true
			s.Touched = ptr(f.touched)
			s.PickedUp = ptr(f.picked)
			s.Charging = ptr(f.charging)
			s.OnCharger = ptr(f.onCharger)
		})
	}
}

func haPollRobots() {
	for _, b := range vars.GetBotInfo().Robots {
		esn := strings.ToLower(b.Esn)
		robot, err := getRobot(esn)
		if err != nil {
			haUpdateState(esn, func(s *haRobotState) { s.Online = false })
			continue
		}
		ctx, cancel := context.WithTimeout(robot.Ctx, 15*time.Second)
		resp, err := robot.Vector.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{})
		cancel()
		if err != nil {
			continue
		}
		haUpdateState(esn, func(s *haRobotState) {
			s.Online = true
			full := vars.BatteryIsFull(int32(resp.BatteryLevel))
			s.BatteryFull = ptr(full)
			s.BatteryLow = ptr(resp.BatteryLevel == vectorpb.BatteryLevel_BATTERY_LEVEL_LOW)
			if full {
				// the battery is switched off on the charger: the voltage is the charger's supply
				s.BatteryPercent = nil
			} else {
				volts := math.Round(float64(resp.BatteryVolts)*100) / 100
				s.BatteryVolts = ptr(volts)
				s.BatteryPercent = ptr(vars.BatteryPercent(volts))
			}
			s.Charging = ptr(resp.IsCharging)
			s.OnCharger = ptr(resp.IsOnChargerPlatform)
		})
	}
}

// GET /api-sdk/robot_temps?serial=ESN: the temperatures the robot last reported, for the robot page
func robotTempsHandler(w http.ResponseWriter, r *http.Request) {
	esn := strings.ToLower(strings.TrimSpace(r.FormValue("serial")))
	out := map[string]*float64{}
	haStateMu.Lock()
	if s, ok := haStates[esn]; ok {
		out["battery_c"], out["cpu_c"], out["head_c"] = s.TemperatureC, s.CPUTemperatureC, s.HeadTemperatureC
	}
	haStateMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}
