package sdkapp

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// A robot's own report (wally_report) or event (wally_event) marks him online, so the robots page and Home
// Assistant don't show a robot that works fine as offline.
func TestRobotReportMarksOnline(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil { // wally_report writes ./wally-settings.json
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	oldInfo, oldPath := vars.GetBotInfo(), vars.BotInfoPath
	vars.BotInfoPath = filepath.Join(dir, "botSdkInfo.json")
	defer func() {
		vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { *b = oldInfo })
		vars.BotInfoPath = oldPath
	}()

	for _, tc := range []struct{ esn, path, body string }{
		{"0a0b0c01", "/api-sdk/wally_report", "version=1.4.5\n"},
		{"0a0b0c02", "/api-sdk/wally_event", "nothing=1\n"},
	} {
		// known robot, recorded without an address so recording him doesn't mark him seen already
		vars.UpdateBotInfo(func(b *vars.RobotInfoStore) {
			b.Robots = []vars.BotInfoRobot{{Esn: tc.esn}}
		})
		if vars.BotIsActive(tc.esn) {
			t.Fatalf("%s: online before he reported", tc.esn)
		}
		req := httptest.NewRequest(http.MethodPost, tc.path+"?serial="+tc.esn, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		if tc.path == "/api-sdk/wally_report" {
			wallyReportHandler(rec, req)
		} else {
			wallyEventHandler(rec, req)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %s answered %d", tc.esn, tc.path, rec.Code)
		}
		if !vars.BotIsActive(tc.esn) {
			t.Fatalf("%s: not online after %s", tc.esn, tc.path)
		}
	}

	// a serial that isn't one of ours doesn't count
	vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { b.Robots = nil })
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/wally_report?serial=0a0b0c99", strings.NewReader(""))
	wallyReportHandler(httptest.NewRecorder(), req)
	if vars.BotIsActive("0a0b0c99") {
		t.Fatal("an unknown robot was marked online")
	}
}
