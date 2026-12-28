package wirepod_ttr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

const (
	voicePipelineReplyLimit = 16 << 10
	voicePipelineTextLimit  = 400
)

var voicePipelineClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type voicePipelineConfig struct {
	endpoint       string
	token          string
	model          string
	fixedModels    []string
	enableFallback bool
}

func voicePipelineSettings() voicePipelineConfig {
	endpoint := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_URL"))
	target, err := url.Parse(endpoint)
	if err != nil || target.Host == "" || target.User != nil {
		return voicePipelineConfig{}
	}
	host := target.Hostname()
	ip := net.ParseIP(host)
	if target.Scheme != "https" && !(target.Scheme == "http" && (host == "localhost" || ip.IsLoopback())) {
		return voicePipelineConfig{}
	}
	model := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_MODEL"))
	if model == "" {
		model = "vector"
	}
	fixedModels := strings.FieldsFunc(os.Getenv("WIREPOD_VOICE_PIPELINE_FIXED_MODELS"), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	return voicePipelineConfig{
		endpoint:       endpoint,
		token:          os.Getenv("WIREPOD_VOICE_PIPELINE_TOKEN"),
		model:          model,
		fixedModels:    fixedModels,
		enableFallback: os.Getenv("WIREPOD_VOICE_PIPELINE_FALLBACK") == "1",
	}
}

func queryVoicePipeline(ctx context.Context, cfg voicePipelineConfig, text string, client *http.Client) string {
	text = strings.TrimSpace(text)
	if cfg.endpoint == "" || text == "" || len([]rune(text)) > voicePipelineTextLimit {
		return ""
	}
	payload, err := json.Marshal(map[string]any{
		"model":    cfg.model,
		"stream":   false,
		"messages": []map[string]string{{"role": "user", "content": text}},
	})
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	if len(cfg.fixedModels) != 0 {
		for _, stage := range []string{"actions", "deterministic"} {
			reply, declined := askVoicePipeline(ctx, client, cfg, stage, payload)
			if !declined {
				return reply
			}
		}
	}
	if cfg.enableFallback {
		reply, _ := askVoicePipeline(ctx, client, cfg, "", payload)
		return reply
	}
	return ""
}

func askVoicePipeline(ctx context.Context, client *http.Client, cfg voicePipelineConfig, stage string, payload []byte) (replyText string, declined bool) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pipeline-Client", "wire-pod")
	if cfg.token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.token)
	}
	if stage != "" {
		req.Header.Set("X-Pipeline-Stage", stage)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return "", true
	}
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, voicePipelineReplyLimit+1))
	if err != nil || len(raw) > voicePipelineReplyLimit {
		return "", false
	}
	var reply struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Choices) != 1 {
		return "", false
	}
	if stage != "" && !slices.Contains(cfg.fixedModels, reply.Model) {
		return "", false
	}
	speech := strings.Join(strings.Fields(removeSpecialCharacters(reply.Choices[0].Message.Content)), " ")
	runes := []rune(speech)
	if len(runes) > voicePipelineTextLimit {
		speech = string(runes[:voicePipelineTextLimit])
	}
	return speech, false
}

var voiceCommands = sync.OnceValue(func() *commandRegistry {
	path := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_COMMANDS_FILE"))
	if path == "" {
		return nil
	}
	registry, err := loadCommandRegistry(path)
	if err != nil {
		logger.Println("Could not load the voice command registry: " + err.Error())
		return nil
	}
	return registry
})

func voiceCommandReply(ctx context.Context, registry *commandRegistry, cfg voicePipelineConfig, esn, text string) string {
	if registry == nil {
		return ""
	}
	entry, found := registry.handling("vector", registry.classify(text))
	if !found {
		return ""
	}
	switch entry.Do {
	case "reply":
		return entry.Say
	case "clear":
		vars.UpdateRememberedChat(esn, func(chat *vars.RememberedChat) { chat.Chats = nil })
		return entry.Say
	case "status":
		if cfg.endpoint != "" && len(cfg.fixedModels) != 0 {
			cfg.enableFallback = false
			if reply := queryVoicePipeline(ctx, cfg, text, voicePipelineClient); reply != "" {
				return reply
			}
		}
		return "The shared voice service is unavailable."
	default:
		return ""
	}
}

func voicePipelineReply(req interface{}, esn, text string) string {
	cfg := voicePipelineSettings()
	registry := voiceCommands()
	if cfg.endpoint == "" && registry == nil {
		return ""
	}
	var ctx context.Context
	switch r := req.(type) {
	case *vtt.IntentRequest:
		ctx = r.Stream.Context()
	case *vtt.IntentGraphRequest:
		ctx = r.Stream.Context()
	case *vtt.KnowledgeGraphRequest:
		ctx = r.Stream.Context()
	default:
		return ""
	}
	if reply := voiceCommandReply(ctx, registry, cfg, esn, text); reply != "" {
		return reply
	}
	return queryVoicePipeline(ctx, cfg, text, voicePipelineClient)
}

func speakVoicePipelineReply(robot *vector.Vector, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	start := make(chan bool, 1)
	stop := make(chan bool, 1)
	BControl(robot, ctx, start, stop)
	defer func() { stop <- true }()
	select {
	case <-ctx.Done():
		return errors.New("could not acquire control for voice pipeline reply")
	case <-start:
		return DoSayText(text, robot)
	}
}
