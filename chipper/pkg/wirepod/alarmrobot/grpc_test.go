package alarmrobot

// These tests exercise the SDK wire protocol against a simulated robot.
// A mid-alarm dismissal must send ExternalAudioStreamCancel and release control.

import (
	"context"
	"net"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type recSrv struct {
	vectorpb.UnimplementedExternalInterfaceServer
	mu           sync.Mutex
	audio        []string
	bc           []string
	sayCalled    int
	failPlayback bool
}

func (s *recSrv) add(dst *[]string, v string) { s.mu.Lock(); *dst = append(*dst, v); s.mu.Unlock() }

func (s *recSrv) snapshot() (audio, bc []string, say int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.audio), slices.Clone(s.bc), s.sayCalled
}

func (s *recSrv) BehaviorControl(st vectorpb.ExternalInterface_BehaviorControlServer) error {
	for range 100 {
		m, err := st.Recv()
		if err != nil {
			s.add(&s.bc, "streamEnd")
			return nil
		}
		switch {
		case m.GetControlRequest() != nil:
			s.add(&s.bc, "request")
			_ = st.Send(&vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlGrantedResponse{
				ControlGrantedResponse: &vectorpb.ControlGrantedResponse{}}})
		case m.GetControlRelease() != nil:
			s.add(&s.bc, "release")
			return nil
		}
	}
	return nil
}

func (s *recSrv) ExternalAudioStreamPlayback(st vectorpb.ExternalInterface_ExternalAudioStreamPlaybackServer) error {
	for range 100000 {
		m, err := st.Recv()
		if err != nil {
			s.add(&s.audio, "streamEnd")
			return nil
		}
		switch {
		case m.GetAudioStreamPrepare() != nil:
			s.add(&s.audio, "prepare")
		case m.GetAudioStreamCancel() != nil:
			s.add(&s.audio, "CANCEL")
		case m.GetAudioStreamComplete() != nil:
			s.add(&s.audio, "complete")
			if s.failPlayback {
				_ = st.Send(&vectorpb.ExternalAudioStreamResponse{AudioResponseType: &vectorpb.ExternalAudioStreamResponse_AudioStreamPlaybackFailyer{
					AudioStreamPlaybackFailyer: &vectorpb.ExternalAudioStreamPlaybackFailure{}}})
			}
		}
	}
	return nil
}

func (s *recSrv) SayText(ctx context.Context, _ *vectorpb.SayTextRequest) (*vectorpb.SayTextResponse, error) {
	s.mu.Lock()
	s.sayCalled++
	s.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func serveRobot(t *testing.T) (*recSrv, *vector.Vector) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	rs := &recSrv{}
	vectorpb.RegisterExternalInterfaceServer(srv, rs)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.Dial(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return rs, &vector.Vector{Conn: vectorpb.NewExternalInterfaceClient(conn)}
}

func testProvider(t *testing.T) *Provider {
	return &Provider{locks: map[string]chan struct{}{}, volume: newVolumeKeeper(filepath.Join(t.TempDir(), "v.json"))}
}

func waitSeen(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 400 {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestDismissMidToneSendsCancelThenRelease(t *testing.T) {
	for run := range 5 { // Repeat to exercise the timing-sensitive dismissal path.
		rs, robot := serveRobot(t)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
		err := testProvider(t).ringOn(ctx, robot, alarms.RingPlan{ESN: "x", PCM: make([]byte, 16000*2*5), Volume: 50, Say: "wake"})
		if err == nil {
			t.Fatalf("run %d: a cancelled ring must report the cancellation", run)
		}
		waitSeen(t, "cancel and release", func() bool {
			a, b, _ := rs.snapshot()
			return slices.Contains(a, "CANCEL") && slices.Contains(b, "release")
		})
		if _, _, say := rs.snapshot(); say != 0 {
			t.Fatalf("run %d: the message was spoken after the dismissal", run)
		}
	}
}

func TestDismissMidMessageSendsRelease(t *testing.T) {
	for run := range 5 {
		rs, robot := serveRobot(t)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			for range 400 {
				if _, _, n := rs.snapshot(); n > 0 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}()
		_ = testProvider(t).ringOn(ctx, robot, alarms.RingPlan{ESN: "x", Say: "wake up"})
		waitSeen(t, "release", func() bool { _, b, _ := rs.snapshot(); return slices.Contains(b, "release") })
		_ = run
	}
}

func TestNormalCycleSendsCompleteThenReleaseAndNoCancel(t *testing.T) {
	rs, robot := serveRobot(t)
	if err := testProvider(t).ringOn(context.Background(), robot, alarms.RingPlan{ESN: "x", PCM: make([]byte, 3200), Volume: 50}); err != nil {
		t.Fatal(err)
	}
	waitSeen(t, "release", func() bool { _, b, _ := rs.snapshot(); return slices.Contains(b, "release") })
	a, _, _ := rs.snapshot()
	if slices.Contains(a, "CANCEL") || !slices.Contains(a, "complete") || !slices.Contains(a, "prepare") {
		t.Fatalf("audio messages: %v", a)
	}
}

func TestToneTheRobotCouldNotPlayIsAnErrorNotASilentSuccess(t *testing.T) {
	rs, robot := serveRobot(t)
	rs.failPlayback = true
	err := testProvider(t).ringOn(context.Background(), robot, alarms.RingPlan{ESN: "x", PCM: make([]byte, 3200), Volume: 50})
	if err == nil {
		t.Fatal("a robot reporting playback failure must surface as an error (C18)")
	}
}

// PlayAnimation answers at once about the wake-up clip the alarm cut off, like a robot that was asleep.
func (s *recSrv) PlayAnimation(context.Context, *vectorpb.PlayAnimationRequest) (*vectorpb.PlayAnimationResponse, error) {
	return &vectorpb.PlayAnimationResponse{Animation: &vectorpb.Animation{Name: "anim_gotosleep_getout_01"}}, nil
}

func TestAlarmSoundOnASleepingRobotIsNotCutOff(t *testing.T) {
	_, robot := serveRobot(t)
	ctx, stop := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer stop()
	start := time.Now()
	if err := playOwnSound(ctx, robot); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 500*time.Millisecond {
		t.Fatalf("let go of him after %v, his alarm sound had only just started", d)
	}
}

func TestStaysAwakeBetweenTwoRings(t *testing.T) {
	defer func(f func(string) bool) { hearsWakeWordHeld = f }(hearsWakeWordHeld)
	tone := alarms.RingPlan{ESN: "x", PCM: make([]byte, 3200), Volume: 50}
	for name, hears := range map[string]bool{"held": true, "older robot": false} {
		hearsWakeWordHeld = func(string) bool { return hears }
		rs, robot := serveRobot(t)
		p := testProvider(t)
		for range 2 {
			if err := p.ringOn(context.Background(), robot, tone); err != nil {
				t.Fatal(name, err)
			}
		}
		_, bc, _ := rs.snapshot()
		if hears && !slices.Equal(bc, []string{"request"}) {
			t.Fatalf("%s: he must be held from the first ring to the second: %v", name, bc)
		}
		p.RingOver("x")
		waitSeen(t, name+": released", func() bool {
			_, bc, _ := rs.snapshot()
			return len(bc) > 0 && bc[len(bc)-1] == "release"
		})
	}

	// stopped in the middle of the second ring
	hearsWakeWordHeld = func(string) bool { return true }
	rs, robot := serveRobot(t)
	p := testProvider(t)
	if err := p.ringOn(context.Background(), robot, tone); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	tone.PCM = make([]byte, 16000*2*5)
	if err := p.ringOn(ctx, robot, tone); err == nil {
		t.Fatal("a stopped ring must say so")
	}
	waitSeen(t, "released at once", func() bool {
		_, bc, _ := rs.snapshot()
		return slices.Equal(bc, []string{"request", "release"})
	})
}
