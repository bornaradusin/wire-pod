package sdkapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"google.golang.org/grpc"
)

func TestSDKSpeechReturnsFirmwareAndTransportFailures(t *testing.T) {
	for _, sample := range []struct {
		resp *vectorpb.SayTextResponse
		err  error
		want string
	}{
		{&vectorpb.SayTextResponse{State: vectorpb.SayTextResponse_PLAYING}, nil, "success"},
		{&vectorpb.SayTextResponse{State: vectorpb.SayTextResponse_INVALID}, nil, "error:"},
		{nil, errors.New("unreachable"), "error: unreachable"},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api-sdk/say_text?text=%20hello%20", nil)
		writeSDKSpeech(w, r, context.Background(), func(ctx context.Context, req *vectorpb.SayTextRequest) (*vectorpb.SayTextResponse, error) {
			if _, hasDeadline := ctx.Deadline(); !hasDeadline || req.GetText() != "hello" {
				t.Fatal("speech request lacked a deadline or trimmed text")
			}
			return sample.resp, sample.err
		})
		if !strings.HasPrefix(w.Body.String(), sample.want) {
			t.Fatalf("got %q, want prefix %q", w.Body.String(), sample.want)
		}
	}
}

type sdkJdocFixture struct {
	vectorpb.ExternalInterfaceClient
}

func (sdkJdocFixture) PullJdocs(context.Context, *vectorpb.PullJdocsRequest, ...grpc.CallOption) (*vectorpb.PullJdocsResponse, error) {
	return &vectorpb.PullJdocsResponse{NamedJdocs: []*vectorpb.NamedJdoc{nil}}, nil
}

func TestSDKJdocRejectsEmptyFirmwareResponse(t *testing.T) {
	if _, err := pullSDKJdoc(context.Background(), sdkJdocFixture{}, vectorpb.JdocType_ROBOT_SETTINGS); err == nil {
		t.Fatal("an empty document was reported as success")
	}
}
