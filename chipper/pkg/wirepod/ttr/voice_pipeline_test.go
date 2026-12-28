package wirepod_ttr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
)

func TestVoicePipelineRoutesExplicitDeclineToNextStage(t *testing.T) {
	var mu sync.Mutex
	var stages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" {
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
