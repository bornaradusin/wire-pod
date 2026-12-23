package sdkapp

// The robot software version people see: "WallyOS 1.3.4" for WallyOS robots (from their
// settings report), the robot's own OS version for other robots (read over the SDK, cached).

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	osVersionKeep  = 6 * time.Hour    // re-read after this, in case the robot was updated
	osVersionRetry = 10 * time.Minute // after a failed read
)

type osVersionEntry struct {
	version string
	at      time.Time // last successful read
	tried   time.Time // last attempt
}

var (
	osVersionMu sync.Mutex
	osVersions  = map[string]*osVersionEntry{}
)

// wallyOSVersionText: "WallyOS 1.3.4" ("" without a version)
func wallyOSVersionText(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "" {
		return ""
	}
	return "WallyOS " + version
}

// robotVersion returns the version to show and the robot's internal OS build (either may be "")
func robotVersion(esn string) (shown, internal string) {
	esn = strings.ToLower(esn)
	rep := wallyReport(esn)
	internal = rep["os_version"]
	if internal == "" {
		internal = cachedOSVersion(esn)
	}
	if s := wallyOSVersionText(rep["version"]); s != "" {
		return s, internal
	}
	return internal, internal
}

// cachedOSVersion returns the robot's OS version as last read over the SDK. When it is missing or old and
// the robot is online, it is read again in the background (the next call has it).
func cachedOSVersion(esn string) string {
	osVersionMu.Lock()
	defer osVersionMu.Unlock()
	e, ok := osVersions[esn]
	if !ok {
		e = &osVersionEntry{}
		osVersions[esn] = e
	}
	stale := e.version == "" || time.Since(e.at) > osVersionKeep
	if stale && time.Since(e.tried) > osVersionRetry && vars.BotIsActive(esn) {
		e.tried = time.Now()
		go readOSVersion(esn)
	}
	return e.version
}

func readOSVersion(esn string) {
	robot, err := getRobot(esn)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(robot.Ctx, 10*time.Second)
	defer cancel()
	resp, err := robot.Vector.Conn.VersionState(ctx, &vectorpb.VersionStateRequest{})
	if err != nil || resp.GetOsVersion() == "" {
		return
	}
	setOSVersion(esn, resp.GetOsVersion())
}

func setOSVersion(esn, v string) {
	v = strings.TrimSpace(v)
	osVersionMu.Lock()
	e, ok := osVersions[esn]
	if !ok {
		e = &osVersionEntry{}
		osVersions[esn] = e
	}
	changed := e.version != v
	e.version, e.at = v, time.Now()
	osVersionMu.Unlock()
	if changed {
		haPublishRobots()
	}
}

// haPublishRobots tells Home Assistant the robot list changed (names, versions)
func haPublishRobots() {
	haPublish("robots", map[string]any{"robots": haRobots()})
}

// versionChanged: a settings report changed what the robot's version shows
func versionChanged(a, b map[string]string) bool {
	for _, k := range []string{"version", "os_version"} {
		if a[k] != b[k] {
			return true
		}
	}
	return false
}
