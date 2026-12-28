package wirepod_ttr

import "sync/atomic"

var activityGate atomic.Pointer[func(string) bool]

// SetRobotActivityGate connects the enrolled robot's local privacy modes
// to server-initiated speech and movement.
func SetRobotActivityGate(blocked func(string) bool) {
	if blocked == nil {
		activityGate.Store(nil)
		return
	}
	activityGate.Store(&blocked)
}

func robotActivityBlocked(serial string) bool {
	gate := activityGate.Load()
	return gate != nil && (*gate)(serial)
}
