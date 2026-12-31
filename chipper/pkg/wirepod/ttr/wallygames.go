package wirepod_ttr

import (
	"regexp"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// WallyOS 1.4.8: "Okay, I won't" and Simon says (see WallyOS docs/wirepod-interface.md)

// ---- "don't dance" -> he nods and says "Okay!" ----

var dontStart = regexp.MustCompile(`^(?:please\s+)?(?:don'?t|dont|do not|never)\s+(?:ever\s+)?(.+)$`)

// okayWontRest: for "don't dance" / "please never go to sleep", the part after the "don't" ("dance"), when that part
// is one of his commands on its own. A question ("don't you like me?") or anything he has no command for gives "".
func okayWontRest(voiceText string, intents []vars.JsonIntent) string {
	text := strings.ReplaceAll(voiceText, "’", "'")
	if bare := withoutRobotName(text); bare != "" {
		text = bare
	}
	m := dontStart.FindStringSubmatch(strings.Trim(text, " ,.!?"))
	if m == nil {
		return ""
	}
	rest := strings.Trim(m[1], " ,.!?")
	for _, w := range []string{"you ", "i ", "we ", "they ", "he ", "she ", "it ", "worry", "mind", "know", "care"} {
		if strings.HasPrefix(rest+" ", w) {
			return ""
		}
	}
	if saysNot(rest) {
		return ""
	}
	if _, ok := stockMatch(rest, intents, strings.ToLower, false, false); !ok {
		return ""
	}
	return rest
}

// ---- Simon says (game mode, while his game listens) ----

type simonMove struct {
	name    string
	phrases []string
}

// longer phrases first where one holds another ("turn around" before "turn")
var simonMoves = []simonMove{
	{"spin", []string{"spin around", "do a spin", "spin", "twirl"}},
	{"turn", []string{"turn around", "turn round", "turn back", "turn"}},
	{"look_up", []string{"look up", "look at the ceiling", "look at the sky", "head up"}},
	{"look_down", []string{"look down", "look at the floor", "look at the ground", "head down"}},
	{"arms_down", []string{"arms down", "put your arms down", "lower your arms", "lift down", "hands down", "put your hands down", "lower your lift"}},
	{"arms_up", []string{"arms up", "lift your arms", "raise your arms", "put your arms up", "hands up", "put your hands up", "raise your hands", "lift up", "raise your lift", "lift your lift"}},
	{"dance", []string{"dance", "boogie", "show me your moves"}},
	{"sneeze", []string{"sneeze", "achoo"}},
	{"laugh", []string{"laugh", "giggle"}},
	{"yawn", []string{"yawn", "go to sleep", "sleep", "be sleepy"}},
	{"hello", []string{"say hello", "say hi", "wave", "hello", "greet me"}},
	{"nod", []string{"nod", "say yes"}},
}

var simonSaid = regexp.MustCompile(`\b(?:simon|simone|simons|cimon|simon's|seymour|simen)\s*(?:says|said|say|sez|sas|is)\b`)

// simonAnswer: what to send for an answer in his Simon says game: "yes:turn" for "Simon says turn around",
// "no:turn" for just "turn around", "" when no move is in it.
func simonAnswer(voiceText string) string {
	text := normalizeAnswer(strings.ToLower(strings.ReplaceAll(voiceText, "’", "'")))
	said := simonSaid.MatchString(text)
	rest := " " + simonSaid.ReplaceAllString(text, " ") + " "
	for _, m := range simonMoves {
		for _, p := range m.phrases {
			if strings.Contains(rest, " "+p+" ") {
				if said {
					return "yes:" + m.name
				}
				return "no:" + m.name
			}
		}
	}
	return ""
}

// simonStage: in game mode, an answer to his Simon says game. true: answered.
func simonStage(req interface{}, voiceText, botSerial string) bool {
	if !RobotHas(botSerial, "simon_says") {
		return false
	}
	move := simonAnswer(voiceText)
	if move == "" {
		return false
	}
	logger.Println("Bot " + botSerial + " Simon says answer: " + move)
	_, _ = IntentPass(req, "intent_wally_simon_move", voiceText, map[string]string{"move": move}, true)
	return true
}

// ---- robot friends (WallyOS 1.4.9, test feature): "tell my friend I love you" ----

// FriendMessage passes a message to another robot on this wire-pod (set by sdkapp): rest is what came after
// "tell"; handled false when rest doesn't start with a robot's name
var FriendMessage = func(fromESN, rest string) (reply string, handled bool) { return "", false }

var friendTellStart = regexp.MustCompile(`^(?:please\s+)?(?:(?:can|could|would|will)\s+you\s+)?(?:please\s+)?(?:tell|send a message to|give a message to|pass a message to)\s+(.+)$`)

// friendStage: "tell <robot> <message>" while robot friends is on. true: answered.
func friendStage(req interface{}, voiceText, botSerial string) bool {
	if !vars.Config().Tests.Friends {
		return false
	}
	m := friendTellStart.FindStringSubmatch(strings.Trim(strings.ReplaceAll(voiceText, "’", "'"), " ,.!?"))
	if m == nil {
		return false
	}
	reply, handled := FriendMessage(botSerial, m[1])
	if !handled {
		return false
	}
	logger.Println("Bot " + botSerial + " robot friends message")
	speakLocalReply(req, voiceText, botSerial, reply)
	return true
}

// okayStage: "don't dance" when nothing else took the sentence. true: answered.
func okayStage(req interface{}, voiceText, botSerial string, intents []vars.JsonIntent) bool {
	if !notCheck || !RobotHas(botSerial, "okay_wont") || !saysNot(voiceText) {
		return false
	}
	rest := okayWontRest(voiceText, intents)
	if rest == "" {
		return false
	}
	logger.Println("Bot " + botSerial + " told not to (" + rest + "): intent_wally_okay")
	_, _ = IntentPass(req, "intent_wally_okay", voiceText, nil, false)
	return true
}
