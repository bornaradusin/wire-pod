package wirepod_ttr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

func TestVoicePipelineRoutesExplicitDeclineToNextStage(t *testing.T) {
	var mu sync.Mutex
	var stages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" ||
			r.Header.Get("X-Voice-Peer") != "test-peer" || r.Header.Get("X-Pipeline-Client") != "wire-pod" {
			t.Error("unexpected voice pipeline request")
		}
		var req struct {
			Stream   bool                `json:"stream"`
			Model    string              `json:"model"`
			Messages []map[string]string `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Stream || req.Model != "vector" ||
			len(req.Messages) != 1 || req.Messages[0]["content"] != "are the lights on" {
			t.Errorf("unexpected completion payload %+v, err=%v", req, err)
		}
		stage := r.Header.Get("X-Pipeline-Stage")
		mu.Lock()
		stages = append(stages, stage)
		mu.Unlock()
		if stage == "actions" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`{"model":"local-status","choices":[{"message":{"content":"The lights are on."}}]}`))
	}))
	defer server.Close()
	t.Setenv("WIREPOD_VOICE_PIPELINE_URL", server.URL)
	t.Setenv("WIREPOD_VOICE_PIPELINE_TOKEN", "test-token")
	t.Setenv("WIREPOD_VOICE_PIPELINE_IDENTITY_HEADER", "X-Voice-Peer")
	t.Setenv("WIREPOD_VOICE_PIPELINE_IDENTITY_VALUE", "test-peer")
	t.Setenv("WIREPOD_VOICE_PIPELINE_MODEL", "vector")
	t.Setenv("WIREPOD_VOICE_PIPELINE_FIXED_MODELS", "local-status")
	t.Setenv("WIREPOD_VOICE_PIPELINE_FALLBACK", "1")
	got := queryVoicePipeline(context.Background(), voicePipelineSettings(), "are the lights on", server.Client())
	if got != "The lights are on." {
		t.Fatalf("unexpected answer %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(stages, []string{"actions", "deterministic"}) {
		t.Fatalf("unexpected stage sequence %v", stages)
	}
}

func TestVoicePipelineDoesNotRetryAnUnconfirmedAction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Pipeline-Stage") != "actions" {
			t.Error("an unconfirmed action must not advance the pipeline")
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	cfg := voicePipelineConfig{
		endpoint: server.URL, model: "vector", fixedModels: []string{"local-actions"}, enableFallback: true,
	}
	if got := queryVoicePipeline(context.Background(), cfg, "switch on the lights", server.Client()); got != "" {
		t.Fatalf("unexpected answer %q", got)
	}
}

func TestLocalVoiceCommandsMatchWholeUtterances(t *testing.T) {
	reg, err := parseCommandRegistry([]byte(`{
		"schema":1,"max_utterance_chars":60,"strip_chars":".!?",
		"unknown_slash":"/[a-z]+",
		"commands":[{"id":"hello","pattern":"say hello|/hello"}],
		"surfaces":{"vector":{"hello":{"do":"reply","say":"Hello."},"unsupported":{"do":"pass"}}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	for utterance, expected := range map[string]string{
		"SAY HELLO!":          "Hello.",
		"/hello":              "Hello.",
		"could you say hello": "",
		"/other":              "",
	} {
		if got := voiceCommandReply(context.Background(), reg, voicePipelineConfig{}, "", utterance); got != expected {
			t.Errorf("%q reply %q, want %q", utterance, got, expected)
		}
	}
}

func TestSharedVoicePipelineNativeOrder(t *testing.T) {
	var mu sync.Mutex
	var stages []string
	record := func(stage string) {
		mu.Lock()
		defer mu.Unlock()
		stages = append(stages, stage)
	}
	pipeline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stage := r.Header.Get("X-Pipeline-Stage")
		if stage == "" {
			record("full")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"I can help."}}]}`))
			return
		}
		record(stage)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer pipeline.Close()
	needle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record("classifier")
		_, _ = w.Write([]byte(`{"function_calls":[],"confidence":0.95}`))
	}))
	defer needle.Close()
	t.Setenv("WIREPOD_VOICE_PIPELINE_URL", pipeline.URL)
	t.Setenv("WIREPOD_VOICE_PIPELINE_FIXED_MODELS", "fixed")
	t.Setenv("WIREPOD_VOICE_PIPELINE_FALLBACK", "1")
	t.Setenv("NEEDLE_URL", needle.URL)
	t.Setenv("NEEDLE_MISS_URL", "")
	language := vars.Config().STT.Language
	vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Language = "en-US" })
	t.Cleanup(func() { vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Language = language }) })
	intents := loadTestIntents(t, "en-US")

	check := func(text, intent string, wantStages []string) {
		t.Helper()
		stream := &classifierIntentStream{}
		req := &vtt.IntentRequest{
			Device:   "00000000",
			Stream:   stream,
			FirstReq: &pb.StreamingIntentRequest{Mode: pb.RobotMode_VOICE_COMMAND},
		}
		if !ProcessTextAll(req, text, intents, true) || len(stream.sent) != 1 ||
			stream.sent[0].GetIntentResult().GetAction() != intent || !stream.sent[0].GetIsFinal() {
			t.Fatalf("unexpected intent response %v for %q", stream.sent, text)
		}
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(stages, wantStages) {
			t.Fatalf("got stages %v, want %v", stages, wantStages)
		}
		stages = nil
	}
	check("hello", "intent_greeting_hello", []string{"actions"})
	check("how much do the rings of saturn weigh", "intent_system_noaudio", []string{"actions", "deterministic", "classifier", "full"})
}

func TestVoicePipelineRejectsProtocolHeaderOverride(t *testing.T) {
	t.Setenv("WIREPOD_VOICE_PIPELINE_URL", "https://example.test/completions")
	t.Setenv("WIREPOD_VOICE_PIPELINE_IDENTITY_HEADER", "X-Pipeline-Stage")
	t.Setenv("WIREPOD_VOICE_PIPELINE_IDENTITY_VALUE", "override")
	if cfg := voicePipelineSettings(); cfg.identityHeader != "" || cfg.identityValue != "" {
		t.Fatal("protocol header must not be used as an identity header")
	}
}
