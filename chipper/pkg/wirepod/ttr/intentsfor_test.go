package wirepod_ttr

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// the date and snake score phrases are only for robots that can show them
func TestIntentsFor(t *testing.T) {
	b, err := os.ReadFile("../../../intent-data/en-US.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []vars.JsonIntent
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	old := RobotHas
	defer func() { RobotHas = old }()
	RobotHas = func(esn, f string) bool {
		return esn == "new" && (f == "show_date" || f == "snake_best" || f == "tap_game" || f == "simon_says")
	}
	gated := 0
	for _, i := range all {
		if intentFeature[i.Name] != "" {
			gated++
		}
	}
	if n, o := len(intentsFor("new", all)), len(intentsFor("old", all)); n != len(all) || o != len(all)-gated || gated < 3 {
		t.Fatalf("new robot %d, old robot %d of %d", n, o, len(all))
	}
	// no other intent may already own one of the phrases
	owner := map[string]string{}
	for _, i := range all {
		for _, k := range i.Keyphrases {
			k = strings.ToLower(k)
			if o, ok := owner[k]; ok && o != i.Name && (intentFeature[i.Name] != "" || intentFeature[o] != "") {
				t.Errorf("%q belongs to %s and %s", k, o, i.Name)
			}
			owner[k] = i.Name
		}
	}
}

// "let's play the tap game" starts the tap game on WallyOS 1.4.7+; other robots never get it
func TestTapGamePhrase(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	old := RobotHas
	defer func() { RobotHas = old }()
	for _, c := range []struct {
		has  bool
		text string
		want string
	}{
		{true, "let's play the tap game", "intent_wally_tapgame"},
		{true, "play tap game", "intent_wally_tapgame"},
		{false, "let's play the tap game", ""},
	} {
		has := c.has
		RobotHas = func(esn, f string) bool { return has && f == "tap_game" }
		req, s := intentReq(pb.RobotMode_VOICE_COMMAND)
		ProcessTextAll(req, c.text, intents, true)
		got := ""
		if len(s.sent) == 1 {
			got = s.sent[0].IntentResult.Action
		}
		if (c.want != "" && got != c.want) || (c.want == "" && got == "intent_wally_tapgame") {
			t.Errorf("%q (tap_game %v): want %s, got %v", c.text, c.has, c.want, s.sent)
		}
	}
}
