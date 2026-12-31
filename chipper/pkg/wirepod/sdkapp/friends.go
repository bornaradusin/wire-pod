package sdkapp

// Robot friends (WallyOS 1.4.9, test feature, off by default, needs more testing): the robots on this wire-pod
// hear about each other. wire-pod watches what they already tell it (asleep, touched, online, people they
// recognise) and passes the news to the other robots that are awake with app intent intent_wally_friend, param
// "<kind>|<friend's name>|<detail>". "Tell <name> ..." said to one robot becomes a message for the other.
// See WallyOS docs/wirepod-interface.md, "Robot friends".

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

const (
	friendGap        = 3 * time.Hour    // the same news (kind, from, to) at most this often
	friendPetGap     = 30 * time.Minute // petting
	friendMissAfter  = 6 * time.Hour    // offline this long: his friends miss him
	friendMissUntil  = 72 * time.Hour   // after that he is probably put away for good: no more missing
	friendMissGap    = 24 * time.Hour
	friendHomeGap    = 4 * time.Hour    // a person, per receiving robot
	friendSelfSeen   = 30 * time.Minute // the receiver saw that person himself this recently: no news
	friendTick       = 30 * time.Second
	friendSettingTry = 2 * time.Minute // a robot that didn't take the friends setting is asked again after this
	friendMaxName    = 32
	friendMaxMessage = 200
)

var (
	friendMu      sync.Mutex
	friendSent    = map[string]time.Time{}            // "kind|from|to" or "home|person|to" -> when
	friendFaces   = map[string]map[string]time.Time{} // robot -> person (lower case) -> when he recognised them
	friendSetTry  = map[string]time.Time{}            // "robot=on|off" -> when that setting was last sent
	friendOnce    sync.Once
	friendNow     = time.Now
	friendSendFn  = sendFriendIntent
	friendSetFn   = sendWallySetting
	friendStateFn = haGetStates
)

func init() {
	wirepod_ttr.FriendMessage = friendMessage
}

func friendsOn() bool { return vars.Config().Tests.Friends }

func sendFriendIntent(esn, param string) error {
	robot, err := getRobot(esn)
	if err != nil {
		return err
	}
	_, err = robot.Vector.Conn.AppIntent(robot.Ctx, &vectorpb.AppIntentRequest{Intent: "intent_wally_friend", Param: param})
	return err
}

// cleanFriendField: text that can go into one field of the param (no control characters, no "|")
func cleanFriendField(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(cleanText(s), "|", " ")), " ")
}

// cutRunes shortens s to at most max bytes at a character boundary
func cutRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return strings.TrimSpace(s[:max])
}

// friendName: what the other robots call him: his name on wire-pod's robot page, else his own name ("Vector A1B2")
func friendName(esn string) string {
	for _, b := range vars.GetBotInfo().Robots {
		if strings.EqualFold(b.Esn, esn) && strings.TrimSpace(b.Name) != "" {
			if n := cutRunes(cleanFriendField(b.Name), friendMaxName); n != "" {
				return n
			}
		}
	}
	if n := cutRunes(cleanFriendField(strings.ReplaceAll(vars.RobotNameForESN(esn), "-", " ")), friendMaxName); n != "" {
		return n
	}
	return "my friend"
}

// friendReceivers: the other robots that can take news now: online, awake and with robot friends in their WallyOS
func friendReceivers(from string) []string {
	var out []string
	for esn, s := range friendStateFn() {
		if esn == from || !s.Online || (s.Asleep != nil && *s.Asleep) || !hasFeature(wallyReport(esn), "friends") {
			continue
		}
		out = append(out, esn)
	}
	sort.Strings(out)
	return out
}

// friendTell sends news about robot "from" to every receiver, at most once per gap per key; skip leaves one out
func friendTell(kind, from, detail string, gap time.Duration, keyOf func(to string) string, skip func(to string) bool) {
	if !friendsOn() {
		return
	}
	head := kind + "|" + friendName(from) + "|"
	param := head + cutRunes(detail, maxIntentParam-len(head))
	now := friendNow()
	for _, to := range friendReceivers(from) {
		if skip != nil && skip(to) {
			continue
		}
		key := keyOf(to)
		friendMu.Lock()
		last, ok := friendSent[key]
		if ok && now.Sub(last) < gap {
			friendMu.Unlock()
			continue
		}
		friendSent[key] = now
		friendMu.Unlock()
		if err := friendSendFn(to, param); err != nil {
			logger.Println("Robot friends: couldn't tell " + to + " (" + kind + "): " + err.Error())
			continue
		}
		logger.Println("Robot friends: told " + to + " " + kind + " news about " + from)
	}
}

func friendKey(kind, from string) func(to string) string {
	return func(to string) string { return kind + "|" + from + "|" + to }
}

// friendsOnState is called with every state change (haUpdateState): falling asleep, waking up, being petted
func friendsOnState(esn string, before, after haRobotState) {
	if !friendsOn() {
		return
	}
	if before.Asleep != nil && after.Asleep != nil && *before.Asleep != *after.Asleep {
		kind := "awake"
		if *after.Asleep {
			kind = "bedtime"
		}
		go friendTell(kind, esn, "", friendGap, friendKey(kind, esn), nil)
	}
	touchedNow := after.Touched != nil && *after.Touched
	touchedBefore := before.Touched != nil && *before.Touched
	pickedUp := after.PickedUp != nil && *after.PickedUp
	if touchedNow && !touchedBefore && !pickedUp {
		go friendTell("pet", esn, "", friendPetGap, friendKey("pet", esn), nil)
	}
}

// friendsFaceSeen: robot esn recognised a person (wally_event face=<name>)
func friendsFaceSeen(esn, name string) {
	name = cutRunes(cleanFriendField(name), friendMaxName)
	if name == "" || !friendsOn() {
		return
	}
	low := strings.ToLower(name)
	now := friendNow()
	friendMu.Lock()
	if friendFaces[esn] == nil {
		friendFaces[esn] = map[string]time.Time{}
	}
	friendFaces[esn][low] = now
	friendMu.Unlock()
	friendTell("home", esn, name, friendHomeGap,
		func(to string) string { return "home|" + low + "|" + to },
		func(to string) bool {
			// he saw them himself just now: nothing new to tell him
			friendMu.Lock()
			defer friendMu.Unlock()
			t, ok := friendFaces[to][low]
			return ok && now.Sub(t) < friendSelfSeen
		})
}

// friendsCheck runs every friendTick: keeps each robot's friends setting in step with the switch, and tells the
// others when a robot has been away for hours
func friendsCheck() {
	on := friendsOn()
	want := "off"
	if on {
		want = "on"
	}
	now := friendNow()
	states := friendStateFn()
	for esn, s := range states {
		rep := wallyReport(esn)
		if !hasFeature(rep, "friends") || !s.Online {
			continue
		}
		have := rep["friends"]
		if have == "" {
			have = "off"
		}
		if have == want {
			continue
		}
		friendMu.Lock()
		last, ok := friendSetTry[esn+"="+want]
		if ok && now.Sub(last) < friendSettingTry {
			friendMu.Unlock()
			continue
		}
		friendSetTry[esn+"="+want] = now
		friendMu.Unlock()
		if err := friendSetFn(esn, "friends", want); err != nil {
			logger.Println("Robot friends: couldn't set " + esn + " to " + want + ": " + err.Error())
			continue
		}
		noteWallySetting(esn, "friends", want)
	}
	if !on {
		return
	}
	for esn, s := range states {
		if s.Online {
			continue
		}
		seen, ok := vars.BotLastSeen(esn)
		if !ok {
			continue
		}
		if away := now.Sub(seen); away >= friendMissAfter && away < friendMissUntil {
			friendTell("miss", esn, "", friendMissGap, friendKey("miss", esn), nil)
		}
	}
}

func friendsStart() {
	friendOnce.Do(func() {
		go func() {
			for {
				friendsCheck()
				time.Sleep(friendTick)
			}
		}()
	})
}

// ---- "tell <name> ..." ----

// words that mean every other robot
var friendEveryone = map[string]bool{
	"my friend": true, "my friends": true, "your friend": true, "your friends": true, "my buddy": true,
	"your buddy": true, "everyone": true, "everybody": true, "the other robot": true, "the other robots": true,
}

// letters and digits only, lower case: "Wall-E" and "wall e" both become "walle"
func friendNorm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// friendTargets: the robots the first words of rest name (longest match first) and how many words that took.
// "my friend" and the like with no other robot: no robots, but the words still count
func friendTargets(from string, words []string) ([]string, int) {
	names := map[string][]string{} // normalised name -> robots
	var others []string
	for _, b := range vars.GetBotInfo().Robots {
		esn := strings.ToLower(b.Esn)
		if esn == from {
			continue
		}
		others = append(others, esn)
		for _, n := range []string{b.Name, vars.RobotNameForESN(esn), friendName(esn)} {
			if k := friendNorm(n); k != "" {
				names[k] = append(names[k], esn)
			}
		}
	}
	sort.Strings(others)
	for n := min(3, len(words)); n >= 1; n-- {
		phrase := strings.ToLower(strings.Join(words[:n], " "))
		if friendEveryone[phrase] {
			return others, n
		}
		if esns := names[friendNorm(phrase)]; len(esns) > 0 {
			return uniqueSorted(esns), n
		}
	}
	return nil, 0
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// friendMessage: "tell <name> <message>" said to robot from (wirepod_ttr.FriendMessage). rest is what came after
// "tell". handled false when no robot on this wire-pod is named, so "tell me a joke" goes on as before.
func friendMessage(from, rest string) (string, bool) {
	if !friendsOn() {
		return "", false
	}
	from = strings.ToLower(from)
	words := strings.Fields(strings.Trim(rest, " ,.!?"))
	targets, used := friendTargets(from, words)
	if used == 0 || used >= len(words) {
		return "", false
	}
	if len(targets) == 0 {
		// "tell my friend ..." with no other robot on this wire-pod
		return "I don't have any robot friends here yet.", true
	}
	msg := strings.Join(words[used:], " ")
	for _, joiner := range []string{"that ", "to say ", "i said ", "i say ", "says ", "say ", ": "} {
		if strings.HasPrefix(strings.ToLower(msg), joiner) {
			msg = msg[len(joiner):]
			break
		}
	}
	msg = cutRunes(cleanFriendField(msg), friendMaxMessage)
	if msg == "" {
		return "", false
	}
	head := "message|" + friendName(from) + "|"
	param := head + cutRunes(msg, maxIntentParam-len(head))
	states := friendStateFn()
	var told, away []string
	for _, to := range targets {
		name := friendName(to)
		if !states[to].Online || !hasFeature(wallyReport(to), "friends") {
			away = append(away, name)
			continue
		}
		if err := friendSendFn(to, param); err != nil {
			logger.Println("Robot friends: couldn't pass a message to " + to + ": " + err.Error())
			away = append(away, name)
			continue
		}
		logger.Println("Robot friends: message from " + from + " for " + to)
		told = append(told, name)
	}
	switch {
	case len(told) > 0:
		return "Okay! I'll tell " + joinNames(told) + ".", true
	case len(away) == 1:
		return "Hmm, " + away[0] + " can't hear me right now.", true
	default:
		return "Hmm, my friends can't hear me right now.", true
	}
}

func joinNames(n []string) string {
	switch len(n) {
	case 1:
		return n[0]
	case 2:
		return n[0] + " and " + n[1]
	}
	return strings.Join(n[:len(n)-1], ", ") + " and " + n[len(n)-1]
}
