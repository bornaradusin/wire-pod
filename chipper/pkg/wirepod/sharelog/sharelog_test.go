package sharelog

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/robotlog"
)

func TestHandler(t *testing.T) {
	robotlog.Dir = t.TempDir()
	write := func(serial, day, text string) {
		os.MkdirAll(filepath.Join(robotlog.Dir, serial), 0755)
		os.WriteFile(filepath.Join(robotlog.Dir, serial, day+".log"), []byte(text), 0644)
	}
	write("00ab12cd", "2027-01-01", "old day\n")
	write("00ab12cd", "2027-01-02", robotText+"newest day\n")
	write("00ab12ce", "2027-01-02", "other robot\n")
	logger.Println("Bot 00ab12cd Transcribed text: my secret plan")

	get := func(query string) (int, string) {
		w := httptest.NewRecorder()
		Handler(w, httptest.NewRequest("GET", "/api/share_log"+query, nil))
		if w.Code == 200 && !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
			t.Error("not a download")
		}
		return w.Code, w.Body.String()
	}
	_, all := get("")
	for _, want := range []string{"newest day", "other robot", "Transcribed text: " + hiddenSpeech, "===== Robot [ROBOT-"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing:\n%s", want, all)
		}
	}
	for _, bad := range []string{"old day", "secret plan", "00ab12c", "O'Brien"} {
		if strings.Contains(all, bad) {
			t.Errorf("%q is in the file", bad)
		}
	}
	if _, one := get("?serial=00AB12CD&day=2027-01-01&speech=1"); !strings.Contains(one, "old day") || strings.Contains(one, "other robot") || !strings.Contains(one, "secret plan") {
		t.Error("one robot's day with speech:\n" + one)
	}
	for _, q := range []string{"?serial=../..&day=2027-01-02", "?serial=00ab12cd&day=2026-01-01"} {
		if code, _ := get(q); code != 404 {
			t.Errorf("%s gave %d", q, code)
		}
	}
	// the robot's own log is untouched
	if b, _ := os.ReadFile(filepath.Join(robotlog.Dir, "00ab12cd", "2027-01-02.log")); string(b) != robotText+"newest day\n" {
		t.Error("the log itself changed")
	}
}
