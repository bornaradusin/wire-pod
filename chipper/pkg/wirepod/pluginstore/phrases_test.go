package pluginstore

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// realStock loads the shipped English intents, so the guard is tested against real phrases.
func realStock(t *testing.T) func() ([]vars.JsonIntent, error) {
	t.Helper()
	raw, err := os.ReadFile("../../../intent-data/en-US.json")
	if err != nil {
		t.Fatalf("read stock intents: %v", err)
	}
	var stock []vars.JsonIntent
	if err := json.Unmarshal(raw, &stock); err != nil || len(stock) < 20 {
		t.Fatalf("stock intents unusable: n=%d err=%v", len(stock), err)
	}
	return func() ([]vars.JsonIntent, error) { return stock, nil }
}

func bundleWith(t *testing.T, id, intent string, phrases ...string) []byte {
	t.Helper()
	m, err := json.Marshal(map[string]any{
		"schema": BundleSchema, "version": 1, "id": id, "name": id,
		"intents": []map[string]any{{"name": "x", "intent": intent, "utterances": phrases}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return makeZip(t, map[string]string{"manifest.json": string(m)})
}

func TestUtteranceFloor(t *testing.T) {
	for _, bad := range []string{"a", "the", " Hi ", "*", "* please", "?!", "?? !!"} {
		if err := checkUtterance(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, good := range []string{"ahoy", "zip it", "go home", "안녕", "你好"} {
		if err := checkUtterance(good); err != nil {
			t.Errorf("rejected %q: %v", good, err)
		}
	}
}

func TestInstallRefusesPhraseHijack(t *testing.T) {
	svc, mi, dir := newTestService(t, false)
	stock, _ := svc.stock()
	var victim vars.JsonIntent
	for _, si := range stock {
		if si.Name == "intent_greeting_goodmorning" {
			victim = si
		}
	}
	if len(victim.Keyphrases) == 0 {
		t.Fatal("fixture intent missing from stock data")
	}
	phrase := victim.Keyphrases[0]
	_, err := svc.ImportBundle(bundleWith(t, "thief", "intent_imperative_dance", strings.ToUpper(phrase)), true)
	if err == nil || !strings.Contains(err.Error(), "take over") {
		t.Fatalf("hijack of %q accepted, err=%v", phrase, err)
	}
	if n := len(mi.snapshot()); n != 0 {
		t.Fatalf("refused bundle left %d intents", n)
	}
	if _, err := readSavedBundle(dir, "thief"); err == nil {
		t.Fatal("refused bundle was saved to disk")
	}
	// The same phrase mapped to its own built-in intent takes nothing away.
	if _, err := svc.ImportBundle(bundleWith(t, "friend", victim.Name, phrase), false); err != nil {
		t.Fatalf("same-intent phrase refused: %v", err)
	}
}

// readSavedBundle reopens the store from disk and reads a saved bundle.
func readSavedBundle(dir, id string) ([]byte, error) {
	st, err := OpenStore(dir)
	if err != nil {
		return nil, err
	}
	return st.ReadBundle(id)
}

func TestInstallFailsClosedWithoutStockPhrases(t *testing.T) {
	svc, mi, _ := newTestService(t, false)
	svc.stock = func() ([]vars.JsonIntent, error) { return nil, errors.New("no intent data") }
	if _, err := svc.ImportBundle(bundleWith(t, "ok-pack", "intent_greeting_hello", "ahoy there"), false); err == nil {
		t.Fatal("installed without checking built-in phrases")
	}
	if len(mi.snapshot()) != 0 {
		t.Fatal("intents written despite failure")
	}
}

func TestInstallOnUnconfiguredPodSaysWhy(t *testing.T) {
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, &memIntents{})
	_, err = svc.ImportBundle(bundleWith(t, "ok-pack", "intent_greeting_hello", "ahoy there"), false)
	if err == nil || !strings.Contains(err.Error(), "finish its setup first") {
		t.Fatalf("want a setup message, got %v", err)
	}
}

func TestSystemIntentRejected(t *testing.T) {
	_, err := ParseBundle([]byte(sampleManifest("sys", 1, `, "issystem": true`)))
	if err == nil || !strings.Contains(err.Error(), "issystem") {
		t.Fatalf("issystem bundle accepted, err=%v", err)
	}
}
