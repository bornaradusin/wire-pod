package wirepod_ttr

// Photos for the AI: the client and model the voice "what do you see?" uses (DoGetImage), and DescribePhoto for
// Lua scripts' describeCamera() (scripting can't import this package, so it gets DescribePhoto through a hook).
// describeCamera is from kercre123/wire-pod #570 (gdhgdhgdh), built on our own vision path.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/scripting"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

func init() {
	scripting.DescribePhoto = DescribePhoto
}

// how the AI answers about a photo
const photoAnswerRules = "For this answer drop the attitude and the word limit: in one or two plain sentences, answer the user's question accurately from what is really in it. Only mention things you can clearly see, never invent details, never assume someone is holding something, no jokes or jabs, and if something is unclear, say you are not sure."

// visionClient: the knowledge graph's AI client and the model for photos (nil when no provider is set up)
func visionClient() (*openai.Client, string) {
	k := vars.Config().Knowledge
	switch k.Provider {
	case "together":
		if k.Model == "" {
			vars.UpdateConfig(func(c *vars.APIConfig) {
				c.Knowledge.Model = "meta-llama/Llama-2-70b-chat-hf"
			})
			vars.WriteConfigToDisk()
		}
		conf := openai.DefaultConfig(k.Key)
		conf.BaseURL = "https://api.together.xyz/v1"
		return openai.NewClientWithConfig(conf), vars.Config().Knowledge.Model
	case "openai":
		return openai.NewClient(k.Key), openai.GPT4oMini
	case "custom":
		conf := openai.DefaultConfig(k.Key)
		conf.BaseURL = k.Endpoint
		return openai.NewClientWithConfig(conf), k.Model
	}
	return nil, ""
}

// photoAsk is the AI call, replaceable in tests
var photoAsk = func(ctx context.Context, c *openai.Client, req openai.ChatCompletionRequest) (string, error) {
	resp, err := c.CreateChatCompletion(ctx, req)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("the AI gave no answer")
	}
	return resp.Choices[0].Message.Content, nil
}

// DescribePhoto asks the knowledge graph's AI a question about a JPEG photo and returns its short answer. The model
// must accept images; when it doesn't, the AI's error comes back.
func DescribePhoto(ctx context.Context, jpeg []byte, question string) (string, error) {
	if len(jpeg) == 0 {
		return "", errors.New("no photo")
	}
	if !vars.Config().Knowledge.Enable {
		return "", errors.New("no AI is set up in wire-pod (Knowledge graph)")
	}
	c, model := visionClient()
	if c == nil || model == "" {
		return "", errors.New("the AI provider set up in wire-pod can't look at photos")
	}
	question = strings.TrimSpace(question)
	if question == "" {
		question = "What's this?"
	}
	req := openai.ChatCompletionRequest{
		Model:               model,
		MaxCompletionTokens: 512,
		Temperature:         0.2,
		TopP:                1,
		Messages: []openai.ChatCompletionMessage{{
			Role: openai.ChatMessageRoleUser,
			MultiContent: []openai.ChatMessagePart{
				{Type: openai.ChatMessagePartTypeText, Text: "The user asks: " + question + "\n\nThis is the photo. " + photoAnswerRules},
				{Type: openai.ChatMessagePartTypeImageURL, ImageURL: &openai.ChatMessageImageURL{
					URL:    fmt.Sprintf("data:image/jpeg;base64,%s", base64.StdEncoding.EncodeToString(jpeg)),
					Detail: openai.ImageURLDetailHigh,
				}},
			},
		}},
	}
	text, err := photoAsk(ctx, c, req)
	if err != nil {
		return "", fmt.Errorf("the AI couldn't look at the photo (does the model accept images?): %w", err)
	}
	return strings.TrimSpace(text), nil
}
