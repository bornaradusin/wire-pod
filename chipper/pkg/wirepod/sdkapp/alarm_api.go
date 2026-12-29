package sdkapp

// What the alarms (pkg/wirepod/alarmrobot) need from this package: Quiet mode, Deep sleep, and the copy of
// the next alarm WallyOS keeps on the robot.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
)

// QuietEnabled reports whether Quiet mode is switched on for serial.
func QuietEnabled(serial string) bool {
	st := defaultQuietMgr.statusFor(strings.TrimSpace(serial))
	return st.Enabled || st.PendingRestore || st.HoldingReserve
}

// SetQuietEnabled switches Quiet mode through the same manager the page uses, and returns once it changed.
func SetQuietEnabled(serial string, enable bool) error {
	serial = strings.TrimSpace(serial)
	if !isValidSerialASCII(serial) {
		return errors.New("invalid robot serial")
	}
	if _, found := quietResolveTarget(serial); !found {
		return errors.New("robot not found")
	}
	st := defaultQuietMgr.setState(serial, enable)
	if st.Enabled != enable {
		return errors.New("quiet mode did not change")
	}
	if !enable && (st.Muted || st.PendingRestore) {
		return errors.New("quiet mode is off but the robot's volume is not restored yet")
	}
	return nil
}

// DeepSleepOn reports whether Deep sleep is set to always (not only "when he sleeps").
func DeepSleepOn(serial string) bool { return wallyReport(serial)["deep_sleep"] == "on" }

// RobotResting: Quiet mode or Deep sleep is on, so wire-pod starts nothing on him by itself.
func RobotResting(serial string) bool { return QuietEnabled(serial) || DeepSleepOn(serial) }

// CanKeepAlarm reports whether the robot can keep a copy of his next alarm and ring it himself.
func CanKeepAlarm(serial string) bool { return hasFeature(wallyReport(serial), "alarm") }

// KeepAlarm saves the next alarm on the robot; a zero time clears it.
func KeepAlarm(serial string, at time.Time, volume, maxSec int) error {
	value := "none"
	if !at.IsZero() {
		value = fmt.Sprintf("%d;%d;%d", at.Unix(), volume, maxSec)
	}
	return pushWallySetting(serial, "alarm", value)
}

// KeptAlarm is the copy the robot last reported.
func KeptAlarm(serial string) (at time.Time, ringing bool) {
	value := wallyReport(serial)["alarm"]
	if value == "ringing" {
		return time.Time{}, true
	}
	unix, err := strconv.ParseInt(strings.Split(value, ";")[0], 10, 64)
	if err != nil || unix <= 0 {
		return time.Time{}, false
	}
	return time.Unix(unix, 0), false
}

// pushWallySetting sets one WallyOS setting (persistent/wally/<key>) on the robot.
func pushWallySetting(serial, key, value string) error {
	robot, err := botconn.Get(serial)
	if err != nil {
		return err
	}
	esn := strings.ToLower(serial)
	wallySendMu.Lock()
	defer wallySendMu.Unlock()
	if wait := wallySettingGap - time.Since(wallyLastSend[esn]); wait > 0 {
		time.Sleep(wait)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := robot.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{Intent: "intent_wally_setting", Param: key + "=" + value})
	wallyLastSend[esn] = time.Now()
	if err != nil {
		return err
	}
	if resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		return errors.New("the robot did not take the setting")
	}
	noteWallySetting(serial, key, value)
	saveWallyReports()
	return nil
}

func saveWallyReports() {
	wallyReportMu.Lock()
	defer wallyReportMu.Unlock()
	if b, err := json.Marshal(wallyReports); err == nil {
		os.WriteFile(wallyReportFile, b, 0644)
	}
}

// HearsWakeWordHeld reports whether he tells wire-pod about his wake word while it has control of him
// (WallyOS 1.4.5 or later). Other robots just ignore it then.
func HearsWakeWordHeld(serial string) bool { return hasFeature(wallyReport(serial), "listen") }
