package wirepod_ttr

import (
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
)

// WallyOS 1.4.8: "don't dance" -> intent_wally_okay, only for robots with okay_wont; everything else unchanged
func TestOkayWont(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	old := RobotHas
	defer func() { RobotHas = old }()
	for _, c := range []struct {
		has  bool
		text string
		want string // "" = anything but intent_wally_okay
	}{
		{true, "don't dance", "intent_wally_okay"},
		{true, "Wally, don't go to sleep!", "intent_wally_okay"},
		{true, "please never sing a song", "intent_wally_okay"},
		{true, "do not come here", "intent_wally_okay"},
		{true, "don’t dance", "intent_wally_okay"},
		{false, "don't dance", ""},
		{true, "never mind", "intent_imperative_apologize"},
		{true, "don't worry", ""},
		{true, "don't you like me", ""},
		{true, "dance", "intent_imperative_dance"},
		{true, "i don't want to dance", ""},
	} {
		has := c.has
		RobotHas = func(esn, f string) bool { return has && f == "okay_wont" }
		req, s := intentReq(pb.RobotMode_VOICE_COMMAND)
		ProcessTextAll(req, c.text, intents, true)
		got := ""
		if len(s.sent) == 1 {
			got = s.sent[0].IntentResult.Action
		}
		if (c.want != "" && got != c.want) || (c.want == "" && got == "intent_wally_okay") {
			t.Errorf("%q (okay_wont %v): want %q, got %q", c.text, c.has, c.want, got)
		}
	}
}

func TestSimonAnswer(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"Simon says turn around", "yes:turn"},
		{"simon says, spin!", "yes:spin"},
		{"Simon said look up.", "yes:look_up"},
		{"simon says put your hands up", "yes:arms_up"},
		{"simon says arms down", "yes:arms_down"},
		{"Simon says dance", "yes:dance"},
		{"turn around", "no:turn"},
		{"look down", "no:look_down"},
		{"wave", "no:hello"},
		{"Simon says", ""},
		{"yes", ""},
		{"bless you", ""},
		{"stop", ""},
		{"simone says sneeze", "yes:sneeze"},
	} {
		if got := simonAnswer(c.text); got != c.want {
			t.Errorf("%q: want %q, got %q", c.text, c.want, got)
		}
	}
}

// in game mode the Simon says answer comes first (before "turn around" as a command), only for robots with simon_says
func TestSimonGameMode(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	old := RobotHas
	defer func() { RobotHas = old }()
	for _, c := range []struct {
		has  bool
		mode pb.RobotMode
		text string
		want string
		move string
	}{
		{true, pb.RobotMode_GAME, "simon says turn around", "intent_wally_simon_move", "yes:turn"},
		{true, pb.RobotMode_GAME, "spin", "intent_wally_simon_move", "no:spin"},
		{false, pb.RobotMode_GAME, "simon says turn around", "", ""},
		{true, pb.RobotMode_VOICE_COMMAND, "let's play simon says", "intent_wally_simonsays", ""},
		{false, pb.RobotMode_VOICE_COMMAND, "let's play simon says", "", ""},
		{true, pb.RobotMode_GAME, "bless you", "intent_wally_blessyou", ""},
	} {
		has := c.has
		RobotHas = func(esn, f string) bool { return has && f == "simon_says" }
		req, s := intentReq(c.mode)
		ProcessTextAll(req, c.text, intents, true)
		got, move := "", ""
		if len(s.sent) == 1 {
			got = s.sent[0].IntentResult.Action
			move = s.sent[0].IntentResult.Parameters["move"]
		}
		if c.want == "" {
			if got == "intent_wally_simon_move" || got == "intent_wally_simonsays" {
				t.Errorf("%q (simon_says %v): got %q", c.text, c.has, got)
			}
			continue
		}
		if got != c.want || move != c.move {
			t.Errorf("%q (simon_says %v): want %s %q, got %s %q", c.text, c.has, c.want, c.move, got, move)
		}
	}
}

func TestFriendTellStart(t *testing.T) {
	for in, want := range map[string]string{
		"tell buddy i love you":                       "buddy i love you",
		"please tell my friend dinner is ready":       "my friend dinner is ready",
		"can you tell sparky good night":              "sparky good night",
		"could you please send a message to buddy hi": "buddy hi",
		"tell me a joke":                              "me a joke",
		"what did you tell buddy":                     "",
	} {
		m := friendTellStart.FindStringSubmatch(in)
		got := ""
		if m != nil {
			got = m[1]
		}
		if got != want {
			t.Fatalf("%q: got %q", in, got)
		}
	}
}
