package wirepod_ttr

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
	_ "time/tzdata" // robot time zones work on any machine

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// What the AI is told about the moment: the robot's local time, his battery and, when he has
// just seen a face he knows, who he is talking to.

type seenFace struct {
	name string
	at   time.Time
}

var lastFace sync.Map     // esn -> seenFace
var faceWatchers sync.Map // esn -> true once watching

// watchFaces follows the robot's face sightings (names he has learned) in the background.
func watchFaces(esn string) {
	if _, running := faceWatchers.LoadOrStore(esn, true); running {
		return
	}
	go func() {
		for {
			if robot, err := botconn.Get(esn); err == nil {
				strm, err := robot.Conn.EventStream(context.Background(), &vectorpb.EventRequest{
					ListType: &vectorpb.EventRequest_WhiteList{
						WhiteList: &vectorpb.FilterList{List: []string{"robot_observed_face"}},
					},
					ConnectionId: "wirepod-faces",
				})
				if err == nil {
					for {
						resp, err := strm.Recv()
						if err != nil {
							break
						}
						if f := resp.GetEvent().GetRobotObservedFace(); f != nil && f.GetName() != "" {
							lastFace.Store(esn, seenFace{name: f.GetName(), at: time.Now()})
						}
					}
				} else {
					logger.Println("Face watcher: " + err.Error())
				}
			}
			time.Sleep(30 * time.Second)
		}
	}()
}

func robotLocation(esn string) *time.Location {
	if jdoc, ok := vars.GetJdoc("vic:"+esn, "vic.RobotSettings"); ok {
		var s struct {
			TimeZone string `json:"time_zone"`
		}
		if json.Unmarshal([]byte(jdoc.JsonDoc), &s) == nil && s.TimeZone != "" {
			if loc, err := time.LoadLocation(s.TimeZone); err == nil {
				return loc
			}
		}
	}
	return time.Local
}

// MomentContext is one or two short sentences added to the AI's instructions.
func MomentContext(esn string) string {
	if esn == "" {
		return ""
	}
	watchFaces(esn)
	out := "Right now it is " + time.Now().In(robotLocation(esn)).Format("Monday 15:04")
	if robot, err := botconn.Get(esn); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		b, err := robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{})
		cancel()
		if err == nil && vars.BatteryIsFull(int32(b.GetBatteryLevel())) {
			// full: the battery is switched off on the charger, so its voltage isn't measured
			out += ", you are on your charger and your battery is full"
		} else if err == nil && b.GetBatteryVolts() > 0 {
			pct := vars.BatteryPercent(float64(b.GetBatteryVolts()))
			switch {
			case b.GetIsCharging():
				out += fmt.Sprintf(", you are on your charger charging (battery %d%%)", pct)
			case b.GetIsOnChargerPlatform():
				out += fmt.Sprintf(", you are on your charger (battery %d%%)", pct)
			case b.GetBatteryLevel() == vectorpb.BatteryLevel_BATTERY_LEVEL_LOW:
				out += fmt.Sprintf(" and your battery is low (%d%%)", pct)
			default:
				out += fmt.Sprintf(" and your battery is at %d%%", pct)
			}
		}
	}
	out += "."
	if v, ok := lastFace.Load(esn); ok {
		if f := v.(seenFace); time.Since(f.at) < 30*time.Second {
			out += " You are talking to " + f.name + "."
		}
	}
	return out
}
