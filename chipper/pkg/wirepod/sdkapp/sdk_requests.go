package sdkapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	sdkSayTimeout    = 90 * time.Second // he answers when he has finished talking; 600 letters take about a minute
	sdkIntentTimeout = 10 * time.Second
	sdkJdocTimeout   = 10 * time.Second
)

func sdkRequestContext(request, robot context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(request, limit)
	if robot == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(robot, cancel)
	if robot.Err() != nil {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
	}
}

func writeSDKSpeech(w http.ResponseWriter, r *http.Request, robotCtx context.Context,
	say func(context.Context, *vectorpb.SayTextRequest) (*vectorpb.SayTextResponse, error)) {
	text := strings.TrimSpace(r.FormValue("text"))
	switch {
	case text == "":
		fmt.Fprint(w, "error: text is required")
		return
	case len([]rune(text)) >= 600:
		fmt.Fprint(w, "error: text is too long")
		return
	}
	ctx, cancel := sdkRequestContext(r.Context(), robotCtx, sdkSayTimeout)
	defer cancel()
	resp, err := say(ctx, &vectorpb.SayTextRequest{Text: text, DurationScalar: 1, UseVectorVoice: true})
	switch {
	case err != nil:
		fmt.Fprint(w, "error: "+err.Error())
	case resp == nil || resp.GetState() == vectorpb.SayTextResponse_INVALID:
		fmt.Fprint(w, "error: speech rejected by robot")
	default:
		fmt.Fprint(w, "success")
	}
}

func sendSDKIntent(w http.ResponseWriter, r *http.Request, robot *Robot) {
	ctx, cancel := sdkRequestContext(r.Context(), robot.Ctx, sdkIntentTimeout)
	defer cancel()
	intent := strings.TrimSpace(r.FormValue("intent"))
	if intent == "" {
		fmt.Fprint(w, "error: intent is required")
		return
	}
	resp, err := robot.Vector.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{Intent: intent})
	switch {
	case err != nil:
		fmt.Fprint(w, "error: "+err.Error())
	case resp == nil || resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN:
		fmt.Fprint(w, "error: intent rejected by robot")
	default:
		fmt.Fprint(w, "done")
	}
}

func pullSDKJdoc(ctx context.Context, conn vectorpb.ExternalInterfaceClient, kind vectorpb.JdocType) (*vectorpb.Jdoc, error) {
	resp, err := conn.PullJdocs(ctx, &vectorpb.PullJdocsRequest{JdocTypes: []vectorpb.JdocType{kind}})
	if err != nil {
		return nil, err
	}
	docs := resp.GetNamedJdocs()
	if len(docs) == 0 || docs[0].GetDoc() == nil {
		return nil, errors.New("bot returned no jdocs")
	}
	return docs[0].GetDoc(), nil
}

func writeSDKJdoc(w http.ResponseWriter, r *http.Request, robot *Robot, kind vectorpb.JdocType) {
	ctx, cancel := sdkRequestContext(r.Context(), robot.Ctx, sdkJdocTimeout)
	defer cancel()
	for attempt := range 5 {
		doc, err := pullSDKJdoc(ctx, robot.Vector.Conn, kind)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		if kind == vectorpb.JdocType_ROBOT_SETTINGS {
			if strings.Contains(doc.GetJsonDoc(), "BStat.ReactedToTriggerWord") {
				if attempt == 4 {
					fmt.Fprint(w, "error: bot refuses to return robotsettings")
					return
				}
				select {
				case <-time.After(500 * time.Millisecond):
				case <-ctx.Done():
					fmt.Fprint(w, "error: "+ctx.Err().Error())
					return
				}
				continue
			}
			storeSDKSettings(robot.ESN, doc)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		fmt.Fprint(w, vars.StripJSONComments(doc.GetJsonDoc()))
		return
	}
}

func storeSDKSettings(serial string, doc *vectorpb.Jdoc) {
	next := vars.AJdoc{
		DocVersion: doc.GetDocVersion(),
		FmtVersion: doc.GetFmtVersion(),
		JsonDoc:    vars.StripJSONComments(doc.GetJsonDoc()),
	}
	thing := "vic:" + serial
	if old, ok := vars.GetJdoc(thing, "vic.RobotSettings"); !ok || old != next {
		vars.AddJdoc(thing, "vic.RobotSettings", next)
		// volume or eye colour changed on the robot (by voice, say): Home Assistant hears it right away
		haPublishSettings(serial)
	}
}
