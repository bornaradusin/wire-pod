package sdkapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"google.golang.org/grpc"
)

const quietFixtureSerial = "00ab0001"

type quietFixture struct {
	mu      sync.Mutex
	volume  vectorpb.Volume
	writes  int
	readErr error
	held    bool
}

func (b *quietFixture) PullJdocs(context.Context, *vectorpb.PullJdocsRequest, ...grpc.CallOption) (*vectorpb.PullJdocsResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.readErr != nil {
		return nil, b.readErr
	}
	return &vectorpb.PullJdocsResponse{NamedJdocs: []*vectorpb.NamedJdoc{{
		JdocType: vectorpb.JdocType_ROBOT_SETTINGS,
		Doc:      &vectorpb.Jdoc{JsonDoc: fmt.Sprintf(`{"master_volume":%d}`, b.volume)},
	}}}, nil
}
func (b *quietFixture) UpdateSettings(_ context.Context, req *vectorpb.UpdateSettingsRequest, _ ...grpc.CallOption) (*vectorpb.UpdateSettingsResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.volume = req.GetSettings().GetMasterVolume()
	b.writes++
	return &vectorpb.UpdateSettingsResponse{}, nil
}
func (b *quietFixture) BehaviorControl(ctx context.Context, _ ...grpc.CallOption) (vectorpb.ExternalInterface_BehaviorControlClient, error) {
	return &quietFixtureStream{ctx: ctx, bot: b, responses: make(chan *vectorpb.BehaviorControlResponse, 1)}, nil
}
func (b *quietFixture) BatteryState(context.Context, *vectorpb.BatteryStateRequest, ...grpc.CallOption) (*vectorpb.BatteryStateResponse, error) {
	return &vectorpb.BatteryStateResponse{}, nil
}
func (b *quietFixture) Close() error { return nil }
func (b *quietFixture) snapshot() (vectorpb.Volume, bool, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.volume, b.held, b.writes
}

type quietFixtureStream struct {
	vectorpb.ExternalInterface_BehaviorControlClient
	ctx       context.Context
	bot       *quietFixture
	responses chan *vectorpb.BehaviorControlResponse
}

func (s *quietFixtureStream) Send(req *vectorpb.BehaviorControlRequest) error {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	if control := req.GetControlRequest(); control != nil {
		if control.Priority != vectorpb.ControlRequest_RESERVE_CONTROL {
			return errors.New("expected reserve control")
		}
		s.bot.held = true
		s.responses <- &vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlGrantedResponse{ControlGrantedResponse: &vectorpb.ControlGrantedResponse{}}}
	} else if req.GetControlRelease() != nil {
		s.bot.held = false
	}
	return nil
}
func (s *quietFixtureStream) Recv() (*vectorpb.BehaviorControlResponse, error) {
	select {
	case resp := <-s.responses:
		return resp, nil
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

func installQuietFixture(t *testing.T, bot *quietFixture) {
	t.Helper()
	t.Setenv("WIREPOD_QUIET_MODE", "1")
	dir := t.TempDir()
	oldPath, oldDialer, oldManager := quietStatePath, quietDialFn, defaultQuietMgr
	oldInfo, oldInfoPath := vars.GetBotInfo(), vars.BotInfoPath
	vars.BotInfoPath = filepath.Join(dir, "botSdkInfo.json")
	quietStatePath = filepath.Join(dir, "quietMode.json")
	quietDialFn = func(context.Context, quietTarget) (quietBotConn, error) { return bot, nil }
	defaultQuietMgr = newQuietManager()
	t.Cleanup(func() {
		defaultQuietMgr.stopAllWorkers()
		quietStatePath, quietDialFn, defaultQuietMgr = oldPath, oldDialer, oldManager
		_ = vars.UpdateBotInfo(func(info *vars.RobotInfoStore) { *info = oldInfo })
		vars.BotInfoPath = oldInfoPath
	})
	if err := vars.UpdateBotInfo(func(info *vars.RobotInfoStore) {
		info.Robots = []vars.BotInfoRobot{{Esn: quietFixtureSerial, IPAddress: "192.0.2.1", Activated: true}}
	}); err != nil {
		t.Fatal(err)
	}
}

func quietFixtureRequest(t *testing.T, method, query string, wantCode int) quietStatus {
	t.Helper()
	resp := httptest.NewRecorder()
	handleQuietMode(resp, httptest.NewRequest(method, "/api-sdk/quiet_mode?serial="+quietFixtureSerial+query, nil))
	if resp.Code != wantCode {
		t.Fatalf("%s returned %d, want %d: %s", method, resp.Code, wantCode, resp.Body.String())
	}
	var state quietStatus
	if wantCode == http.StatusOK {
		if err := json.Unmarshal(resp.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestQuietModePassiveReadAndRestore(t *testing.T) {
	for _, initial := range []vectorpb.Volume{vectorpb.Volume_MUTE, vectorpb.Volume_HIGH} {
		t.Run(initial.String(), func(t *testing.T) {
			bot := &quietFixture{volume: initial}
			installQuietFixture(t, bot)
			if state := quietFixtureRequest(t, http.MethodGet, "&enable=true", http.StatusOK); state.Enabled {
				t.Fatalf("GET unexpectedly enabled Quiet mode: %+v", state)
			}
			state := quietFixtureRequest(t, http.MethodPost, "&enable=true", http.StatusOK)
			if !state.Active || !state.HasSavedVolume || state.SavedVolume != int32(initial) {
				t.Fatalf("Quiet mode did not retain original volume: %+v", state)
			}
			if disk := newQuietManager().statusFor(quietFixtureSerial); !disk.Enabled || disk.SavedVolume != int32(initial) {
				t.Fatalf("saved state did not preserve the volume: %+v", disk)
			}
			state = quietFixtureRequest(t, http.MethodPost, "&enable=false", http.StatusOK)
			volume, held, writes := bot.snapshot()
			if state.Enabled || state.PendingRestore || held || volume != initial || writes != 2 {
				t.Fatalf("failed to restore state: %+v, volume %v, held %v, writes %d", state, volume, held, writes)
			}
		})
	}
}

func TestQuietModeRequiresAnOriginalVolume(t *testing.T) {
	bot := &quietFixture{volume: vectorpb.Volume_HIGH, readErr: errors.New("settings unavailable")}
	installQuietFixture(t, bot)
	state := quietFixtureRequest(t, http.MethodPost, "&enable=true", http.StatusOK)
	if state.LastError == "" || state.Active || state.HasSavedVolume {
		t.Fatalf("unexpected state: %+v", state)
	}
	if got, _, writes := bot.snapshot(); got != vectorpb.Volume_HIGH || writes != 0 {
		t.Fatalf("volume changed without a backup: %v, %d writes", got, writes)
	}
}

func TestQuietModePreservesUnreadableState(t *testing.T) {
	installQuietFixture(t, &quietFixture{})
	const invalid = `{"broken":`
	if err := os.WriteFile(quietStatePath, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	state := quietFixtureRequest(t, http.MethodPost, "&enable=true", http.StatusOK)
	if state.Enabled || state.LastError == "" {
		t.Fatalf("unexpected state: %+v", state)
	}
	if data, err := os.ReadFile(quietStatePath); err != nil || string(data) != invalid {
		t.Fatalf("changed unreadable state: %q, %v", data, err)
	}
}

func TestQuietModeIsOptIn(t *testing.T) {
	t.Setenv("WIREPOD_QUIET_MODE", "")
	quietFixtureRequest(t, http.MethodGet, "", http.StatusNotFound)
}
