package sdkapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func TestSetBotPromptHandler(t *testing.T) {
	origPath := vars.BotInfoPath
	origInfo := vars.GetBotInfo()
	t.Cleanup(func() {
		vars.BotInfoPath = origPath
		_ = vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { *b = origInfo })
	})

	vars.BotInfoPath = filepath.Join(t.TempDir(), "botSdkInfo.json")
	if err := vars.UpdateBotInfo(func(b *vars.RobotInfoStore) {
		b.Robots = []vars.BotInfoRobot{
			{Esn: "006006ca", Name: "Goober"},
		}
	}); err != nil {
		t.Fatal(err)
	}

	post := func(serial, prompt string) *httptest.ResponseRecorder {
		form := url.Values{"serial": {serial}, "prompt": {prompt}}
		req := httptest.NewRequest(http.MethodPost, "/api-sdk/set_bot_prompt", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		setBotPromptHandler(rec, req)
		return rec
	}

	if rec := post("006006ca", "You are a witty pirate."); rec.Body.String() != "success" {
		t.Fatalf("expected success, got %q", rec.Body.String())
	}
	if got := vars.GetBotAIPrompt("006006ca"); got != "You are a witty pirate." {
		t.Fatalf("unexpected stored prompt: %q", got)
	}

	recList := httptest.NewRecorder()
	activeBotsHandler(recList)
	var bots []activeBot
	if err := json.Unmarshal(recList.Body.Bytes(), &bots); err != nil {
		t.Fatal(err)
	}
	if len(bots) != 1 || bots[0].AIPrompt != "You are a witty pirate." {
		t.Fatalf("expected ai_prompt in activeBotsHandler response, got %+v", bots)
	}

	if rec := post("006006ca", ""); rec.Body.String() != "success" {
		t.Fatalf("expected clear to succeed, got %q", rec.Body.String())
	}
	if got := vars.GetBotAIPrompt("006006ca"); got != "" {
		t.Fatalf("expected cleared prompt to be empty, got %q", got)
	}

	if rec := post("deadbeef", "hi"); !strings.HasPrefix(rec.Body.String(), "error:") {
		t.Fatalf("expected error for unknown bot, got %q", rec.Body.String())
	}
}
