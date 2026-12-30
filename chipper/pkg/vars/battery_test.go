package vars

import "testing"

func TestBatteryPercent(t *testing.T) {
	cases := map[float64]int{3.0: 0, 3.56: 0, 3.6: 0, 3.65: 10, 3.8: 40, 4.05: 90, 4.1: 100, 4.3: 100}
	for v, want := range cases {
		if got := BatteryPercent(v); got != want {
			t.Errorf("BatteryPercent(%v) = %d, want %d", v, got, want)
		}
	}
}

func TestBatteryIsFull(t *testing.T) {
	for level, want := range map[int32]bool{0: false, 1: false, 2: false, 3: true} {
		if got := BatteryIsFull(level); got != want {
			t.Errorf("BatteryIsFull(%d) = %v, want %v", level, got, want)
		}
	}
}
