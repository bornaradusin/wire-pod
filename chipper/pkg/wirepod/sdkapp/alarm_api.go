package sdkapp

import (
	"errors"
	"strings"
)

// QuietModeAvailable reports whether the optional Quiet manager is configured.
func QuietModeAvailable() bool { return quietModeConfigured() }

// QuietEnabled reports whether quiet mode is switched on for serial. The alarm system reads it to
// decide whether an alarm may sound.
func QuietEnabled(serial string) bool {
	if !quietModeConfigured() {
		return false
	}
	st := defaultQuietMgr.statusFor(strings.TrimSpace(serial))
	return st.Enabled || st.PendingRestore || st.HoldingReserve
}

// SetQuietEnabled switches quiet mode on or off for serial through the same manager the web API
// uses, and returns only once the manager reports the requested state.
func SetQuietEnabled(serial string, enable bool) error {
	if !quietModeConfigured() {
		return errors.New("Quiet mode is disabled")
	}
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
		// Enabled is false but the robot is still muted or its volume restore is pending (it was
		// offline): ringing now would be silent while the alarm believes quiet mode is lifted.
		return errors.New("quiet mode is off but the robot's volume is not restored yet")
	}
	return nil
}
