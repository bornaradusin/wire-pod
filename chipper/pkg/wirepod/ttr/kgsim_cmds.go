package wirepod_ttr

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

const (
	// arg: text to say
	// not a command
	ActionSayText = 0
	// arg: animation name
	ActionPlayAnimation = 1
	// arg: animation name
	ActionPlayAnimationWI = 2
	// arg: now
	ActionGetImage   = 3
	ActionNewRequest = 4
	// arg: sound file (was 4, the same number as ActionNewRequest)
	ActionPlaySound = 5
	// arg: one of appActions; sent after he finishes speaking
	ActionDoAction = 6
)

const (
	ActionMoveForward = 7 + iota
	ActionMoveBackward
	ActionTurnLeft
	ActionTurnRight
	ActionTurnDegrees
	ActionSetHead
	ActionSetLift
	ActionStopMotion
)

// things the AI can make him do (WallyOS app intents; other robots ignore the ones they don't know)
var appActions = map[string]string{
	"dance":             "intent_imperative_dance",
	"explore":           "explore_start",
	"goHome":            "intent_system_charger",
	"comeHere":          "intent_imperative_come",
	"fistBump":          "intent_play_fistbump",
	"highFive":          "intent_wally_highfive",
	"rollDice":          "intent_wally_rolldice",
	"flipCoin":          "intent_wally_flipcoin",
	"rockPaperScissors": "intent_wally_rockpaperscissors",
	"sing":              "intent_wally_sing",
	"keepaway":          "intent_play_keepaway",
}

func DoAppAction(name string, robot *vector.Vector) {
	intent, ok := appActions[name]
	if !ok {
		logger.Println("LLM asked for an unknown action: " + name)
		return
	}
	logger.Println("LLM action: " + name + " (" + intent + ")")
	if _, err := robot.Conn.AppIntent(context.Background(), &vectorpb.AppIntentRequest{Intent: intent}); err != nil {
		logger.Println("LLM action failed: " + err.Error())
	}
}

var animationMap [][2]string = [][2]string{
	//"happy, veryHappy, sad, verySad, angry, dartingEyes, confused, thinking, celebrate"
	{
		"happy",
		"anim_onboarding_reacttoface_happy_01",
	},
	{
		"veryHappy",
		"anim_blackjack_victorwin_01",
	},
	{
		"sad",
		"anim_feedback_meanwords_01",
	},
	{
		"verySad",
		"anim_feedback_meanwords_01",
	},
	{
		"angry",
		"anim_rtpickup_loop_10",
	},
	{
		"frustrated",
		"anim_feedback_shutup_01",
	},
	{
		"dartingEyes",
		"anim_observing_self_absorbed_01",
	},
	{
		"confused",
		"anim_meetvictor_lookface_timeout_01",
	},
	{
		"thinking",
		"anim_explorer_scan_short_04",
	},
	{
		"celebrate",
		"anim_pounce_success_03",
	},
	{
		"love",
		"anim_feedback_iloveyou_02",
	},
	// WallyOS animations
	{
		"shy",
		"anim_wally_shy_01",
	},
	{
		"proud",
		"anim_wally_proud_01",
	},
	{
		"grumpy",
		"anim_wally_grumpy_01",
	},
	{
		"hopeful",
		"anim_wally_hopeful_01",
	},
	{
		"startled",
		"anim_wally_startled_01",
	},
	{
		"tada",
		"anim_wally_tada_01",
	},
	{
		"yawn",
		"anim_wally_yawn_01",
	},
	{
		"sneeze",
		"anim_wally_sneeze_01",
	},
	{
		"hiccups",
		"anim_wally_hiccups_01",
	},
	{
		"daydream",
		"anim_wally_daydream_01",
	},
	{
		"lonely",
		"anim_wally_lonely_01",
	},
	{
		"wiggle",
		"anim_wally_happy_wiggle_01",
	},
	{
		"playDead",
		"anim_wally_play_dead_01",
	},
	{
		"airGuitar",
		"anim_wally_air_guitar_01",
	},
}

var soundMap [][2]string = [][2]string{
	{
		"drumroll",
		"sounds/drumroll.wav",
	},
}

type RobotAction struct {
	Action    int
	Parameter string
}

type LLMCommand struct {
	Command         string
	Description     string
	ParamChoices    string
	Action          int
	SupportedModels []string
}

// create function which parses from LLM and makes a struct of RobotActions

var ValidLLMCommands []LLMCommand = []LLMCommand{
	{
		Command:         "playAnimationWI",
		Description:     "Animation that plays while you keep talking. Your main way to show emotion.",
		ParamChoices:    "happy, veryHappy, sad, verySad, angry, frustrated, dartingEyes, confused, thinking, celebrate, love, shy, proud, grumpy, hopeful, startled, tada, yawn, sneeze, hiccups, daydream, lonely, wiggle, playDead, airGuitar",
		Action:          ActionPlayAnimationWI,
		SupportedModels: []string{"all"},
	},
	{
		Command:         "playAnimation",
		Description:     "Animation that stops your speech. Only use it when asked to play an animation.",
		ParamChoices:    "happy, veryHappy, sad, verySad, angry, frustrated, dartingEyes, confused, thinking, celebrate, love, shy, proud, grumpy, hopeful, startled, tada, yawn, sneeze, hiccups, daydream, lonely, wiggle, playDead, airGuitar",
		Action:          ActionPlayAnimation,
		SupportedModels: []string{"all"},
	},
	{
		Command:         "doAction",
		Description:     "Really does it once you finish talking. Only when the user asks you to do one of these, at most once, and say what you are about to do.",
		ParamChoices:    "dance, explore, comeHere, goHome (your charger), fistBump, highFive, rollDice, flipCoin, rockPaperScissors, sing, keepaway",
		Action:          ActionDoAction,
		SupportedModels: []string{"all"},
	},
	{
		Command:     "getImage",
		Description: "Takes a new photo with your camera; you get it in the next message. Use it for every question about what you see, what someone is holding or what is in front of you, never an old photo. Your whole reply is then only Let me have a look followed by this command: no guesses, jokes or descriptions before you see the photo.",
		// not impl yet
		ParamChoices:    "front, lookingUp",
		Action:          ActionGetImage,
		SupportedModels: []string{"all"},
	},
	{
		Command:         "newVoiceRequest",
		Description:     "Listens for the user's reply. Only at the very end, and only when your reply ends with a question to them.",
		ParamChoices:    "now",
		Action:          ActionNewRequest,
		SupportedModels: []string{"all"},
	},
	// {
	// 	Command:      "playSound",
	// 	Description:  "Plays a sound on the robot.",
	// 	ParamChoices: "drumroll",
	// 	Action:       ActionPlaySound,
	// },
}

func ModelIsSupported(cmd LLMCommand, model string) bool {
	for _, str := range cmd.SupportedModels {
		if str == "all" || str == model {
			return true
		}
	}
	return false
}

func CreatePrompt(origPrompt string, model string, isKG bool) string {
	prompt := origPrompt + "\n\nThe user speaks to you through speech to text, and your reply is spoken aloud: plain words only, no lists, formatting, emojis or symbols like & ^ * # @ -."
	if vars.Config().Knowledge.CommandsEnable {
		prompt += "\n\nYou are running on a Vector robot. Embed commands as {{command||parameter}}, using only the commands and parameters below, for example: {{playAnimationWI||sad}} I'm feeling sad. Use a few animations to show emotion, never two in a row.\n\nCommands:"
		for _, cmd := range ValidLLMCommands {
			if IsLLMMotionAction(cmd.Action) && !llmMotionEnabled() {
				continue
			}
			if ModelIsSupported(cmd, model) {
				prompt += "\n- " + cmd.Command + " (" + cmd.ParamChoices + "): " + cmd.Description
			}
		}
		if followUpListeningEnabled() {
			prompt += "\n\nYou may ask a brief follow-up question when useful. End with the question in plain text. The pod handles listening automatically."
		} else if isKG && vars.Config().Knowledge.SaveChat {
			prompt += "\n\nConversation mode is on: if you end with a question, finish with {{newVoiceRequest||now}}, otherwise leave it out."
		} else {
			prompt += "\n\nConversation mode is off: don't ask questions or use newVoiceRequest."
		}
	}
	if os.Getenv("DEBUG_PRINT_PROMPT") == "true" {
		logger.Println(prompt)
	}
	return prompt
}

var commandLeftover = regexp.MustCompile(`\{+[^{}]*\}*|[A-Za-z]*\s*\|\|\s*[A-Za-z]*|[{}|]`)

func GetActionsFromString(input string) []RobotAction {
	var actions []RobotAction
	addText := func(text string) {
		// never speak command leftovers (a cut-off or malformed {{command||param}}): drop them and any stray braces or pipes
		text = strings.TrimSpace(commandLeftover.ReplaceAllString(text, " "))
		if text != "" {
			actions = append(actions, RobotAction{
				Action:    ActionSayText,
				Parameter: text,
			})
		}
	}
	rest := input
	for {
		open := strings.Index(rest, "{{")
		if open == -1 {
			addText(rest)
			break
		}
		addText(rest[:open])
		rest = rest[open+2:]
		end := strings.Index(rest, "}}")
		if end == -1 {
			addText(rest)
			break
		}
		cmd, param, _ := strings.Cut(rest[:end], "||")
		cmd = strings.TrimSpace(cmd)
		param = strings.TrimSpace(param)
		rest = rest[end+2:]
		if cmd == "" {
			continue
		}
		action := CmdParamToAction(cmd, param)
		if action.Action != -1 {
			actions = append(actions, action)
		}
	}
	return actions
}

func CmdParamToAction(cmd, param string) RobotAction {
	for _, command := range ValidLLMCommands {
		if cmd == command.Command {
			return RobotAction{
				Action:    command.Action,
				Parameter: param,
			}
		}
	}
	logger.Println("LLM tried to do a command which doesn't exist: " + cmd + " (param: " + param + ")")
	return RobotAction{
		Action: -1,
	}
}

func DoPlayAnimation(animation string, robot *vector.Vector) error {
	for _, animThing := range animationMap {
		if animation == animThing[0] {
			StartAnim_Queue(robot.Cfg.SerialNo)
			kgHoldFor(robot).do(1, func(ctx context.Context) error {
				_, err := robot.Conn.PlayAnimation(
					ctx,
					&vectorpb.PlayAnimationRequest{
						Animation: &vectorpb.Animation{
							Name: animThing[1],
						},
						Loops:           1,
						IgnoreBodyTrack: true, // AI animations never drive him (he may be on his charger)
					},
				)
				return err
			})
			StopAnim_Queue(robot.Cfg.SerialNo)
			return nil
		}
	}
	logger.Println("Animation provided by LLM doesn't exist: " + animation)
	return nil
}

func DoPlayAnimationWI(animation string, robot *vector.Vector) error {
	for _, animThing := range animationMap {
		if animation == animThing[0] {
			go func() {
				StartAnim_Queue(robot.Cfg.SerialNo)
				kgHoldFor(robot).do(1, func(ctx context.Context) error {
					_, err := robot.Conn.PlayAnimation(
						ctx,
						&vectorpb.PlayAnimationRequest{
							Animation: &vectorpb.Animation{
								Name: animThing[1],
							},
							Loops:           1,
							IgnoreBodyTrack: true, // AI animations never drive him (he may be on his charger)
						},
					)
					return err
				})
				StopAnim_Queue(robot.Cfg.SerialNo)
			}()
			return nil
		}
	}
	logger.Println("Animation provided by LLM doesn't exist: " + animation)
	return nil
}

func DoPlaySound(sound string, robot *vector.Vector) error {
	for _, soundThing := range soundMap {
		if sound == soundThing[0] {
			logger.Println("Would play sound")
		}
	}
	logger.Println("Sound provided by LLM doesn't exist: " + sound)
	return nil
}

func DoSayText(input string, robot *vector.Vector) error {

	// just before vector speaks
	removeSpecialCharacters(input)

	if (vars.Config().STT.Language != "en-US" && vars.Config().Knowledge.Provider == "openai") || vars.Config().Knowledge.OpenAIVoiceWithEnglish {
		err := DoSayText_OpenAI(robot, input)
		return err
	}
	kgHoldFor(robot).do(kgHoldTries, func(ctx context.Context) error {
		_, err := robot.Conn.SayText(
			ctx,
			&vectorpb.SayTextRequest{
				Text:           input,
				UseVectorVoice: true,
				DurationScalar: 0.95,
			},
		)
		return err
	})
	return nil
}

func pcmLength(data []byte) time.Duration {
	bytesPerSample := 2
	sampleRate := 16000
	numSamples := len(data) / bytesPerSample
	duration := time.Duration(numSamples*1000/sampleRate) * time.Millisecond
	return duration
}

func getOpenAIVoice(voice string) openai.SpeechVoice {
	voiceMap := map[string]openai.SpeechVoice{
		"alloy":   openai.VoiceAlloy,
		"onyx":    openai.VoiceOnyx,
		"fable":   openai.VoiceFable,
		"shimmer": openai.VoiceShimmer,
		"nova":    openai.VoiceNova,
		"echo":    openai.VoiceEcho,
		"":        openai.VoiceFable,
	}
	return voiceMap[voice]
}

// TODO
func DoSayText_OpenAI(robot *vector.Vector, input string) error {
	if strings.TrimSpace(input) == "" {
		return nil
	}
	openaiVoice := getOpenAIVoice(vars.Config().Knowledge.OpenAIVoice)
	// if vars.Config().Knowledge.OpenAIVoice == "" {
	// 	openaiVoice = openai.VoiceFable
	// } else {
	// 	openaiVoice = getOpenAIVoice(vars.Config().Knowledge.OpenAIPrompt)
	// }
	oc := openai.NewClient(vars.Config().Knowledge.Key)
	resp, err := oc.CreateSpeech(context.Background(), openai.CreateSpeechRequest{
		Model:          openai.TTSModel1,
		Input:          input,
		Voice:          openaiVoice,
		ResponseFormat: openai.SpeechResponseFormatPcm,
	})
	if err != nil {
		logger.Println(err)
		return err
	}
	speechBytes, _ := io.ReadAll(resp)
	return kgHoldFor(robot).do(kgHoldTries, func(ctx context.Context) error {
		return playSpeech(ctx, robot, speechBytes)
	})
}

func playSpeech(ctx context.Context, robot *vector.Vector, speechBytes []byte) error {
	vclient, err := robot.Conn.ExternalAudioStreamPlayback(ctx)
	if err != nil {
		return err
	}
	vclient.Send(&vectorpb.ExternalAudioStreamRequest{
		AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamPrepare{
			AudioStreamPrepare: &vectorpb.ExternalAudioStreamPrepare{
				AudioFrameRate: 16000,
				AudioVolume:    100,
			},
		},
	})
	//time.Sleep(time.Millisecond * 30)
	audioChunks := downsample24kTo16k(speechBytes)

	var chunksToDetermineLength []byte
	for _, chunk := range audioChunks {
		chunksToDetermineLength = append(chunksToDetermineLength, chunk...)
	}
	go func() {
		for _, chunk := range audioChunks {
			if ctx.Err() != nil {
				return
			}
			vclient.Send(&vectorpb.ExternalAudioStreamRequest{
				AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamChunk{
					AudioStreamChunk: &vectorpb.ExternalAudioStreamChunk{
						AudioChunkSizeBytes: 1024,
						AudioChunkSamples:   chunk,
					},
				},
			})
			time.Sleep(time.Millisecond * 25)
		}
		vclient.Send(&vectorpb.ExternalAudioStreamRequest{
			AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamComplete{
				AudioStreamComplete: &vectorpb.ExternalAudioStreamComplete{},
			},
		})
	}()
	select {
	case <-time.After(pcmLength(chunksToDetermineLength) + (time.Millisecond * 50)):
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// WallyOS: before a photo he turns to the person (the direction the voice came from, then the face). The robot runs
// WallyLookAtPerson for app intent intent_wally_look_at_person and sends a UserIntent event with this id when done.
const wallyLookDoneIntentID = 100

// "what am I holding?", "what's in my hand?", "what is this?": the thing is held up in front of the person
var holdingQuestion = regexp.MustCompile(`\bhold(ing)?\b|\bin my hands?\b|\bmy hands?\b|\bi('m| am) showing\b|\bshowing you\b|\bwhat (is|'s) (this|that)\b|\bwhat colou?r is (this|that|it)\b|\bwho is (this|that)\b`)

// photoMode: "holding" or "see", from the user's own words (the last user message, without our photo note)
func photoMode(msgs []openai.ChatCompletionMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != openai.ChatMessageRoleUser || msgs[i].Content == "" {
			continue
		}
		text := strings.ToLower(msgs[i].Content)
		if j := strings.Index(text, " (take a new photo"); j >= 0 {
			text = text[:j]
		}
		if holdingQuestion.MatchString(text) {
			return "holding"
		}
		return "see"
	}
	return "see"
}

// lookAtPersonFirst asks the robot to find the person and waits until it is done (at most ~6.5 s, so the
// photo never hangs). On the charger he only moves his head; he never drives for this.
// which robots run a WallyOS that can look at the person before a photo (WallyOS 1.3.2+ lists
// "wallyos-caps=look_at_person" in its engine build id). Robots without it, or whose version can't be read, take
// the photo right away. A "yes" is kept; a "no" is checked again after 10 minutes (e.g. after an update).
type lookCap struct {
	ok bool
	at time.Time
}

var (
	lookCapsMu sync.Mutex
	lookCaps   = map[string]lookCap{}
)

func robotCanLookAtPerson(robot *vector.Vector) bool {
	esn := robot.Cfg.SerialNo
	lookCapsMu.Lock()
	c, known := lookCaps[esn]
	lookCapsMu.Unlock()
	if known && (c.ok || time.Since(c.at) < 10*time.Minute) {
		return c.ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ok := false
	if resp, err := robot.Conn.VersionState(ctx, &vectorpb.VersionStateRequest{}); err != nil {
		logger.Println("Look at person: could not read the robot's version (" + err.Error() + "), skipping")
	} else {
		ok = strings.Contains(resp.GetEngineBuildId(), "look_at_person")
		logger.Println(fmt.Sprintf("Look at person: robot %s (%s, %s) supports it: %v", esn, resp.GetOsVersion(), resp.GetEngineBuildId(), ok))
	}
	lookCapsMu.Lock()
	lookCaps[esn] = lookCap{ok: ok, at: time.Now()}
	lookCapsMu.Unlock()
	return ok
}

func lookAtPersonFirst(robot *vector.Vector, mode string) {
	if !robotCanLookAtPerson(robot) {
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	strm, err := robot.Conn.EventStream(ctx, &vectorpb.EventRequest{
		ListType: &vectorpb.EventRequest_WhiteList{
			WhiteList: &vectorpb.FilterList{List: []string{"user_intent"}},
		},
	})
	if err != nil {
		logger.Println("Look at person: no event stream: " + err.Error())
		return
	}
	done := make(chan bool, 1)
	go func() {
		for {
			resp, err := strm.Recv()
			if err != nil {
				return
			}
			if ui := resp.GetEvent().GetUserIntent(); ui != nil && ui.IntentId == wallyLookDoneIntentID {
				done <- true
				return
			}
		}
	}()
	if _, err := robot.Conn.AppIntent(context.Background(), &vectorpb.AppIntentRequest{
		Intent: "intent_wally_look_at_person",
		Param:  mode,
	}); err != nil {
		logger.Println("Look at person: " + err.Error())
		return
	}
	select {
	case <-done:
		logger.Println(fmt.Sprintf("Look at person (%s): done in %.1f s", mode, time.Since(start).Seconds()))
	case <-time.After(6500 * time.Millisecond):
		logger.Println("Look at person (" + mode + "): no answer from the robot, taking the photo anyway")
	}
}

func DoGetImage(msgs []openai.ChatCompletionMessage, param string, robot *vector.Vector, stopStop chan bool) {
	stopImaging := false
	go func() {
		for range stopStop {
			stopImaging = true
			break
		}
	}()
	logger.Println("Get image here...")
	// WallyOS: find the person first (and for "what am I holding?" look a little lower, at the hands)
	lookAtPersonFirst(robot, photoMode(msgs))
	if stopImaging {
		return
	}
	// get image
	robot.Conn.EnableMirrorMode(context.Background(), &vectorpb.EnableMirrorModeRequest{
		Enable: true,
	})
	// a quick 3-2-1 in one go (three separate lines took about 4 seconds)
	if stopImaging {
		return
	}
	robot.Conn.SayText(
		context.Background(),
		&vectorpb.SayTextRequest{
			Text:           "3, 2, 1!",
			UseVectorVoice: true,
			DurationScalar: 0.85,
		},
	)
	if stopImaging {
		return
	}
	resp, _ := robot.Conn.CaptureSingleImage(
		context.Background(),
		&vectorpb.CaptureSingleImageRequest{
			EnableHighResolution: true,
		},
	)
	robot.Conn.EnableMirrorMode(
		context.Background(),
		&vectorpb.EnableMirrorModeRequest{
			Enable: false,
		},
	)
	go func() {
		robot.Conn.PlayAnimation(
			context.Background(),
			&vectorpb.PlayAnimationRequest{
				Animation: &vectorpb.Animation{
					Name: "anim_photo_shutter_01",
				},
				Loops: 1,
			},
		)
	}()
	// encode to base64
	reqBase64 := base64.StdEncoding.EncodeToString(resp.Data)

	// add image to messages
	msgs = append(msgs, openai.ChatCompletionMessage{
		Role: openai.ChatMessageRoleUser,
		MultiContent: []openai.ChatMessagePart{
			{
				Type: openai.ChatMessagePartTypeText,
				Text: "This is the photo you just took. " + photoAnswerRules,
			},
			{
				Type: openai.ChatMessagePartTypeImageURL,
				ImageURL: &openai.ChatMessageImageURL{
					URL:    fmt.Sprintf("data:image/jpeg;base64,%s", reqBase64),
					Detail: openai.ImageURLDetailHigh,
				},
			},
		},
	})

	// recreate openai
	var fullRespText string
	var fullRespSlice []string
	var isDone bool
	c, model := visionClient()
	if c == nil {
		logger.Println("No AI provider set up for the photo")
		return
	}
	ctx := context.Background()
	speakReady := make(chan string)

	aireq := openai.ChatCompletionRequest{
		MaxCompletionTokens: 2048,
		Temperature:         0.2, // describe the photo precisely, no invention
		TopP:                1,
		FrequencyPenalty:    0,
		PresencePenalty:     0,
		Messages:            msgs,
		Stream:              true,
	}
	aireq.Model = model
	logger.Println("Using " + aireq.Model)
	if stopImaging {
		return
	}
	stream, err := c.CreateChatCompletionStream(ctx, aireq)
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") && vars.Config().Knowledge.Provider == "openai" {
			logger.Println("GPT-4 model cannot be accessed with this API key. You likely need to add more than $5 dollars of funds to your OpenAI account.")
			logger.LogUI("GPT-4 model cannot be accessed with this API key. You likely need to add more than $5 dollars of funds to your OpenAI account.")
			aireq.Model = openai.GPT3Dot5Turbo
			logger.Println("Falling back to " + aireq.Model)
			logger.LogUI("Falling back to " + aireq.Model)
			stream, err = c.CreateChatCompletionStream(ctx, aireq)
			if err != nil {
				logger.Println("OpenAI still not returning a response even after falling back. Erroring.")
				return
			}
		} else {
			logger.Println("LLM error: " + err.Error())
			return
		}
	}
	//defer stream.Close()

	fmt.Println("LLM stream response: ")
	go func() {
		defer close(speakReady)
		pushSentence := func(sentence string) {
			fullRespSlice = append(fullRespSlice, sentence)
			select {
			case speakReady <- sentence:
			default:
			}
		}
		for {
			response, err := stream.Recv()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					logger.Println("Stream error: " + err.Error())
				}
				if strings.TrimSpace(fullRespText) != "" {
					logger.Println("LLM debug: there is content after the last punctuation mark")
					pushSentence(strings.TrimSpace(fullRespText))
					fullRespText = ""
				}
				newStr := strings.Join(fullRespSlice, " ")
				isDone = true
				if newStr == "" {
					logger.Println("LLM returned no response")
					return
				}
				if vars.Config().Knowledge.SaveChat {
					Remember(msgs[len(msgs)-1],
						openai.ChatCompletionMessage{
							Role:    openai.ChatMessageRoleAssistant,
							Content: newStr,
						},
						robot.Cfg.SerialNo)
				}
				logger.LogUI("LLM response for " + robot.Cfg.SerialNo + ": " + newStr)
				logger.Println("LLM stream finished")
				return
			}

			if len(response.Choices) == 0 {
				continue
			}

			fullRespText = fullRespText + removeSpecialCharacters(response.Choices[0].Delta.Content)
			for {
				idx, sep := findSentenceEnd(fullRespText)
				if idx == -1 {
					break
				}
				sentence := strings.TrimSpace(fullRespText[:idx+len(sep)])
				fullRespText = fullRespText[idx+len(sep):]
				pushSentence(sentence)
			}
		}
	}()
	numInResp := 0
	for {
		if stopImaging {
			return
		}
		respSlice := fullRespSlice
		if len(respSlice)-1 < numInResp {
			if !isDone {
				logger.Println("Waiting for more content from LLM...")
				for range speakReady {
					respSlice = fullRespSlice
					break
				}
			} else {
				break
			}
		}
		logger.Println(respSlice[numInResp])
		acts := GetActionsFromString(respSlice[numInResp])
		withoutMotion := acts[:0]
		for _, action := range acts {
			if !IsLLMMotionAction(action.Action) {
				withoutMotion = append(withoutMotion, action)
			}
		}
		PerformActions(msgs, withoutMotion, robot, stopStop)
		numInResp = numInResp + 1
		if stopImaging {
			return
		}
	}
}

func DoNewRequest(robot *vector.Vector) {
	time.Sleep(time.Second / 3)
	robot.Conn.AppIntent(context.Background(), &vectorpb.AppIntentRequest{Intent: "knowledge_question"})
}

func PerformActions(msgs []openai.ChatCompletionMessage, actions []RobotAction, robot *vector.Vector, stopStop chan bool) bool {
	return performActions(msgs, actions, robot, stopStop, nil)
}

func performActions(msgs []openai.ChatCompletionMessage, actions []RobotAction, robot *vector.Vector, stopStop chan bool, spoken func(string)) bool {
	// assuming we have behavior control already
	stopPerforming := false
	go func() {
		for range stopStop {
			stopPerforming = true
		}
	}()
	for _, action := range actions {
		if stopPerforming {
			return false
		}
		switch {
		case IsLLMMotionAction(action.Action):
			if !llmMotionEnabled() {
				continue
			}
			if action.Action == ActionStopMotion {
				if err := ExecuteLLMMotionAction(action, robot); err != nil {
					logger.Println("AI motor stop did not complete: " + err.Error())
				}
				continue
			}
			hold := kgHoldFor(robot)
			if hold == nil || robotActivityBlocked(robot.Cfg.SerialNo) {
				continue
			}
			err := hold.do(1, func(ctx context.Context) error {
				return ExecuteLLMMotionWithBackend(action, sdkMotionBackend{robot: robot, ctx: ctx})
			})
			if err != nil {
				logger.Println("AI movement did not complete: " + err.Error())
			}
		case action.Action == ActionSayText:
			if err := DoSayText(action.Parameter, robot); err == nil && spoken != nil {
				spoken(action.Parameter)
			}
		case action.Action == ActionPlayAnimation:
			DoPlayAnimation(action.Parameter, robot)
		case action.Action == ActionPlayAnimationWI:
			DoPlayAnimationWI(action.Parameter, robot)
		case action.Action == ActionNewRequest:
			if followUpListeningEnabled() {
				continue
			}
			go DoNewRequest(robot)
			return true
		case action.Action == ActionGetImage:
			DoGetImage(msgs, action.Parameter, robot, stopStop)
			return true
		case action.Action == ActionPlaySound:
			DoPlaySound(action.Parameter, robot)
		}
	}
	WaitForAnim_Queue(robot.Cfg.SerialNo)
	return false
}

func WaitForAnim_Queue(esn string) {
	for i, q := range AnimationQueues {
		if q.ESN == esn {
			if q.AnimCurrentlyPlaying {
				for range AnimationQueues[i].AnimDone {
					break
				}
				return
			}
		}
	}
}

func StartAnim_Queue(esn string) {
	// if animation is already playing, just wait for it to be done
	for i, q := range AnimationQueues {
		if q.ESN == esn {
			if q.AnimCurrentlyPlaying {
				for range AnimationQueues[i].AnimDone {
					logger.Println("(waiting for animation to be done...)")
					break
				}
			} else {
				AnimationQueues[i].AnimCurrentlyPlaying = true
			}
			return
		}
	}
	var aq AnimationQueue
	aq.AnimCurrentlyPlaying = true
	aq.AnimDone = make(chan bool)
	aq.ESN = esn
	AnimationQueues = append(AnimationQueues, aq)
}

func StopAnim_Queue(esn string) {
	for i, q := range AnimationQueues {
		if q.ESN == esn {
			AnimationQueues[i].AnimCurrentlyPlaying = false
			select {
			case AnimationQueues[i].AnimDone <- true:
			default:
			}
		}
	}
}

type AnimationQueue struct {
	ESN                  string
	AnimDone             chan bool
	AnimCurrentlyPlaying bool
}

var AnimationQueues []AnimationQueue
