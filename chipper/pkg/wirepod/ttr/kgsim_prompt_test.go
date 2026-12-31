package wirepod_ttr

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func TestCreateAIReqPerRobotPrompt(t *testing.T) {
	origPath := vars.BotInfoPath
	origInfo := vars.GetBotInfo()
	origCfg := vars.Config()
	t.Cleanup(func() {
		vars.BotInfoPath = origPath
		_ = vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { *b = origInfo })
		vars.UpdateConfig(func(c *vars.APIConfig) { *c = origCfg })
	})

	vars.BotInfoPath = filepath.Join(t.TempDir(), "botSdkInfo.json")
	if err := vars.UpdateBotInfo(func(b *vars.RobotInfoStore) {
		b.Robots = []vars.BotInfoRobot{
			{Esn: "006006ca", Name: "Goober", AIPrompt: "You are Goober, a cheerful pirate robot."},
			{Esn: "007042eb", Name: "Sally"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	vars.UpdateConfig(func(c *vars.APIConfig) {
		c.Knowledge.Provider = "openai"
		c.Knowledge.OpenAIPrompt = "Global server personality."
		c.Knowledge.CommandsEnable = false
		c.Knowledge.SaveChat = false
	})

	reqA := CreateAIReq("hello", "006006ca", false, false)
	if len(reqA.Messages) < 2 || !strings.Contains(reqA.Messages[0].Content, "You are Goober, a cheerful pirate robot.") {
		t.Fatalf("expected custom prompt for first robot, got: %q", reqA.Messages[0].Content)
	}
	if strings.Contains(reqA.Messages[0].Content, "Global server personality.") {
		t.Fatalf("robot with custom prompt should not use global prompt")
	}

	reqB := CreateAIReq("hello", "007042eb", false, false)
	if len(reqB.Messages) < 2 || !strings.Contains(reqB.Messages[0].Content, "Global server personality.") {
		t.Fatalf("expected second robot to fall back to global prompt, got: %q", reqB.Messages[0].Content)
	}

	if err := vars.SetBotAIPrompt("006006ca", ""); err != nil {
		t.Fatal(err)
	}
	reqACleared := CreateAIReq("hello", "006006ca", false, false)
	if !strings.Contains(reqACleared.Messages[0].Content, "Global server personality.") {
		t.Fatalf("expected cleared custom prompt to fall back to global prompt, got: %q", reqACleared.Messages[0].Content)
	}
}
