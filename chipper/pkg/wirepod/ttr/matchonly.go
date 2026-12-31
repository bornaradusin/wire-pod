package wirepod_ttr

import (
	"regexp"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// the matching steps on their own, without answering the robot, so the performance test can time them
// without moving a robot, running a script or calling a server.

type stockHit struct {
	intent string
	phrase string
	exact  bool
}

// stockMatch: a built-in phrase that is the whole sentence first, then one inside the sentence.
// voiceText is already lower case and trimmed. It only looks; ProcessTextAll acts on what it finds.
func stockMatch(voiceText string, intents []vars.JsonIntent, phrase func(string) string, gameMode, pendingFollowUp bool) (stockHit, bool) {
	// "hiya wally" is "hiya": the robot's name doesn't change what's asked
	bare := withoutRobotName(voiceText)
	for _, b := range intents {
		if suppressStockFollowUpIntent(b.Name, pendingFollowUp) {
			continue
		}
		for _, c := range b.Keyphrases {
			if p := phrase(c); voiceText == p || (bare != "" && bare == p) {
				return stockHit{b.Name, c, true}, true
			}
		}
	}
	// "don't go to sleep" mustn't find "go to sleep": a sentence that says not to only matches a phrase that
	// says not to itself ("never mind"), or as the whole sentence (above)
	neg := notCheck && !gameMode && saysNot(voiceText)
	for _, b := range intents {
		if suppressStockFollowUpIntent(b.Name, pendingFollowUp) {
			continue
		}
		for _, c := range b.Keyphrases {
			if p := phrase(c); p != "" && strings.Contains(voiceText, p) && (!neg || saysNot(p)) && !b.RequireExactMatch && (gameMode || !partOfLongerRequest(voiceText, strings.ToLower(c))) {
				return stockHit{b.Name, c, false}, true
			}
		}
	}
	return stockHit{}, false
}

var robotNames = regexp.MustCompile(`\b(vector|wally|wall[ -]e)\b`)

// withoutRobotName: the sentence without the robot's name ("" when the name isn't in it, or is all there is)
func withoutRobotName(text string) string {
	names := robotNames
	if n := strings.ToLower(strings.TrimSpace(vars.Config().Knowledge.RobotName)); n != "" {
		if re, err := regexp.Compile(`\b(vector|wally|wall[ -]e|` + regexp.QuoteMeta(n) + `)\b`); err == nil {
			names = re
		}
	}
	if !names.MatchString(text) {
		return ""
	}
	return strings.Trim(strings.Join(strings.Fields(names.ReplaceAllString(text, " ")), " "), " ,.!?")
}

var notCheck = true // only the matching score test turns it off, to compare with before

var notWords = regexp.MustCompile(`\b(not|never|cannot|dont|doesnt|didnt|wont|cant|shouldnt|mustnt|isnt|arent|wasnt|werent)\b|n't\b`)

// saysNot: the sentence says not to do something ("don't", "never", "not")
func saysNot(text string) bool {
	return notWords.MatchString(strings.ReplaceAll(strings.ToLower(text), "’", "'"))
}

// customUtteranceMatches: a custom command's sentence is in what was said (system intents can take anything with "*")
func customUtteranceMatches(c vars.CustomIntent, utterance, voiceText string) bool {
	seekText := strings.ToLower(strings.TrimSpace(utterance))
	return (c.IsSystemIntent && strings.HasPrefix(seekText, "*")) || strings.Contains(voiceText, seekText)
}

// MatchKind says which step would take a sentence.
type MatchKind int

const (
	MatchNone    MatchKind = iota // nothing local: the AI or "I don't understand"
	MatchExact                    // a built-in phrase is the whole sentence
	MatchPartial                  // a built-in phrase is inside the sentence
	MatchCustom                   // a custom command
)

// MatchOnly says what would take a sentence, as ProcessTextAll checks custom commands and built-in phrases,
// but does nothing with it. Reminders, alarms, plugins and the optional classifier aren't checked:
// they can call servers or change things, and the test must not.
func MatchOnly(text string) MatchKind {
	k, _ := MatchOnlyIntent(text)
	return k
}

// MatchOnlyIntent is MatchOnly that also names the built-in command found (empty for custom commands)
func MatchOnlyIntent(text string) (MatchKind, string) {
	voiceText := strings.Trim(strings.TrimSpace(strings.ToLower(text)), " .,!?")
	if voiceText == "" {
		return MatchNone, ""
	}
	if vars.CustomIntentsExist() {
		for _, c := range vars.GetCustomIntents() {
			for _, v := range c.Utterances {
				if !c.IsSystemIntent && customUtteranceMatches(c, v, voiceText) {
					return MatchCustom, ""
				}
			}
		}
	}
	if m, ok := stockMatch(voiceText, intentsFor("", vars.IntentList), strings.ToLower, false, false); ok {
		if m.exact {
			return MatchExact, m.intent
		}
		return MatchPartial, m.intent
	}
	return MatchNone, ""
}

// ClassifierOn: the optional intent classifier (Test features) is set up
func ClassifierOn() bool {
	return needleURL() != ""
}
