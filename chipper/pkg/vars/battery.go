package vars

import "math"

// Battery percentage from the voltage the robot reports. When the robot says its battery is full, the
// body has switched the battery off on the charger, and the voltage it reports is the charger's supply,
// not the battery: callers show "full" with no number then (see BatteryIsFull).

// same curve as the robot page (webroot/js/app.js)
var batteryCurve = [][2]float64{{3.6, 0}, {3.7, 20}, {3.8, 40}, {3.9, 60}, {4.0, 80}, {4.1, 100}}

func BatteryPercent(v float64) int {
	if v <= batteryCurve[0][0] {
		return 0
	}
	for i := 1; i < len(batteryCurve); i++ {
		if v <= batteryCurve[i][0] {
			v0, p0 := batteryCurve[i-1][0], batteryCurve[i-1][1]
			v1, p1 := batteryCurve[i][0], batteryCurve[i][1]
			return int(math.Round(p0 + (p1-p0)*(v-v0)/(v1-v0)))
		}
	}
	return 100
}

// BatteryIsFull: the robot's battery level is BATTERY_LEVEL_FULL (3). The body only reports full after
// charging past 4.075 V plus 5 minutes, then switches the battery off until the robot leaves the charger.
func BatteryIsFull(level int32) bool {
	return level == 3
}
