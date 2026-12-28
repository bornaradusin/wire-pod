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
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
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

func voicePipelineReply(req interface{}, text string) string {
	cfg := voicePipelineSettings()
	if cfg.endpoint == "" {
		return ""
	}
	switch r := req.(type) {
	case *vtt.IntentRequest:
		return queryVoicePipeline(r.Stream.Context(), cfg, text, voicePipelineClient)
	case *vtt.IntentGraphRequest:
		return queryVoicePipeline(r.Stream.Context(), cfg, text, voicePipelineClient)
	case *vtt.KnowledgeGraphRequest:
		return queryVoicePipeline(r.Stream.Context(), cfg, text, voicePipelineClient)
	default:
		return ""
	}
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
