package wirepod_ttr

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func loadEnglishIntents(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile("../../../intent-data/en-US.json")
	if err != nil {
		t.Fatal(err)
	}
	var all []vars.JsonIntent
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	old := vars.IntentList
	vars.IntentList = all
	t.Cleanup(func() { vars.IntentList = old })
}

// MatchOnly finds what robots would get, and stockMatch keeps the old order: a whole-sentence phrase anywhere
// in the list beats a phrase inside the sentence that comes earlier in the list
func TestMatchOnly(t *testing.T) {
	loadEnglishIntents(t)
	for text, want := range map[string]MatchKind{
		"What time is it?":              MatchExact,
		"  good morning. ":              MatchExact,
		"hey vector what time is it":    MatchPartial,
		"the cat is asleep on the sofa": MatchPartial, // today's matching finds "sleep" inside "asleep"
		"don't dance":                   MatchNone,    // says not to
		"never go to sleep":             MatchNone,
		"please don't take a picture":   MatchNone,
		"oh never mind":                 MatchPartial, // the phrase says "never" itself
		"no don't":                      MatchExact,
		"hiya wally":                    MatchExact, // the name doesn't count
		"wally":                         MatchNone,
		"":                              MatchNone,
		"we need to buy milk later":     MatchNone,
	} {
		if got := MatchOnly(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
	// the whole-sentence pass runs over every intent before the inside-the-sentence pass
	intents := []vars.JsonIntent{
		{Name: "a", Keyphrases: []string{"time"}},
		{Name: "b", Keyphrases: []string{"what time is it"}},
	}
	if m, ok := stockMatch("what time is it", intents, strings.ToLower, false, false); !ok || m.intent != "b" || !m.exact {
		t.Fatalf("exact first: %+v", m)
	}
	if m, ok := stockMatch("the time please", intents, strings.ToLower, false, false); !ok || m.intent != "a" || m.exact {
		t.Fatalf("partial: %+v", m)
	}
	intents[0].RequireExactMatch = true
	if _, ok := stockMatch("the time please", intents, strings.ToLower, false, false); ok {
		t.Fatal("an exact-only phrase must not match inside a sentence")
	}
}

func TestMatchOnlyCustom(t *testing.T) {
	loadEnglishIntents(t)
	c := vars.CustomIntent{Name: "lamp", Description: "d", Intent: "intent_greeting_hello", Utterances: []string{"Lamp On"}}
	if !customUtteranceMatches(c, c.Utterances[0], "turn the lamp on please") {
		t.Fatal("custom sentence inside the request")
	}
	sys := vars.CustomIntent{IsSystemIntent: true}
	if !customUtteranceMatches(sys, "*", "anything") {
		t.Fatal("a system intent's * takes anything")
	}
}
