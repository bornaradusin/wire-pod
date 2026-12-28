package sdkapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

const (
	cameraStartupTimeout = 8 * time.Second
	cameraIdleTimeout    = 6 * time.Second
	cameraQueryTimeout   = 2 * time.Second
	cameraMaxViewers     = 16
)

var errCameraAsleep = errors.New("robot is asleep")

func cameraModeGate(esn string) error {
	if IsCryoMuted(esn) {
		return errors.New("robot is in Cryosleep")
	}
	if quietModeConfigured() {
		st := defaultQuietMgr.statusFor(esn)
		if st.Enabled || st.Active || st.HoldingReserve {
			return errors.New("robot is in Quiet mode")
		}
	}
	return nil
}

func stopPodCamera(esn string) {
	robotsMu.Lock()
	robot := robots[esn]
	robotsMu.Unlock()
	if robot != nil {
		robot.camMu.Lock()
		if robot.camFeed != nil {
			robot.camFeed.cancel()
		}
		robot.camMu.Unlock()
	}
}

type camFeed struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	subs   map[chan []byte]bool
}

func (r *Robot) subscribeCam(request context.Context, force bool) (<-chan []byte, func(), error) {
	for {
		r.camMu.Lock()
		if err := request.Err(); err != nil {
			r.camMu.Unlock()
			return nil, nil, err
		}
		if err := cameraModeGate(r.ESN); err != nil {
			r.camMu.Unlock()
			return nil, nil, err
		}
		f := r.camFeed
		if f != nil && f.ctx.Err() != nil {
			r.camMu.Unlock()
			select {
			case <-request.Done():
				return nil, nil, request.Err()
			case <-f.done:
				continue
			}
		}
		if f == nil {
			ctx, cancel := context.WithCancel(r.Ctx)
			f = &camFeed{ctx: ctx, cancel: cancel, done: make(chan struct{}), subs: make(map[chan []byte]bool)}
			r.camFeed = f
			go r.runCamFeed(f)
		}
		if len(f.subs) >= cameraMaxViewers {
			r.camMu.Unlock()
			return nil, nil, errors.New("camera viewer limit reached")
		}
		ch := make(chan []byte, 1)
		f.subs[ch] = force
		r.camMu.Unlock()
		return ch, func() {
			r.camMu.Lock()
			defer r.camMu.Unlock()
			if _, ok := f.subs[ch]; !ok {
				return
			}
			delete(f.subs, ch)
			if len(f.subs) == 0 {
				f.cancel()
			}
		}, nil
	}
}

func (r *Robot) cameraStateStream(ctx context.Context, clientID string) (vectorpb.ExternalInterface_EventStreamClient, error) {
	return r.Vector.Conn.EventStream(ctx, &vectorpb.EventRequest{
		ListType:     &vectorpb.EventRequest_WhiteList{WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}}},
		ConnectionId: clientID,
	})
}

func (r *Robot) cameraAwake(ctx context.Context) error {
	sampleCtx, cancel := context.WithTimeout(ctx, cameraQueryTimeout)
	defer cancel()
	events, err := r.cameraStateStream(sampleCtx, "wirepod-camera-check")
	if err != nil {
		return err
	}
	for sampleCtx.Err() == nil {
		resp, err := events.Recv()
		if err != nil {
			return err
		}
		if state := resp.GetEvent().GetRobotState(); state != nil {
			if cameraAsleep(state) {
				return errCameraAsleep
			}
			return nil
		}
	}
	return sampleCtx.Err()
}

func cameraAsleep(state *vectorpb.RobotState) bool {
	return state.GetStatus()&uint32(vectorpb.RobotStatus_ROBOT_STATUS_CALM_POWER_MODE) != 0
}

func (r *Robot) watchCameraSleep(f *camFeed) {
	events, err := r.cameraStateStream(f.ctx, "wirepod-camera-watch")
	if err != nil {
		return
	}
	for f.ctx.Err() == nil {
		resp, err := events.Recv()
		if err != nil {
			return
		}
		if !cameraAsleep(resp.GetEvent().GetRobotState()) {
			continue
		}
		r.camMu.Lock()
		for ch, forced := range f.subs {
			if !forced {
				select {
				case <-ch:
				default:
				}
				delete(f.subs, ch)
				close(ch)
			}
		}
		if len(f.subs) == 0 {
			f.cancel()
		}
		r.camMu.Unlock()
	}
}

func (r *Robot) setCameraStreaming(ctx context.Context, enabled bool) error {
	ctx, cancel := context.WithTimeout(ctx, cameraQueryTimeout)
	defer cancel()
	_, err := r.Vector.Conn.EnableImageStreaming(ctx, &vectorpb.EnableImageStreamingRequest{Enable: enabled})
	return err
}

func (r *Robot) startCameraStreaming(ctx context.Context, reprime bool) bool {
	queryCtx, cancel := context.WithTimeout(ctx, cameraQueryTimeout)
	defer cancel()
	status, err := r.Vector.Conn.IsImageStreamingEnabled(queryCtx, &vectorpb.IsImageStreamingEnabledRequest{})
	if err != nil || status == nil {
		return false
	}
	wasEnabled := status.GetIsImageStreamingEnabled()
	if wasEnabled && !reprime {
		return false
	}
	return r.setCameraStreaming(ctx, true) == nil && !wasEnabled
}

func (r *Robot) runCamFeed(f *camFeed) {
	owned := false
	defer func() {
		f.cancel()
		if owned {
			_ = r.setCameraStreaming(context.Background(), false)
		}
		r.camMu.Lock()
		if r.camFeed == f {
			r.camFeed = nil
		}
		for ch := range f.subs {
			close(ch)
		}
		clear(f.subs)
		close(f.done)
		r.camMu.Unlock()
	}()
	go r.watchCameraSleep(f)
	for attempt := 0; attempt < 2 && f.ctx.Err() == nil; attempt++ {
		if r.startCameraStreaming(f.ctx, attempt > 0) {
			owned = true
		}
		r.pumpCamera(f, cameraStartupTimeout, cameraIdleTimeout)
	}
}

func (r *Robot) pumpCamera(f *camFeed, startupTimeout, idleTimeout time.Duration) {
	ctx, cancel := context.WithCancel(f.ctx)
	frames := make(chan []byte, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.cameraFrames(ctx, frames)
	}()
	defer func() {
		cancel()
		<-ended
	}()
	timeout := time.NewTimer(startupTimeout)
	defer timeout.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timeout.C:
			return
		case frame, ok := <-frames:
			if !ok || ctx.Err() != nil {
				return
			}
			r.publishCameraFrame(f, frame)
			if !timeout.Stop() {
				<-timeout.C
			}
			timeout.Reset(idleTimeout)
		}
	}
}

func (r *Robot) cameraFrames(ctx context.Context, frames chan<- []byte) {
	defer close(frames)
	feed, err := r.Vector.Conn.CameraFeed(ctx, &vectorpb.CameraFeedRequest{})
	if err != nil {
		return
	}
	for ctx.Err() == nil {
		resp, err := feed.Recv()
		if err != nil {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(resp.GetData()))
		if err != nil {
			continue
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 50}); err != nil {
			continue
		}
		select {
		case frames <- buf.Bytes():
		case <-ctx.Done():
			return
		}
	}
}

func (r *Robot) publishCameraFrame(f *camFeed, frame []byte) {
	r.touch()
	r.camMu.Lock()
	defer r.camMu.Unlock()
	if f.ctx.Err() != nil || cameraModeGate(r.ESN) != nil {
		f.cancel()
		return
	}
	for ch := range f.subs {
		select {
		case <-ch:
		default:
		}
		ch <- frame
	}
}

func camStreamHandler(w http.ResponseWriter, r *http.Request) {
	serial := r.URL.Query().Get("serial")
	if err := cameraModeGate(serial); err != nil {
		http.Error(w, err.Error(), http.StatusLocked)
		return
	}
	robot, err := getRobot(serial)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	force := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "true")
	if !force && errors.Is(robot.cameraAwake(r.Context()), errCameraAsleep) {
		http.Error(w, errCameraAsleep.Error(), http.StatusConflict)
		return
	}

	frames, unsubscribe, err := robot.subscribeCam(r.Context(), force)
	if err != nil {
		if r.Context().Err() == nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		}
		return
	}
	defer unsubscribe()
	flusher, _ := w.(http.Flusher)
	started := false
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, ok := <-frames:
			if err := cameraModeGate(robot.ESN); err != nil {
				if !started {
					http.Error(w, err.Error(), http.StatusLocked)
				}
				return
			}
			if !ok {
				if !started {
					http.Error(w, "camera did not provide a frame", http.StatusBadGateway)
				}
				return
			}
			if !started {
				w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
				started = true
			}
			if _, err := fmt.Fprintf(w, "--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame)); err != nil {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			if _, err := fmt.Fprint(w, "\r\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}
