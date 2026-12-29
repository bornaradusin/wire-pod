package sdkapp

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type fakeCamera struct {
	vectorpb.ExternalInterfaceClient
	mu      sync.Mutex
	enabled bool
	sets    []bool
	opens   int
	frame   []byte
}

func (c *fakeCamera) IsImageStreamingEnabled(context.Context, *vectorpb.IsImageStreamingEnabledRequest, ...grpc.CallOption) (*vectorpb.IsImageStreamingEnabledResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return &vectorpb.IsImageStreamingEnabledResponse{IsImageStreamingEnabled: c.enabled}, nil
}

func (c *fakeCamera) EnableImageStreaming(_ context.Context, req *vectorpb.EnableImageStreamingRequest, _ ...grpc.CallOption) (*vectorpb.EnableImageStreamingResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = req.GetEnable()
	c.sets = append(c.sets, c.enabled)
	return &vectorpb.EnableImageStreamingResponse{}, nil
}

func (c *fakeCamera) CameraFeed(ctx context.Context, _ *vectorpb.CameraFeedRequest, _ ...grpc.CallOption) (vectorpb.ExternalInterface_CameraFeedClient, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opens++
	if c.opens == 1 {
		return nil, io.EOF
	}
	return &fakeCameraFeed{ctx: ctx, frame: c.frame}, nil
}

func (c *fakeCamera) EventStream(context.Context, *vectorpb.EventRequest, ...grpc.CallOption) (vectorpb.ExternalInterface_EventStreamClient, error) {
	return nil, errors.New("event stream unavailable")
}

type fakeCameraFeed struct {
	vectorpb.ExternalInterface_CameraFeedClient
	ctx   context.Context
	frame []byte
}

func (f *fakeCameraFeed) Recv() (*vectorpb.CameraFeedResponse, error) {
	if f.frame != nil {
		frame := f.frame
		f.frame = nil
		return &vectorpb.CameraFeedResponse{Data: frame}, nil
	}
	<-f.ctx.Done()
	return nil, f.ctx.Err()
}

func TestCameraRecoversAndReleasesOnlyItsOwnStreaming(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		enabled bool
		sets    []bool
	}{
		{"viewer enabled streaming", false, []bool{true, true, false}},
		{"streaming was already enabled", true, []bool{true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &fakeCamera{enabled: tc.enabled, frame: jpg.Bytes()}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			robot := &Robot{Ctx: ctx, Vector: &vector.Vector{Conn: client}}
			frames, unsubscribe, err := robot.subscribeCam(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			robot.camMu.Lock()
			done := robot.camFeed.done
			robot.camMu.Unlock()
			select {
			case frame := <-frames:
				if _, err := jpeg.Decode(bytes.NewReader(frame)); err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("the replacement camera feed did not deliver a frame")
			}
			unsubscribe()
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("camera session did not clean up")
			}
			client.mu.Lock()
			defer client.mu.Unlock()
			if client.opens != 2 || !reflect.DeepEqual(client.sets, tc.sets) || client.enabled != tc.enabled {
				t.Fatalf("opens=%d enable calls=%v final enabled=%v", client.opens, client.sets, client.enabled)
			}
		})
	}
}

func TestCameraStartupTimeoutCancelsBlockedFeed(t *testing.T) {
	client := &fakeCamera{opens: 1}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	robot := &Robot{Ctx: ctx, Vector: &vector.Vector{Conn: client}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		robot.pumpCamera(&camFeed{ctx: ctx}, 20*time.Millisecond, time.Second)
	}()
	select {
	case <-done:
		if ctx.Err() != nil {
			t.Fatal("camera did not close until its parent context expired")
		}
	case <-ctx.Done():
		t.Fatal("blocked camera feed survived the startup timeout")
	}
}

func TestCameraRemainsAvailableInQuietMode(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)
	installQuietFixture(t, &quietFixture{})
	defaultQuietMgr.loaded = true
	defaultQuietMgr.persisted[quietFixtureSerial] = quietPersistEntry{Enabled: true}
	if !defaultQuietMgr.statusFor(quietFixtureSerial).Enabled {
		t.Fatal("quiet fixture did not enable Quiet mode")
	}
	if err := cameraModeGate(quietFixtureSerial); err != nil {
		t.Fatalf("Quiet mode blocked the camera: %v", err)
	}
	cryoGateMu.Lock()
	cryoMutedESNs[quietFixtureSerial] = true
	cryoGateMu.Unlock()
	if err := cameraModeGate(quietFixtureSerial); err == nil {
		t.Fatal("Cryosleep should block the camera")
	}
}

func TestCameraEnableUsesFirmwareWireField(t *testing.T) {
	for _, test := range []struct {
		enable bool
		wire   []byte
	}{
		{true, []byte{0x08, 0x01}},
		{false, nil},
	} {
		got, err := proto.Marshal(cameraStreamingRequest(test.enable))
		if err != nil || !bytes.Equal(got, test.wire) {
			t.Errorf("enable=%v: wire bytes %x, want %x, error %v", test.enable, got, test.wire, err)
		}
	}
}

func TestCameraRePrimesBeforeInitialFrameDeadline(t *testing.T) {
	client := &fakeCamera{opens: 1, enabled: true}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	robot := &Robot{Ctx: ctx, Vector: &vector.Vector{Conn: client}}
	robot.pumpCamera(&camFeed{ctx: ctx}, 80*time.Millisecond, time.Second)
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.sets) == 0 || !client.sets[0] {
		t.Fatal("camera was not re-primed when firmware reported enabled with no frames")
	}
}
