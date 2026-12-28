package wirepod_ttr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

// fakeIntentStream records the intent sent back to the robot.
type fakeIntentStream struct {
	pb.ChipperGrpc_StreamingIntentServer
	sent []*pb.IntentResponse
}

func (f *fakeIntentStream) Send(r *pb.IntentResponse) error {
	f.sent = append(f.sent, r)
	return nil
}

func loadTestIntents(t *testing.T, lang string) []vars.JsonIntent {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "intent-data", lang+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var intents []vars.JsonIntent
	if err := json.Unmarshal(raw, &intents); err != nil {
		t.Fatalf("%s: %v", lang, err)
	}
	return intents
}

func intentReq(mode pb.RobotMode) (*vtt.IntentRequest, *fakeIntentStream) {
	s := &fakeIntentStream{}
	return &vtt.IntentRequest{
		Device:   "00000000",
		Stream:   s,
		FirstReq: &pb.StreamingIntentRequest{DeviceId: "00000000", Mode: mode},
	}, s
}

func TestIsGameMode(t *testing.T) {
	game, _ := intentReq(pb.RobotMode_GAME)
	voice, _ := intentReq(pb.RobotMode_VOICE_COMMAND)
	if !IsGameMode(game) || IsGameMode(voice) {
		t.Fatal("intent request mode not detected")
	}
	if IsGameMode(&vtt.IntentRequest{}) || IsGameMode((*vtt.IntentRequest)(nil)) || IsGameMode(&vtt.KnowledgeGraphRequest{}) {
		t.Fatal("request without a game mode reported as game mode")
	}
	ig := &vtt.IntentGraphRequest{FirstReq: &pb.StreamingIntentGraphRequest{Mode: pb.RobotMode_GAME}}
	if !IsGameMode(ig) {
		t.Fatal("intent graph request mode not detected")
	}
}

func TestNormalizeAnswer(t *testing.T) {
	for in, want := range map[string]string{
		"no, thank you":   "no thank you",
		"yeah.":           "yeah",
		"don’t":           "don't",
		"¡sí, por favor!": "sí por favor",
		"好的。":             "好的",
		"  yes   please ": "yes please",
	} {
		if got := normalizeAnswer(in); got != want {
			t.Errorf("normalizeAnswer(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGameModeAnswers(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	cases := []struct {
		text   string
		intent string // "" = nothing matched
	}{
		{"Yeah.", "intent_imperative_affirmative"},
		{"Yep", "intent_imperative_affirmative"},
		{"Yes, please.", "intent_imperative_affirmative"},
		{"Please.", "intent_imperative_affirmative"},
		{"Read it.", "intent_imperative_affirmative"},
		{"Go ahead.", "intent_imperative_affirmative"},
		{"Sure.", "intent_imperative_affirmative"},
		{"Yes", "intent_imperative_affirmative"},
		{"No.", "intent_imperative_negative"},
		{"Nope.", "intent_imperative_negative"},
		{"No, thank you.", "intent_imperative_negative"},
		{"No thanks", "intent_imperative_negative"},
		{"Don’t.", "intent_imperative_negative"},
		{"Hit", "intent_blackjack_hit"},
		{"what is the meaning of life", ""},
	}
	for _, c := range cases {
		req, s := intentReq(pb.RobotMode_GAME)
		matched := ProcessTextAll(req, c.text, intents, true)
		if c.intent == "" {
			if matched || len(s.sent) != 0 {
				t.Errorf("%q: expected no match, got %v", c.text, s.sent)
			}
			continue
		}
		if !matched || len(s.sent) != 1 || s.sent[0].IntentResult.Action != c.intent {
			t.Errorf("%q: want %s, got matched=%v %v", c.text, c.intent, matched, s.sent)
		}
	}
}

// Name capture ("my name is ...") must keep working in game mode.
func TestGameModeNameCapture(t *testing.T) {
	req, s := intentReq(pb.RobotMode_GAME)
	if !ProcessTextAll(req, "My name is Bob.", loadTestIntents(t, "en-US"), true) || len(s.sent) != 1 {
		t.Fatal("name not matched in game mode")
	}
	r := s.sent[0].IntentResult
	if r.Action != "intent_names_username_extend" || r.Parameters["username"] != "bob" {
		t.Fatalf("got %s %v", r.Action, r.Parameters)
	}
}

func TestGameModeUnmatchedNotRedirected(t *testing.T) {
	req, s := intentReq(pb.RobotMode_GAME)
	IntentPass(req, "intent_system_unmatched", "hmm", map[string]string{}, false)
	if len(s.sent) != 1 || s.sent[0].IntentResult.Action != "intent_system_unmatched" {
		t.Fatalf("got %v", s.sent)
	}
}

// The new yes/no phrases are exact-only, unique within each language, and every phrase maps to
// a single intent, so they cannot take over existing commands.
func TestYesNoPhrases(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "intent-data", "*.json"))
	if len(files) == 0 {
		t.Fatal("no intent data")
	}
	for _, f := range files {
		lang := strings.TrimSuffix(filepath.Base(f), ".json")
		owner := map[string]string{}
		yes, no := 0, 0
		for _, in := range loadTestIntents(t, lang) {
			for _, k := range in.Keyphrases {
				k = strings.ToLower(k)
				if o, ok := owner[k]; ok && o != in.Name && (in.Name == "intent_imperative_affirmative" || in.Name == "intent_imperative_negative") {
					t.Errorf("%s: %q is both %s and %s", lang, k, o, in.Name)
				}
				if _, ok := owner[k]; !ok {
					owner[k] = in.Name
				}
			}
			switch in.Name {
			case "intent_imperative_affirmative":
				yes++
			case "intent_imperative_negative":
				no++
			}
		}
		if yes != 2 || no != 2 {
			t.Errorf("%s: want 2 affirmative and 2 negative entries, got %d and %d", lang, yes, no)
		}
	}
}

// WallyOS 1.3.5 phrases: voice commands, and the answers he listens for after a sneeze or hiccups (game mode)
func TestWally135Phrases(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	cases := []struct {
		mode   pb.RobotMode
		text   string
		intent string
	}{
		{pb.RobotMode_VOICE_COMMAND, "let's play hide and seek", "intent_wally_hideandseek"},
		{pb.RobotMode_VOICE_COMMAND, "cheer for me", "intent_wally_cheer"},
		{pb.RobotMode_VOICE_COMMAND, "it's my birthday", "intent_wally_birthday"},
		{pb.RobotMode_VOICE_COMMAND, "freeze", "intent_wally_freeze"},
		{pb.RobotMode_VOICE_COMMAND, "give me a kiss", "intent_wally_kiss"},
		{pb.RobotMode_VOICE_COMMAND, "what's your birthday", "intent_character_age"},
		{pb.RobotMode_VOICE_COMMAND, "fire truck", "intent_wally_firetruck"},
		{pb.RobotMode_VOICE_COMMAND, "be a fire truck", "intent_wally_firetruck"},
		{pb.RobotMode_VOICE_COMMAND, "be a dog", "intent_wally_dog"},
		{pb.RobotMode_VOICE_COMMAND, "meow", "intent_wally_cat"},
		{pb.RobotMode_VOICE_COMMAND, "do an animal", "intent_wally_animal"},
		{pb.RobotMode_VOICE_COMMAND, "let's work out", "intent_wally_workout"},
		{pb.RobotMode_VOICE_COMMAND, "are you hungry", "intent_wally_snack"},
		{pb.RobotMode_VOICE_COMMAND, "how does the wild west sound", "intent_wally_wildwest"},
		{pb.RobotMode_VOICE_COMMAND, "do the wild west", "intent_wally_wildwest"},
		{pb.RobotMode_VOICE_COMMAND, "whistle like a cowboy", "intent_wally_wildwest"},
		{pb.RobotMode_VOICE_COMMAND, "how does formula one sound", "intent_wally_f1"},
		{pb.RobotMode_VOICE_COMMAND, "what does formula 1 sound like", "intent_wally_f1"},
		{pb.RobotMode_VOICE_COMMAND, "how bad are you", "intent_wally_howbad"},
		{pb.RobotMode_VOICE_COMMAND, "how bad can you be", "intent_wally_howbad"},
		{pb.RobotMode_GAME, "Bless you!", "intent_wally_blessyou"},
		{pb.RobotMode_GAME, "Gesundheit.", "intent_wally_blessyou"},
		{pb.RobotMode_GAME, "Boo!", "intent_wally_boo"},
	}
	for _, c := range cases {
		req, s := intentReq(c.mode)
		matched := ProcessTextAll(req, c.text, intents, true)
		if !matched || len(s.sent) != 1 || s.sent[0].IntentResult.Action != c.intent {
			t.Errorf("%q: want %s, got matched=%v %v", c.text, c.intent, matched, s.sent)
		}
	}
}

func TestSystemDoesNotTriggerFistBump(t *testing.T) {
	intents := loadTestIntents(t, "en-US")
	for _, phrase := range []string{"system", "what system are you running"} {
		req, stream := intentReq(pb.RobotMode_VOICE_COMMAND)
		ProcessTextAll(req, phrase, intents, true)
		for _, reply := range stream.sent {
			if reply.GetIntentResult().GetAction() == "intent_play_fistbump" {
				t.Errorf("%q triggered a fist bump", phrase)
			}
		}
	}
	req, stream := intentReq(pb.RobotMode_VOICE_COMMAND)
	if !ProcessTextAll(req, "fistbump", intents, true) || len(stream.sent) != 1 ||
		stream.sent[0].GetIntentResult().GetAction() != "intent_play_fistbump" {
		t.Fatal("explicit fist-bump command was lost")
	}
}
