package sdkapp

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestWallyOSVersionText(t *testing.T) {
	for in, want := range map[string]string{"1.3.4": "WallyOS 1.3.4", " v1.3.4 ": "WallyOS 1.3.4", "": ""} {
		if got := wallyOSVersionText(in); got != want {
			t.Errorf("wallyOSVersionText(%q) = %q, want %q", in, got, want)
		}
	}
}

// useReports swaps in test reports and a scratch directory for wally-settings.json
func useReports(t *testing.T, reports map[string]map[string]string) {
	t.Helper()
	dir, _ := os.Getwd()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	wallyReportMu.Lock()
	saved := wallyReports
	wallyReports = reports
	wallyReportMu.Unlock()
	t.Cleanup(func() {
		os.Chdir(dir)
		wallyReportMu.Lock()
		wallyReports = saved
		wallyReportMu.Unlock()
	})
}

func TestRobotVersion(t *testing.T) {
	useReports(t, map[string]map[string]string{
		"00800581": {"version": "1.3.4", "os_version": "3.0.2.120d"},
		"0080aaaa": {"version": "1.3.3"},
	})
	if shown, internal := robotVersion("00800581"); shown != "WallyOS 1.3.4" || internal != "3.0.2.120d" {
		t.Errorf("WallyOS robot: got %q, %q", shown, internal)
	}
	setOSVersion("0080aaaa", "3.0.2.120d")
	if shown, internal := robotVersion("0080AAAA"); shown != "WallyOS 1.3.3" || internal != "3.0.2.120d" {
		t.Errorf("WallyOS robot, build read over the SDK: got %q, %q", shown, internal)
	}
	// other firmware keeps showing its own version
	setOSVersion("00e20145", "2.0.1.6091ep")
	if shown, internal := robotVersion("00e20145"); shown != "2.0.1.6091ep" || internal != "2.0.1.6091ep" {
		t.Errorf("other robot: got %q, %q", shown, internal)
	}
	if shown, _ := robotVersion("00000001"); shown != "" {
		t.Errorf("unknown robot: got %q", shown)
	}
}

func TestReportKeepsVersionLines(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	body := "version=1.3.4\nos_version=3.0.2.120d\nsomething=else\n"
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/wally_report?serial=00800581", strings.NewReader(body))
	rec := httptest.NewRecorder()
	wallyReportHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	r := wallyReport("00800581")
	if r["version"] != "1.3.4" || r["os_version"] != "3.0.2.120d" || r["something"] != "" {
		t.Fatalf("got %v", r)
	}
	if !versionChanged(nil, r) || versionChanged(r, r) {
		t.Fatal("versionChanged")
	}
}
