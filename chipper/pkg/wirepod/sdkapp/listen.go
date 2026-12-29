package sdkapp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// checkCanListen says why a robot can't listen now ("" fields: he didn't report them). WallyOS switches the
// microphones on for listen=now, so that is left to someone who asks him to listen (micOn).
func checkCanListen(rep map[string]string, micOn bool) error {
	if rep["deep_sleep"] == "on" {
		return errors.New("he is in Deep sleep, switch it off first")
	}
	if rep["mic"] == "off" && !micOn {
		return errors.New("his microphone is off, switch it on first")
	}
	return nil
}

// makeHimListen makes the robot listen as if he heard his wake word.
func makeHimListen(robot *Robot, micOn bool) error {
	rep := wallyReport(robot.ESN)
	if err := checkCanListen(rep, micOn); err != nil {
		return err
	}
	if hasFeature(rep, "listen") { // WallyOS 1.4.5 or later
		return sendWallySetting(robot.ESN, "listen", "now")
	}
	// Other robots: a pretend press on his back, through his debug page. On WallyOS the back button can be set to
	// something else (Home Assistant, mute, time and weather): it is set to "listen" for this press and put back
	// right after.
	if hasFeature(rep, "button_press") {
		if cur := robotSettings(robot.ESN).BackButton.Value; cur != "listen" {
			if err := sendWallySetting(robot.ESN, "button_press", "listen"); err == nil {
				time.Sleep(700 * time.Millisecond)
				defer func() {
					go func() {
						time.Sleep(time.Second)
						if err := sendWallySetting(robot.ESN, "button_press", cur); err != nil {
							logger.Println("Hey Wally button: couldn't put the back button back to " + cur + ": " + err.Error())
						}
					}()
				}()
			}
		}
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + net.JoinHostPort(vars.HostOnly(robot.Target), "8889") +
		"/consolevarset?key=FakeButtonPressType&value=singlePressDetected")
	if err != nil {
		return fmt.Errorf("couldn't wake him: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("couldn't wake him: %s", resp.Status)
	}
	return nil
}
