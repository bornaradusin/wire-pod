package wirepod_ttr

import (
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func setTests(t *testing.T, change func(*vars.TestFeatures)) {
	t.Helper()
	old := vars.Config().Tests
	vars.UpdateConfig(func(c *vars.APIConfig) { change(&c.Tests) })
	t.Cleanup(func() { vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests = old }) })
}

func TestOnlySafeAddressesAreUsed(t *testing.T) {
	for address, want := range map[string]bool{
		"https://tasks.example.com/v1": true, "http://localhost:8080/x": true, "http://127.0.0.1:1": true, "http://[::1]:1/": true,
		"http://192.168.1.5/x": false, "http://tasks.example.com": false, "ftp://localhost": false, "": false, "https://me:pw@host/": false,
	} {
		if localOrHTTPS(address) != want {
			t.Errorf("%q: want %v", address, want)
		}
	}
	if _, on := loadCalendarTaskConfig(); on || needleURL() != "" || voicePipelineSettings().endpoint != "" || followUpListeningEnabled() || llmMotionEnabled() {
		t.Fatal("test features must be off by default")
	}
}

func TestPoliteTaskPhrases(t *testing.T) {
	for _, said := range []string{"please add a task to buy milk", "can you please add a task to buy milk", "add task buy milk"} {
		if got, ok := normalizeCalendarTask(said); !ok || got != "add task buy milk" {
			t.Errorf("%q: %q %v", said, got, ok)
		}
	}
}
