package sdkapp

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

type friendCall struct{ to, param string }

// useFriends: robot friends on (or off), three robots (a1, b2 named Buddy, c3), what each reported and its state,
// and a recorder for what wire-pod sends
func useFriends(t *testing.T, on bool, reports map[string]map[string]string, states map[string]haRobotState) (*[]friendCall, *sync.Mutex) {
	t.Helper()
	useReports(t, reports)
	oldCfg := vars.Config().Tests.Friends
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests.Friends = on })
	oldInfo, oldPath := vars.GetBotInfo(), vars.BotInfoPath
	vars.BotInfoPath = filepath.Join(t.TempDir(), "botSdkInfo.json")
	vars.UpdateBotInfo(func(b *vars.RobotInfoStore) {
		b.Robots = []vars.BotInfoRobot{{Esn: "a1"}, {Esn: "b2", Name: "Buddy"}, {Esn: "c3", Name: "Sparky"}}
	})
	oldSend, oldSet, oldState, oldNow := friendSendFn, friendSetFn, friendStateFn, friendNow
	var mu sync.Mutex
	calls := &[]friendCall{}
	friendSendFn = func(to, param string) error {
		mu.Lock()
		*calls = append(*calls, friendCall{to, param})
		mu.Unlock()
		return nil
	}
	friendSetFn = func(esn, key, value string) error {
		mu.Lock()
		*calls = append(*calls, friendCall{esn, "setting " + key + "=" + value})
		mu.Unlock()
		return nil
	}
	friendStateFn = func() map[string]haRobotState { return states }
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	friendNow = func() time.Time { return now }
	friendMu.Lock()
	friendSent, friendFaces, friendSetTry = map[string]time.Time{}, map[string]map[string]time.Time{}, map[string]time.Time{}
	friendMu.Unlock()
	t.Cleanup(func() {
		vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests.Friends = oldCfg })
		vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { *b = oldInfo })
		vars.BotInfoPath = oldPath
		friendSendFn, friendSetFn, friendStateFn, friendNow = oldSend, oldSet, oldState, oldNow
	})
	return calls, &mu
}

func friendReports(onFor ...string) map[string]map[string]string {
	r := map[string]map[string]string{}
	for _, esn := range []string{"a1", "b2", "c3"} {
		r[esn] = map[string]string{"features": "notify,friends", "friends": ""}
	}
	for _, esn := range onFor {
		r[esn]["friends"] = "on"
	}
	return r
}

func awake(online bool) haRobotState { return haRobotState{Online: online, Asleep: ptr(false)} }

func sortedCalls(c []friendCall) []friendCall {
	out := append([]friendCall(nil), c...)
	sort.Slice(out, func(i, j int) bool { return out[i].to+out[i].param < out[j].to+out[j].param })
	return out
}

func TestFriendMessage(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true), "c3": awake(false)}
	calls, _ := useFriends(t, true, friendReports("a1", "b2", "c3"), states)

	reply, ok := friendMessage("a1", "buddy that dinner is ready")
	if !ok || reply != "Okay! I'll tell Buddy." {
		t.Fatalf("got %q %v", reply, ok)
	}
	// a1 has no name on wire-pod (and no robot name known in this test): the others call him "my friend"
	if len(*calls) != 1 || (*calls)[0] != (friendCall{"b2", "message|my friend|dinner is ready"}) {
		t.Fatalf("sent %v", *calls)
	}

	// "tell me a joke" isn't for a robot
	if _, ok := friendMessage("a1", "me a joke"); ok {
		t.Fatal("took tell me a joke")
	}
	// a name with nothing to say
	if _, ok := friendMessage("a1", "buddy"); ok {
		t.Fatal("took a name without a message")
	}
	// Sparky is offline
	*calls = nil
	reply, ok = friendMessage("a1", "Sparky I miss you")
	if !ok || reply != "Hmm, Sparky can't hear me right now." || len(*calls) != 0 {
		t.Fatalf("got %q %v %v", reply, ok, *calls)
	}
	// everyone: only the ones that can hear it are told
	reply, ok = friendMessage("a1", "everyone good night")
	if !ok || reply != "Okay! I'll tell Buddy." || len(*calls) != 1 || (*calls)[0].to != "b2" {
		t.Fatalf("got %q %v %v", reply, ok, *calls)
	}
}

func TestFriendMessageAlone(t *testing.T) {
	calls, _ := useFriends(t, true, friendReports("a1"), map[string]haRobotState{"a1": awake(true)})
	vars.UpdateBotInfo(func(b *vars.RobotInfoStore) { b.Robots = []vars.BotInfoRobot{{Esn: "a1"}} })
	if reply, ok := friendMessage("a1", "my friend hello"); !ok || reply != "I don't have any robot friends here yet." || len(*calls) != 0 {
		t.Fatalf("got %q %v %v", reply, ok, *calls)
	}
	if _, ok := friendMessage("a1", "me a joke"); ok {
		t.Fatal("took tell me a joke")
	}
}

func TestFriendMessageOff(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true)}
	calls, _ := useFriends(t, false, friendReports(), states)
	if _, ok := friendMessage("a1", "buddy hello"); ok || len(*calls) != 0 {
		t.Fatalf("robot friends is off, but got %v %v", ok, *calls)
	}
}

func TestFriendTellOncePerGap(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true), "c3": {Online: true, Asleep: ptr(true)}}
	calls, _ := useFriends(t, true, friendReports("a1", "b2", "c3"), states)
	friendTell("bedtime", "a1", "", friendGap, friendKey("bedtime", "a1"), nil)
	friendTell("bedtime", "a1", "", friendGap, friendKey("bedtime", "a1"), nil)
	// c3 is asleep, a1 is the one it's about: only b2, and only once
	if len(*calls) != 1 || (*calls)[0].to != "b2" || !strings.HasPrefix((*calls)[0].param, "bedtime|") {
		t.Fatalf("sent %v", *calls)
	}
	// three hours later it can be told again
	later := friendNow().Add(friendGap)
	friendNow = func() time.Time { return later }
	friendTell("bedtime", "a1", "", friendGap, friendKey("bedtime", "a1"), nil)
	if len(*calls) != 2 {
		t.Fatalf("sent %v", *calls)
	}
}

func TestFriendsOnState(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true)}
	calls, mu := useFriends(t, true, friendReports("a1", "b2"), states)
	wait := func(n int) []friendCall {
		t.Helper()
		for i := 0; i < 200; i++ {
			mu.Lock()
			got := append([]friendCall(nil), *calls...)
			mu.Unlock()
			if len(got) >= n {
				return got
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("waited for %d, have %v", n, *calls)
		return nil
	}
	friendsOnState("a1", haRobotState{Asleep: ptr(true)}, haRobotState{Asleep: ptr(false)})
	if got := wait(1); !strings.HasPrefix(got[0].param, "awake|") {
		t.Fatalf("sent %v", got)
	}
	// petted, but not while being picked up
	friendsOnState("a1", haRobotState{Touched: ptr(false)}, haRobotState{Touched: ptr(true), PickedUp: ptr(true)})
	friendsOnState("a1", haRobotState{Touched: ptr(false)}, haRobotState{Touched: ptr(true)})
	if got := wait(2); !strings.HasPrefix(got[1].param, "pet|") {
		t.Fatalf("sent %v", got)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(*calls) != 2 {
		t.Fatalf("picked up counted as petting: %v", *calls)
	}
}

func TestFriendsFaceSeen(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true), "c3": awake(true)}
	calls, _ := useFriends(t, true, friendReports("a1", "b2", "c3"), states)
	friendsFaceSeen("a1", "Borna")
	if got := sortedCalls(*calls); len(got) != 2 || got[0] != (friendCall{"b2", "home|my friend|Borna"}) || got[1].to != "c3" {
		t.Fatalf("sent %v", got)
	}
	// c3 then sees Borna too: a1 saw him himself, b2 was told already
	*calls = nil
	friendsFaceSeen("c3", "borna")
	if len(*calls) != 0 {
		t.Fatalf("sent %v", *calls)
	}
	// b2 sees Kim; later a1 sees Kim: c3 hears about it again, b2 saw Kim himself
	friendsFaceSeen("b2", "Kim")
	friendMu.Lock()
	friendSent = map[string]time.Time{}
	friendMu.Unlock()
	*calls = nil
	friendsFaceSeen("a1", "Kim")
	if len(*calls) != 1 || (*calls)[0].to != "c3" {
		t.Fatalf("sent %v", *calls)
	}
}

func TestFriendsCheckSetting(t *testing.T) {
	states := map[string]haRobotState{"a1": awake(true), "b2": awake(true), "c3": awake(false)}
	calls, _ := useFriends(t, true, friendReports("b2"), states)
	friendsCheck()
	// a1 is told; b2 already has it; c3 is offline
	if got := sortedCalls(*calls); len(got) != 1 || got[0] != (friendCall{"a1", "setting friends=on"}) {
		t.Fatalf("sent %v", got)
	}
	// noted at once, so it isn't sent again
	friendsCheck()
	if len(*calls) != 1 {
		t.Fatalf("sent again: %v", *calls)
	}
	// switched off: the ones that have it on are told
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests.Friends = false })
	*calls = nil
	friendsCheck()
	if got := sortedCalls(*calls); len(got) != 2 || got[0].param != "setting friends=off" || got[1].param != "setting friends=off" {
		t.Fatalf("sent %v", got)
	}
}

func TestFriendTargets(t *testing.T) {
	useFriends(t, true, friendReports(), map[string]haRobotState{})
	for _, tc := range []struct {
		words string
		want  string
		used  int
	}{
		{"buddy hi", "b2", 1},
		{"my friend hi", "b2,c3", 2},
		{"the other robots hi", "b2,c3", 3},
		{"me a joke", "", 0},
	} {
		got, used := friendTargets("a1", strings.Fields(tc.words))
		if strings.Join(got, ",") != tc.want || used != tc.used {
			t.Fatalf("%q: got %v %d", tc.words, got, used)
		}
	}
}

func TestCleanFriendField(t *testing.T) {
	if got := cleanFriendField(" Borna|the\nbest "); got != "Borna the best" {
		t.Fatalf("got %q", got)
	}
}

func TestCutRunes(t *testing.T) {
	if got := cutRunes("héllo", 2); got != "h" {
		t.Fatalf("got %q", got)
	}
	if got := cutRunes("hello", 10); got != "hello" {
		t.Fatalf("got %q", got)
	}
}
