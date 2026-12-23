package sdkapp

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseCPUTemp(t *testing.T) {
	for in, want := range map[string]float64{"52": 52, "51.86": 51.9, " 70 ": 70, "-5": -5} {
		if got, ok := parseCPUTemp(in); !ok || got != want {
			t.Errorf("parseCPUTemp(%q) = %v, %v; want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "hot", "NaN", "-40", "150", "900"} {
		if _, ok := parseCPUTemp(bad); ok {
			t.Errorf("parseCPUTemp(%q) accepted", bad)
		}
	}
}

func TestCPUTempInState(t *testing.T) {
	haUpdateState("0080dddd", func(s *haRobotState) { s.CPUTemperatureC = ptr(50.0) })
	haStateMu.Lock()
	noHead, _ := json.Marshal(haStates["0080dddd"])
	haStateMu.Unlock()
	if strings.Contains(string(noHead), "head_temperature_c") {
		t.Fatalf("head temperature listed for a robot that didn't report it: %s", noHead)
	}
	haUpdateState("0080cccc", func(s *haRobotState) {
		s.CPUTemperatureC = ptr(55.5)
		s.TemperatureC = ptr(31.0)
		s.HeadTemperatureC = ptr(40.0)
	})
	haStateMu.Lock()
	b, _ := json.Marshal(haStates["0080cccc"])
	haStateMu.Unlock()
	if !strings.Contains(string(b), `"cpu_temperature_c":55.5`) || !strings.Contains(string(b), `"temperature_c":31`) ||
		!strings.Contains(string(b), `"head_temperature_c":40`) {
		t.Fatalf("got %s", b)
	}
}

func TestRobotTempsHandler(t *testing.T) {
	haUpdateState("0080eeee", func(s *haRobotState) { s.TemperatureC = ptr(30.0); s.CPUTemperatureC = ptr(60.0) })
	rec := httptest.NewRecorder()
	robotTempsHandler(rec, httptest.NewRequest("GET", "/api-sdk/robot_temps?serial=0080EEEE", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `{"battery_c":30,"cpu_c":60,"head_c":null}` {
		t.Fatalf("got %s", got)
	}
}
