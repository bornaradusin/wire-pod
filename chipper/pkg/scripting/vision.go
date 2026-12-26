package scripting

import (
	"context"
	"errors"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	lua "github.com/yuin/gopher-lua"
)

/*

describeCamera(question string) (answer string, err string)
	-	takes one photo with the robot's camera (no recording, no movement) and asks wire-pod's AI (the Knowledge
		graph provider and model from the web interface; the model must accept images) about it. question is
		optional (default "What's this?"). Returns the AI's short answer, or "" and an error message.
		Blocks while it works, usually a few seconds. The answer is plain text, so it can be spoken, checked or sent
		on to another call:

		assumeBehaviorControl(20)
		local answer, err = describeCamera("What colour is the thing in front of you?")
		if answer ~= "" then
		  sayText(answer)
		  if string.find(string.lower(answer), "red") then playAnimation("anim_pounce_success_01") end
		  postHTTPRequest("http://homeassistant.local:8123/api/webhook/robot-saw", "text/plain", answer, 10)
		else
		  sayText("Sorry, I couldn't make that out.")
		end
		releaseBehaviorControl()

	From kercre123/wire-pod #570 (gdhgdhgdh), using wire-pod's own vision path (the same as "what do you see?").
*/

// DescribePhoto asks the AI about a JPEG photo; set by the wirepod/ttr package, which holds the AI settings
var DescribePhoto func(ctx context.Context, jpeg []byte, question string) (string, error)

const describeTimeout = 90 * time.Second

func describeCamera(L *lua.LState) int {
	question := L.OptString(1, "")
	answer, err := describeCameraFor(L.Context(), func(ctx context.Context) ([]byte, error) {
		resp, err := gRfLS(L).Conn.CaptureSingleImage(ctx, &vectorpb.CaptureSingleImageRequest{EnableHighResolution: true})
		if err != nil {
			return nil, err
		}
		return resp.GetData(), nil
	}, question)
	L.Push(lua.LString(answer))
	if err != nil {
		L.Push(lua.LString(err.Error()))
	} else {
		L.Push(lua.LNil)
	}
	return 2
}

func describeCameraFor(parent context.Context, capture func(context.Context) ([]byte, error), question string) (string, error) {
	if DescribePhoto == nil {
		return "", errors.New("vision isn't available in this wire-pod")
	}
	ctx, cancel := context.WithTimeout(parent, describeTimeout)
	defer cancel()
	photo, err := capture(ctx)
	if err != nil {
		return "", errors.New("couldn't take a photo: " + err.Error())
	}
	if len(photo) == 0 {
		return "", errors.New("couldn't take a photo")
	}
	return DescribePhoto(ctx, photo, question)
}
