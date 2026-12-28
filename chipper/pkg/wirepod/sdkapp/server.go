package sdkapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/scripting"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/robotlog"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

var serverFiles string = "./webroot/sdkapp"

func SdkapiHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api-sdk/get_sdk_info" {
		botInfo := vars.GetBotInfo()
		if len(botInfo.Robots) == 0 {
			http.Error(w, "no bots are authenticated", http.StatusInternalServerError)
			return
		}
		jsonBytes, err := json.Marshal(botInfo)
		if err != nil {
			fmt.Fprintf(w, "error marshaling json")
			return
		}
		fmt.Fprint(w, string(jsonBytes))
		return
	}
	if r.URL.Path == "/api-sdk/get_active_bots" {
		activeBotsHandler(w)
		return
	}
	if r.URL.Path == "/api-sdk/set_bot_name" {
		setBotNameHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/wally_report" {
		wallyReportHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/wally_settings" {
		wallySettingsHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/wally_event" {
		wallyEventHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/robot_extras" {
		// back button and back lights, for the robot page (same as /api-ha/settings)
		haSettingsHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/wally_update" {
		// WallyOS version, the newest release, "Update now" and "Check now" (robot page)
		wallyUpdateHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/face_overlay_upload" {
		faceOverlayUploadHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/face_overlay_image" {
		// the custom face overlay, fetched by the robot
		faceOverlayImageHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/robot_temps" {
		robotTempsHandler(w, r)
		return
	}
	if r.URL.Path == "/api-sdk/ha_status" {
		haStatusHandler(w)
		return
	}
	serial := r.FormValue("serial")
	switch r.URL.Path {
	case "/api-sdk/take_photo", "/api-sdk/trigger_wake_word", "/api-sdk/cloud_intent":
		if IsCryoMuted(serial) {
			http.Error(w, "robot is in Cryosleep", http.StatusLocked)
			return
		}
	}
	var motion func(http.ResponseWriter, *http.Request, *Robot)
	switch r.URL.Path {
	case "/api-sdk/move_wheels":
		if r.FormValue("duration_ms") != "" || r.FormValue("lspeed") != "" || r.FormValue("rspeed") != "" {
			motion = handleMoveWheels
		}
	case "/api-sdk/drive_straight":
		motion = handleDriveStraight
	case "/api-sdk/turn_in_place":
		motion = handleTurnInPlace
	case "/api-sdk/set_head_angle":
		motion = handleSetHeadAngle
	case "/api-sdk/set_lift_height":
		motion = handleSetLiftHeight
	case "/api-sdk/stop_motors":
		motion = handleStopMotors
	}
	if motion != nil {
		if os.Getenv("WIREPOD_SAFE_MOTION") != "1" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		if !webguard.Authorized(r) {
			http.Error(w, "motion controls require an access key or a signed-in session", http.StatusUnauthorized)
			return
		}
	}
	if motion != nil && r.URL.Path != "/api-sdk/stop_motors" && IsCryoMuted(serial) {
		http.Error(w, "robot is in Cryosleep", http.StatusLocked)
		return
	}
	robotObj, err := getRobot(serial)
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	if motion != nil {
		motion(w, r, robotObj)
		return
	}
	robot := robotObj.Vector
	ctx := robotObj.Ctx
	switch {
	default:
		http.Error(w, "not found", http.StatusNotFound)
		return
	case r.URL.Path == "/api-sdk/conn_test":
		// getRobot does connection check and will return error if failed
		fmt.Fprint(w, "success")
		return
	case r.URL.Path == "/api-sdk/cloud_intent":
		intent := r.FormValue("intent")
		robot.Conn.AppIntent(ctx,
			&vectorpb.AppIntentRequest{
				Intent: intent,
			},
		)
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/eye_color":
		eye_color := r.FormValue("color")
		if err := setPresetEyeColor(robotObj, eye_color); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/custom_eye_color":
		hue := r.FormValue("hue")
		sat := r.FormValue("sat")
		if err := setCustomEyeColor(robotObj, hue, sat); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprint(w, hue+sat)
		return
	case r.URL.Path == "/api-sdk/volume":
		volume := r.FormValue("volume")
		if err := setSettingSDKintbool(robotObj, "master_volume", volume); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/locale":
		locale := r.FormValue("locale")
		if err := setSettingSDKstring(robotObj, "locale", locale); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/location":
		location := r.FormValue("location")
		if err := setSettingSDKstring(robotObj, "default_location", location); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/timezone":
		timezone := r.FormValue("timezone")
		if err := setSettingSDKstring(robotObj, "time_zone", timezone); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/get_sdk_settings":
		i := 0
		for {
			resp, err := robot.Conn.PullJdocs(ctx, &vectorpb.PullJdocsRequest{
				JdocTypes: []vectorpb.JdocType{vectorpb.JdocType_ROBOT_SETTINGS},
			})
			if err != nil {
				w.Write([]byte(err.Error()))
				return
			}
			if len(resp.NamedJdocs) == 0 || resp.NamedJdocs[0].Doc == nil {
				w.Write([]byte("error: bot returned no jdocs"))
				return
			}
			if strings.Contains(resp.NamedJdocs[0].Doc.JsonDoc, "BStat.ReactedToTriggerWord") {
				time.Sleep(time.Second / 2)
				if i > 3 {
					logger.Println("Bot refuses to return RobotSettings jdoc...")
					logger.Println("Returned Jdoc: ", resp.NamedJdocs[0].Doc.JsonDoc)
					w.Write([]byte("error: bot refuses to return robotsettings"))
					return
				}
				i = i + 1
				continue
			}
			json := resp.NamedJdocs[0].Doc.JsonDoc
			var ajdoc vars.AJdoc
			ajdoc.DocVersion = resp.NamedJdocs[0].Doc.DocVersion
			ajdoc.FmtVersion = resp.NamedJdocs[0].Doc.FmtVersion
			ajdoc.JsonDoc = resp.NamedJdocs[0].Doc.JsonDoc
			thing := "vic:" + robotObj.ESN
			if old, ok := vars.GetJdoc(thing, "vic.RobotSettings"); !ok || old.DocVersion != ajdoc.DocVersion || old.JsonDoc != ajdoc.JsonDoc {
				vars.AddJdoc(thing, "vic.RobotSettings", ajdoc)
				logger.Println("Updating vic.RobotSettings (source: sdkapp)")
			}
			w.WriteHeader(http.StatusOK)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte(json))
			return
		}

	case r.URL.Path == "/api-sdk/play_sound":
		file, _, err := r.FormFile("sound")
		if err != nil {
			println("Error retrieving the file:", err)
			return
		}
		defer file.Close()

		// Lê o conteúdo do arquivo em um slice de bytes
		pcmFile, err := io.ReadAll(file)
		if err != nil {
			println("Error reading the file:", err)
			return
		}

		var audioChunks [][]byte
		for len(pcmFile) >= 1024 {
			audioChunks = append(audioChunks, pcmFile[:1024])
			pcmFile = pcmFile[1024:]
		}

		audioClient, err := robot.Conn.ExternalAudioStreamPlayback(ctx)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		audioClient.SendMsg(&vectorpb.ExternalAudioStreamRequest{
			AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamPrepare{
				AudioStreamPrepare: &vectorpb.ExternalAudioStreamPrepare{
					AudioFrameRate: 8000,
					AudioVolume:    uint32(100),
				},
			},
		})

		for _, chunk := range audioChunks {
			audioClient.SendMsg(&vectorpb.ExternalAudioStreamRequest{
				AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamChunk{
					AudioStreamChunk: &vectorpb.ExternalAudioStreamChunk{
						AudioChunkSizeBytes: uint32(len(chunk)),
						AudioChunkSamples:   chunk,
					},
				},
			})
			time.Sleep(time.Millisecond * 60)
		}

		audioClient.SendMsg(&vectorpb.ExternalAudioStreamRequest{
			AudioRequestType: &vectorpb.ExternalAudioStreamRequest_AudioStreamComplete{
				AudioStreamComplete: &vectorpb.ExternalAudioStreamComplete{},
			},
		})

		return

	case r.URL.Path == "/api-sdk/get_battery":
		// Ensure the endpoint times out after 15 seconds
		ctx := r.Context() // Get the request context
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		resp, err := robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{})
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		jsonBytes, err := json.Marshal(resp)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprint(w, string(jsonBytes))
		return
	case r.URL.Path == "/api-sdk/time_format_12":
		if err := setSettingSDKintbool(robotObj, "clock_24_hour", "false"); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/time_format_24":
		if err := setSettingSDKintbool(robotObj, "clock_24_hour", "true"); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/temp_c":
		if err := setSettingSDKintbool(robotObj, "temp_is_fahrenheit", "false"); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/temp_f":
		if err := setSettingSDKintbool(robotObj, "temp_is_fahrenheit", "true"); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprintf(w, "done")
		return
	case r.URL.Path == "/api-sdk/assume_behavior_control":
		priority := r.FormValue("priority")
		if wait := r.FormValue("wait"); wait == "true" || wait == "1" {
			if err := assumeBehaviorControlWait(r.Context(), robotObj, priority, bcGrantWaitTimeout); err != nil {
				http.Error(w, "could not acquire behavior control: "+err.Error(), http.StatusConflict)
				return
			}
		} else {
			assumeBehaviorControl(robotObj, priority)
		}
		fmt.Fprint(w, "success")
		return
	case r.URL.Path == "/api-sdk/release_behavior_control":
		releaseBehaviorControl(robotObj)
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/say_text":
		if len([]rune(r.FormValue("text"))) >= 600 {
			fmt.Fprint(w, "error: text is too long")
			return
		}
		robot.Conn.SayText(
			ctx,
			&vectorpb.SayTextRequest{
				DurationScalar: 1,
				UseVectorVoice: true,
				Text:           r.FormValue("text"),
			},
		)
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/move_wheels":
		lw, _ := strconv.Atoi(r.FormValue("lw"))
		rw, _ := strconv.Atoi(r.FormValue("rw"))
		motionCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		client := liveSDKMotionClient{robotObj: robotObj}
		err := botconn.DriveManualWheels(motionCtx, robotObj.ESN, lw != 0 || rw != 0, lw > 0 || rw > 0, client.StopAllMotors, func(ctx context.Context) error {
			return client.DriveWheels(ctx, &vectorpb.DriveWheelsRequest{
				LeftWheelMmps:   float32(lw),
				RightWheelMmps:  float32(rw),
				LeftWheelMmps2:  float32(lw),
				RightWheelMmps2: float32(rw),
			})
		})
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
		}
		return
	case r.URL.Path == "/api-sdk/move_lift":
		speed, _ := strconv.Atoi(r.FormValue("speed"))
		robot.Conn.MoveLift(
			ctx,
			&vectorpb.MoveLiftRequest{
				SpeedRadPerSec: float32(speed),
			},
		)
		fmt.Fprintf(w, "")
		return
	case r.URL.Path == "/api-sdk/move_head":
		speed, _ := strconv.Atoi(r.FormValue("speed"))
		robot.Conn.MoveHead(
			ctx,
			&vectorpb.MoveHeadRequest{
				SpeedRadPerSec: float32(speed),
			},
		)
		fmt.Fprintf(w, "")
		return
	case r.URL.Path == "/api-sdk/get_faces":
		resp, err := robot.Conn.RequestEnrolledNames(
			ctx,
			&vectorpb.RequestEnrolledNamesRequest{})
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		bytes, _ := json.Marshal(resp.Faces)
		fmt.Fprint(w, string(bytes))
		return
	case r.URL.Path == "/api-sdk/rename_face":
		id := r.FormValue("id")
		oldname := r.FormValue("oldname")
		newname := r.FormValue("newname")
		idInt, _ := strconv.Atoi(id)
		idInt32 := int32(idInt)
		_, err := robot.Conn.UpdateEnrolledFaceByID(
			ctx,
			&vectorpb.UpdateEnrolledFaceByIDRequest{
				FaceId:  idInt32,
				OldName: oldname,
				NewName: newname,
			})
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/delete_face":
		id := r.FormValue("id")
		idInt, _ := strconv.Atoi(id)
		idInt32 := int32(idInt)
		_, err := robot.Conn.EraseEnrolledFaceByID(
			ctx,
			&vectorpb.EraseEnrolledFaceByIDRequest{
				FaceId: idInt32,
			})
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/speech_volume":
		// WallyOS: the loudness of his voice only, 0 (mute) to 10 (other sounds keep the main volume)
		level, err := strconv.Atoi(r.FormValue("level"))
		if err != nil || level < 0 || level > 10 {
			fmt.Fprint(w, "level must be 0 to 10")
			return
		}
		_, err = robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_wally_speech_volume",
				Param:  strconv.Itoa(level),
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/fps60":
		// WallyOS: smoother animations (60 fps) on or off; the robot applies it after a restart
		param := "off"
		if r.FormValue("enable") == "true" {
			param = "on"
		}
		_, err := robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_wally_fps60",
				Param:  param,
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/brightness":
		// WallyOS: screen brightness auto, low, medium or high
		level := r.FormValue("level")
		if level != "auto" && level != "low" && level != "medium" && level != "high" {
			fmt.Fprint(w, "level must be auto, low, medium or high")
			return
		}
		_, err := robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_wally_brightness",
				Param:  level,
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/end_pause":
		// WallyOS: how long a pause ends a question (seconds, 0.2-1.5), for every robot on this wire-pod
		if r.FormValue("value") == "" {
			p := vars.Config().Wally.EndPause
			if p == 0 {
				p = 0.6
			}
			fmt.Fprintf(w, "%.1f", p)
			return
		}
		p, err := strconv.ParseFloat(r.FormValue("value"), 64)
		if err != nil || p < 0.2 || p > 1.5 {
			fmt.Fprint(w, "value must be 0.2 to 1.5")
			return
		}
		vars.UpdateConfig(func(c *vars.APIConfig) { c.Wally.EndPause = p })
		vars.WriteConfigToDisk()
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/wally_setting":
		// WallyOS settings kept on the robot (persistent/wally/<key>): question_len (3-15), speech_glow (on/off),
		// net_name (letters, digits, -), remote_log (host:port, off, or wire-pod for this wire-pod's
		// robot log store), startle_wait (0-3 s: how long he waits after a sudden sound before startling, in case
		// it is the wake word). The robot checks the value.
		key := r.FormValue("key")
		value := strings.TrimSpace(r.FormValue("value"))
		switch key {
		case "question_len", "speech_glow", "net_name", "remote_log", "startle_wait":
		default:
			fmt.Fprint(w, "unknown setting")
			return
		}
		if value == "" || len(value) > 64 || strings.ContainsAny(value, "= \t\r\n") {
			fmt.Fprint(w, "bad value")
			return
		}
		if key == "remote_log" && value == "wire-pod" {
			// the robot takes host:port or off: point it at this wire-pod's robot log store
			value = robotlog.WirePodTarget()
		}
		_, err := robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_wally_setting",
				Param:  key + "=" + value,
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/eye_size":
		// WallyOS: eye size small, medium, normal or large
		size := r.FormValue("size")
		if size != "small" && size != "medium" && size != "normal" && size != "large" {
			fmt.Fprint(w, "size must be small, medium, normal or large")
			return
		}
		_, err := robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_wally_eye_size",
				Param:  size,
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/add_face":
		name := r.FormValue("name")
		_, err := robot.Conn.AppIntent(
			ctx,
			&vectorpb.AppIntentRequest{
				Intent: "intent_meet_victor",
				Param:  name,
			},
		)
		if err != nil {
			fmt.Fprint(w, err.Error())
			return
		}
		fmt.Fprintf(w, "success")
		return
	case r.URL.Path == "/api-sdk/mirror_mode":
		enable := r.FormValue("enable")
		if enable == "true" {
			_, err := robot.Conn.EnableMirrorMode(
				ctx,
				&vectorpb.EnableMirrorModeRequest{
					Enable: true,
				},
			)
			if err != nil {
				fmt.Fprint(w, err)
				return
			}
		} else {
			_, err := robot.Conn.EnableMirrorMode(
				ctx,
				&vectorpb.EnableMirrorModeRequest{
					Enable: false,
				},
			)
			if err != nil {
				fmt.Fprint(w, err)
				return
			}
		}
		fmt.Fprint(w, "success")
		return
	case r.URL.Path == "/api-sdk/begin_event_stream":
		startEventStream(robotObj)
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/stop_event_stream":
		robotObj.events.stop()
		robotObj.setStimState(0)
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/get_stim_status":
		if robotObj.events.running() {
			fmt.Fprint(w, robotObj.StimState())
			return
		}
		fmt.Fprint(w, "error: must start event stream")
		return
	case r.URL.Path == "/api-sdk/begin_cam_stream":
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/stop_cam_stream":
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/get_image_ids":
		var photoIds []uint32
		resp, err := robot.Conn.PhotosInfo(
			ctx,
			&vectorpb.PhotosInfoRequest{},
		)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		for _, photo := range resp.PhotoInfos {
			photoIds = append(photoIds, photo.PhotoId)
		}
		writeBytes, _ := json.Marshal(photoIds)
		w.Write(writeBytes)
		return
	case r.URL.Path == "/api-sdk/get_image":
		id, err := strconv.Atoi(r.FormValue("id"))
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		resp, err := robot.Conn.Photo(
			ctx,
			&vectorpb.PhotoRequest{
				PhotoId: uint32(id),
			},
		)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		w.Write(resp.Image)
		return
	case r.URL.Path == "/api-sdk/get_image_thumb":
		id, err := strconv.Atoi(r.FormValue("id"))
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		resp, err := robot.Conn.Thumbnail(
			ctx,
			&vectorpb.ThumbnailRequest{
				PhotoId: uint32(id),
			},
		)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		w.Write(resp.Image)
		return
	case r.URL.Path == "/api-sdk/delete_image":
		id, err := strconv.Atoi(r.FormValue("id"))
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		_, err = robot.Conn.DeletePhoto(
			ctx,
			&vectorpb.DeletePhotoRequest{
				PhotoId: uint32(id),
			},
		)
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/get_robot_stats":
		resp, err := robot.Conn.PullJdocs(ctx,
			&vectorpb.PullJdocsRequest{
				JdocTypes: []vectorpb.JdocType{vectorpb.JdocType_ROBOT_LIFETIME_STATS},
			})
		if err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		jdocs := resp.GetNamedJdocs()
		if len(jdocs) == 0 {
			fmt.Fprint(w, "error: bot returned no jdocs")
			return
		}
		w.Write([]byte(jdocs[0].GetDoc().GetJsonDoc()))
		return
	case r.URL.Path == "/api-sdk/print_robot_info":
		fmt.Fprintf(w, "Serial: %s\nAddress: %s\n", robotObj.ESN, robotObj.Target)
		return
	case r.URL.Path == "/api-sdk/disconnect":
		removeRobot(robotObj)
		fmt.Fprint(w, "done")
		return
	case r.URL.Path == "/api-sdk/take_photo":
		// the robot takes photos only as a voice intent: queue it, then wake him so his next request gets it
		wirepod_ttr.QueueIntent(robotObj.ESN, "intent_photo_take_extend", map[string]string{"entity_photo_selfie": ""})
		consoleURL := "http://" + net.JoinHostPort(vars.HostOnly(robotObj.Target), "8889") + "/consolevarset?key=FakeButtonPressType&value=singlePressDetected"
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(consoleURL)
		if err != nil {
			wirepod_ttr.DropQueuedIntent(robotObj.ESN)
			fmt.Fprint(w, "error: couldn't wake him: "+err.Error())
			return
		}
		resp.Body.Close()
		fmt.Fprint(w, "success")
		return
	case r.URL.Path == "/api-sdk/trigger_wake_word":
		robotIP := vars.HostOnly(robotObj.Target)
		consoleURL := "http://" + net.JoinHostPort(robotIP, "8889") + "/consolevarset?key=FakeButtonPressType&value=singlePressDetected"

		client := &http.Client{
			Timeout: 10 * time.Second,
		}

		// The robot treats this as a single press on his back. On WallyOS the back button can be set to
		// something else (Home Assistant, mute, time and weather): it is set to "listen" for this press and
		// put back right after, so the button always makes him listen.
		restore := ""
		if rep := wallyReport(robotObj.ESN); hasFeature(rep, "button_press") {
			if cur := robotSettings(robotObj.ESN).BackButton.Value; cur != "listen" {
				if err := sendWallySetting(robotObj.ESN, "button_press", "listen"); err == nil {
					restore = cur
					time.Sleep(700 * time.Millisecond)
				}
			}
		}
		if restore != "" {
			defer func() {
				go func() {
					time.Sleep(time.Second)
					if err := sendWallySetting(robotObj.ESN, "button_press", restore); err != nil {
						logger.Println("Hey Wally button: couldn't put the back button back to " + restore + ": " + err.Error())
					}
				}()
			}()
		}

		resp, err := client.Get(consoleURL)
		if err != nil {
			http.Error(w, "Failed to trigger wake word: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			http.Error(w, "Consolevars returned error", resp.StatusCode)
			return
		}

		fmt.Fprint(w, "success")
		return
	}
}

// deleteBotViaSerial removes a bot from jdocs.json (entries whose thing is
// "vic:<serial>") and from botSdkInfo.json (robots whose esn matches), removes
// its session cert and recurring info entry, and drops any live SDK connection.
func deleteBotViaSerial(serial string) error {
	serial = strings.TrimSpace(serial)
	if serial == "" {
		return fmt.Errorf("serial is required")
	}
	// serial is used in a file path below, so it must be a plain file name
	if serial == "." || serial == ".." || filepath.Base(serial) != serial || strings.ContainsAny(serial, `/\`) {
		return fmt.Errorf("invalid serial")
	}

	// drop live connection, if any
	robotsMu.Lock()
	var live *Robot
	for esn, r := range robots {
		if strings.EqualFold(esn, serial) {
			live = r
			delete(robots, esn)
		}
	}
	robotsMu.Unlock()
	if live != nil {
		live.close()
	}

	// jdocs.json: del(.[] | select(.thing == "vic:<serial>"))
	vars.DeleteData("vic:" + serial)

	// botSdkInfo.json: .robots |= map(select(.esn != serial))
	err := vars.UpdateBotInfo(func(b *vars.RobotInfoStore) {
		kept := make([]vars.BotInfoRobot, 0, len(b.Robots))
		for _, bot := range b.Robots {
			if !strings.EqualFold(bot.Esn, serial) {
				kept = append(kept, bot)
			}
		}
		b.Robots = kept
	})
	if err != nil {
		return fmt.Errorf("failed to update bot info: %w", err)
	}

	// session-certs/<serial> and the in-memory recurring info built from it
	if err := os.Remove(filepath.Join(vars.SessionCertPath, serial)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove session cert: %w", err)
	}
	vars.RemoveFromRInfo(serial)

	logger.Println("Deleted bot " + serial)
	return nil
}

func startEventStream(robot *Robot) {
	ctx, done, _ := robot.events.start(robot.Ctx)
	go func() {
		defer done()
		client, err := robot.Vector.Conn.EventStream(
			ctx,
			&vectorpb.EventRequest{
				ListType: &vectorpb.EventRequest_WhiteList{
					WhiteList: &vectorpb.FilterList{
						List: []string{"stimulation_info"},
					},
				},
				ConnectionId: "wirepod",
			},
		)
		if err != nil {
			logger.Println("Event stream error: ", err)
			return
		}
		for {
			resp, err := client.Recv()
			if err != nil {
				return
			}
			stimInfo := resp.GetEvent().GetStimulationInfo()
			if strings.Contains(fmt.Sprint(stimInfo), "velocity") {
				robot.setStimState(stimInfo.Value)
			}
		}
	}()
}

func DisableCachingAndSniffing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate;")
		w.Header().Set("pragma", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func BeginServer() {
	scripting.RegisterScriptingAPI()
	if os.Getenv("JDOCS_PINGER_ENABLED") == "false" {
		PingerEnabled = false
		logger.Println("Jdocs pinger has been disabled")
	}
	http.HandleFunc("/api-sdk/", SdkapiHandler)
	http.HandleFunc("/api-sdk/quiet_mode", handleQuietMode)
	if quietModeConfigured() {
		go startQuietModeFromDisk()
	}
	http.HandleFunc("/api-sdk/cryo_mute", handleCryoMute)
	if cryoConfigured() {
		startCryoMuteFromDisk()
	}
	http.HandleFunc("/api-sdk/backlight", handleBacklight)
	http.HandleFunc("/api-sdk/mic_mute", handleMicMute)
	http.HandleFunc("/api-sdk/robot_state", robotStateHandler)
	http.HandleFunc("/api-sdk/basal_map", handleBasalMap)
	if os.Getenv("WIREPOD_MAP_RETENTION") == "1" {
		startBasalMapFromDisk()
	}
	http.HandleFunc("/api-ha/", haHandler)
	http.HandleFunc("/delete_bot", func(w http.ResponseWriter, r *http.Request) {
		if err := deleteBotViaSerial(r.FormValue("serial")); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		fmt.Fprint(w, "success")
	})
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		serverFiles = filepath.Join(vars.AndroidPath, "/static/webroot")
	}
	fileServer := http.FileServer(http.Dir(serverFiles))
	http.Handle("/sdk-app", DisableCachingAndSniffing(fileServer))
	// in jdocspinger.go
	http.HandleFunc("/ok:80", connCheck)
	http.HandleFunc("/ok", connCheck)
	InitJdocsPinger()
	// camstream
	http.HandleFunc("/cam-stream", camStreamHandler)
	logger.Println("Starting SDK app")
	fmt.Printf("Starting server at port 80 for connCheck\n")
	ipAddr := vars.GetOutboundIP().String()
	logger.Println("\033[1;36mConfiguration page: http://" + ipAddr + ":" + vars.WebPort + "\033[0m")
	if runtime.GOOS != "android" {
		checkMux := http.NewServeMux()
		checkMux.HandleFunc("/ok:80", connCheck)
		checkMux.HandleFunc("/ok", connCheck)
		srv := &http.Server{
			Addr:              ":80",
			Handler:           checkMux,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       2 * time.Minute,
		}
		if err := srv.ListenAndServe(); err != nil {
			if vars.Packaged {
				logger.WarnMsg("A process is using port 80. Wire-pod will keep running, but connCheck functionality will not work, so your bot may not always stay connected to your wire-pod instance.")
			}
			logger.Println("A process is already using port 80 - connCheck functionality will not work")
		}
	}
}

func rgbToBytes(rgbValues [][][3]uint8) ([]byte, error) {
	var buffer bytes.Buffer

	for _, row := range rgbValues {
		for _, pixel := range row {
			// Directly add the R, G and B values ​​to the buffer
			buffer.WriteByte(pixel[0]) // R
			buffer.WriteByte(pixel[1]) // G
			buffer.WriteByte(pixel[2]) // B
		}
	}

	return buffer.Bytes(), nil
}
func imageToBytes(img image.Image) ([]byte, error) {
	bounds := img.Bounds()
	var buffer bytes.Buffer

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			// Obtém a cor do pixel
			c := img.At(x, y)
			r, g, b, _ := c.RGBA() // Ignorando o valor Alpha

			// Converte de uint32 para uint8
			buffer.WriteByte(uint8(r >> 8))
			buffer.WriteByte(uint8(g >> 8))
			buffer.WriteByte(uint8(b >> 8))
		}
	}

	return buffer.Bytes(), nil
}

func resizeImage(original image.Image, width, height int) image.Image {
	if width <= 0 || height <= 0 {
		return original
	}

	newImage := image.NewRGBA(image.Rect(0, 0, width, height))

	scaleX := float64(original.Bounds().Dx()) / float64(width)
	scaleY := float64(original.Bounds().Dy()) / float64(height)

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			srcX := int(float64(x) * scaleX)
			srcY := int(float64(y) * scaleY)
			newImage.Set(x, y, original.At(srcX, srcY))
		}
	}

	return newImage
}
