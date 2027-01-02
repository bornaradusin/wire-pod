// Package sharelog makes one file with wire-pod's log and the robots' logs for a bug report, with
// everything private replaced by labels. The logs themselves stay as they are.
package sharelog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/robotlog"
)

const robotLines = 10000

// Handler serves GET /api/share_log[?serial=ESN&day=YYYY-MM-DD][&speech=1]: the file, with that robot's
// day or, without a serial, the newest day of every robot.
func Handler(w http.ResponseWriter, r *http.Request) {
	type part struct{ title, text string }
	var robots []part
	add := func(serial, day string) error {
		text, err := robotlog.Last(serial, day, robotLines)
		if err == nil {
			robots = append(robots, part{"Robot " + serial + ", " + day, string(text)})
		}
		return err
	}
	if serial := r.FormValue("serial"); serial != "" {
		if err := add(serial, r.FormValue("day")); err != nil {
			http.Error(w, "no log for that robot and day", http.StatusNotFound)
			return
		}
	} else {
		for serial, days := range robotlog.List() {
			add(serial, days[0])
		}
	}
	speech := r.FormValue("speech") == "1"
	red := newRedactor(gather(), speech)
	pod, podUI := logger.GetDebugLogs(), logger.GetLogs()
	for _, t := range append(robots, part{"", pod}, part{"", podUI}) {
		red.learn(t.text)
	}

	c := vars.Config()
	said := "hidden"
	if speech {
		said = "included"
	}
	version := vars.Version
	if version == "" {
		version = vars.CommitSHA
	}
	mode := "IP address"
	if c.Server.EPConfig {
		mode = "escapepod.local"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Log for sharing, made by wire-pod %s\n%s\nRuns on: %s/%s, speech engine: %s (%s), robots find it by: %s\n",
		version, time.Now().Format("2006-01-02 15:04:05 -0700"), runtime.GOOS, runtime.GOARCH, c.STT.Service, c.STT.Language, mode)
	fmt.Fprintf(&b, "Wi-Fi names, passwords, keys, serials, addresses and places are replaced. What was said is %s.\n", said)
	section := func(title, text string) {
		fmt.Fprintf(&b, "\n===== %s =====\n%s", title, text)
	}
	section("wire-pod, short", red.cleanPod(podUI))
	section("wire-pod, everything", red.cleanPod(pod))
	for _, p := range robots {
		section(red.clean(p.title), red.clean(p.text))
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="wire-pod-share-`+time.Now().Format("2006-01-02-1504")+`.txt"`)
	w.Write([]byte(b.String()))
}

// gather collects the private things this wire-pod knows.
func gather() known {
	var k known
	c := vars.Config()
	info := vars.GetBotInfo()
	k.secrets = append(k.secrets, info.GlobalGUID, c.Weather.Key, c.Knowledge.Key, c.Knowledge.ID, c.STT.WhisperKey,
		c.Tests.Tasks.Token, c.Access.ID, os.Getenv("OPENAI_KEY"))
	for _, bot := range info.Robots {
		k.serials = append(k.serials, bot.Esn)
		k.secrets = append(k.secrets, bot.GUID, bot.CertFP)
		k.names = append(k.names, bot.Name)
		if doc, ok := vars.GetJdoc("vic:"+bot.Esn, "vic.RobotSettings"); ok {
			var s struct {
				Location string `json:"default_location"`
			}
			if json.Unmarshal([]byte(doc.JsonDoc), &s) == nil {
				k.places = append(k.places, s.Location)
			}
		}
	}
	for _, i := range vars.GetCustomIntents() {
		k.names = append(k.names, i.Name)
	}
	for _, t := range c.Tests.Tasks.Targets {
		k.names = append(k.names, t)
	}
	for _, a := range []string{c.Knowledge.Endpoint, c.STT.WhisperURL, c.Tests.Tasks.URL, c.Tests.Guesser.URL, os.Getenv("WHISPER_URL")} {
		if u, err := url.Parse(a); err == nil && u.Hostname() != "" {
			k.hosts = append(k.hosts, u.Hostname())
		}
	}
	if h, err := os.Hostname(); err == nil {
		k.computers = append(k.computers, h)
	}
	return k
}
