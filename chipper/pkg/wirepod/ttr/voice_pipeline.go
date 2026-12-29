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
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
	"github.com/sashabaranov/go-openai"
	"golang.org/x/net/http/httpguts"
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
	endpoint        string
	token           string
	model           string
	identityHeader  string
	identityValue   string
	fixedModels     []string
	enableFallback  bool
	requireFallback bool
}

func voiceServiceEndpoint(endpoint string) bool {
	target, err := url.Parse(endpoint)
	if err != nil || target.Hostname() == "" || target.User != nil || target.Fragment != "" {
		return false
	}
	host := target.Hostname()
	return target.Scheme == "https" ||
		(target.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback()))
}

func voicePipelineSettings() voicePipelineConfig {
	endpoint := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_URL"))
	if !voiceServiceEndpoint(endpoint) {
		return voicePipelineConfig{}
	}
	model := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_MODEL"))
	if model == "" {
		model = "vector"
	}
	header := http.CanonicalHeaderKey(strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_IDENTITY_HEADER")))
	value := strings.TrimSpace(os.Getenv("WIREPOD_VOICE_PIPELINE_IDENTITY_VALUE"))
	if !strings.HasPrefix(header, "X-") || strings.HasPrefix(header, "X-Pipeline-") ||
		strings.HasPrefix(header, "X-Forwarded-") ||
		!httpguts.ValidHeaderFieldName(header) || !httpguts.ValidHeaderFieldValue(value) {
		header, value = "", ""
	}
	return voicePipelineConfig{
		endpoint:       endpoint,
		token:          os.Getenv("WIREPOD_VOICE_PIPELINE_TOKEN"),
		model:          model,
		identityHeader: header,
		identityValue:  value,
		fixedModels: strings.FieldsFunc(os.Getenv("WIREPOD_VOICE_PIPELINE_FIXED_MODELS"), func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		}),
		enableFallback:  os.Getenv("WIREPOD_VOICE_PIPELINE_FALLBACK") == "1",
		requireFallback: os.Getenv("WIREPOD_VOICE_PIPELINE_REQUIRE_REPLY") == "1",
	}
}

type voicePipelineMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func voicePipelineStage(ctx context.Context, cfg voicePipelineConfig, stage, text string, client *http.Client, previous ...openai.ChatCompletionMessage) (string, bool) {
	text = strings.TrimSpace(text)
	if cfg.endpoint == "" || text == "" || len([]rune(text)) > voicePipelineTextLimit ||
		(stage != "" && len(cfg.fixedModels) == 0) || (stage == "" && !cfg.enableFallback) {
		return "", true
	}
	messages := make([]voicePipelineMessage, 0, len(previous)+1)
	if stage == "" {
		for _, entry := range previous {
			messages = append(messages, voicePipelineMessage{Role: entry.Role, Content: entry.Content})
		}
	}
	messages = append(messages, voicePipelineMessage{Role: "user", Content: text})
	payload, _ := json.Marshal(struct {
		Model    string                 `json:"model"`
		Stream   bool                   `json:"stream"`
		Messages []voicePipelineMessage `json:"messages"`
	}{Model: cfg.model, Messages: messages})
	return askVoicePipeline(ctx, client, cfg, stage, payload)
}

func queryVoicePipeline(ctx context.Context, cfg voicePipelineConfig, text string, client *http.Client, previous ...openai.ChatCompletionMessage) string {
	for _, stage := range []string{"actions", "deterministic", ""} {
		reply, declined := voicePipelineStage(ctx, cfg, stage, text, client, previous...)
		if !declined {
			if reply == "" && cfg.requireFallback && cfg.enableFallback {
				return "The shared voice service is unavailable."
			}
			return reply
		}
	}
	return ""
}

func askVoicePipeline(ctx context.Context, client *http.Client, cfg voicePipelineConfig, stage string, payload []byte) (replyText string, declined bool) {
	timeout := 5 * time.Second
	if stage == "actions" {
		timeout = 19 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pipeline-Client", "wire-pod")
	if cfg.identityHeader != "" && cfg.identityValue != "" {
		req.Header.Set(cfg.identityHeader, cfg.identityValue)
	}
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

func voiceIntentContext(req interface{}) context.Context {
	switch r := req.(type) {
	case *vtt.IntentRequest:
		if r != nil && r.Stream != nil {
			return r.Stream.Context()
		}
	case *vtt.IntentGraphRequest:
		if r != nil && r.Stream != nil {
			return r.Stream.Context()
		}
	}
	return nil
}

func answerVoicePipelineIntent(req interface{}, esn, text, reply string) bool {
	if reply == "" {
		return false
	}
	if _, err := IntentPass(req, "intent_system_noaudio", "", nil, false); err != nil || robotActivityBlocked(esn) {
		return true
	}
	turn, _ := startFollowUpTurn(esn, len(pendingFollowUpMessages(esn)) != 0)
	robot, err := botconn.Get(esn)
	if err == nil {
		err = speakVoicePipelineReply(robot, reply, turn, text)
	}
	if err != nil {
		logger.Println("Shared voice reply could not be spoken: " + err.Error())
	}
	return true
}

func voicePipelineReply(req interface{}, esn, text string, previous []openai.ChatCompletionMessage) string {
	r, ok := req.(*vtt.KnowledgeGraphRequest)
	if !ok || r == nil || r.Stream == nil {
		// Native requests have already run the pipeline during intent matching.
		return ""
	}
	ctx := r.Stream.Context()
	cfg := voicePipelineSettings()
	if reply := voiceCommandReply(ctx, voiceCommands(), cfg, esn, text); reply != "" {
		return reply
	}
	return queryVoicePipeline(ctx, cfg, text, voicePipelineClient, previous...)
}

func speakVoicePipelineReply(robot *vector.Vector, text string, turn followUpTurn, user string) error {
	if robotActivityBlocked(robot.Cfg.SerialNo) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	start := make(chan bool, 1)
	stop := make(chan bool, 1)
	hold := BControl(robot, ctx, start, stop)
	select {
	case <-ctx.Done():
		return errors.New("could not acquire control for voice pipeline reply")
	case <-start:
	}
	err := DoSayText(text, robot)
	canFollowUp := err == nil && hold.ownsControl()
	stop <- true
	if canFollowUp {
		requestFollowUp(hold, robot, turn, user, text)
	}
	return err
}
