package wirepod_ttr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/scripting"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

func TestDescribePhoto(t *testing.T) {
	if scripting.DescribePhoto == nil {
		t.Fatal("describeCamera hook not set")
	}
	old := vars.Config().Knowledge
	oldAsk := photoAsk
	t.Cleanup(func() {
		vars.UpdateConfig(func(c *vars.APIConfig) { c.Knowledge = old })
		photoAsk = oldAsk
	})
	var got openai.ChatCompletionRequest
	photoAsk = func(_ context.Context, _ *openai.Client, req openai.ChatCompletionRequest) (string, error) {
		got = req
		return "  A red mug.  ", nil
	}
	if _, err := DescribePhoto(context.Background(), nil, ""); err == nil {
		t.Error("no photo: no error")
	}
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Knowledge.Enable = false })
	if _, err := DescribePhoto(context.Background(), []byte{0xff, 0xd8}, ""); err == nil {
		t.Error("no AI: no error")
	}
	vars.UpdateConfig(func(c *vars.APIConfig) {
		c.Knowledge.Enable = true
		c.Knowledge.Provider = "custom"
		c.Knowledge.Endpoint = "http://127.0.0.1:1/v1"
		c.Knowledge.Model = "test-vision"
	})
	text, err := DescribePhoto(context.Background(), []byte{0xff, 0xd8}, "")
	if err != nil || text != "A red mug." {
		t.Fatalf("got %q %v", text, err)
	}
	if got.Model != "test-vision" || len(got.Messages) != 1 || len(got.Messages[0].MultiContent) != 2 ||
		!strings.Contains(got.Messages[0].MultiContent[0].Text, "What's this?") ||
		!strings.HasPrefix(got.Messages[0].MultiContent[1].ImageURL.URL, "data:image/jpeg;base64,") {
		t.Errorf("request: %+v", got)
	}
	photoAsk = func(context.Context, *openai.Client, openai.ChatCompletionRequest) (string, error) {
		return "", errors.New("model does not support images")
	}
	if _, err := DescribePhoto(context.Background(), []byte{0xff, 0xd8}, "what colour?"); err == nil || !strings.Contains(err.Error(), "accept images") {
		t.Errorf("AI error: %v", err)
	}
}
