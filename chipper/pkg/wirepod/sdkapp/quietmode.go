package sdkapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"google.golang.org/grpc"
)

const (
	quietMaxJdocItems     = 16
	quietMaxJSONBodyBytes = 1024
)

var (
	quietStatePath        = ""
	quietDialTimeout      = 2 * time.Second
	quietRPCTimeout       = 3 * time.Second
	quietInitialWait      = 2500 * time.Millisecond
	quietShutdownWait     = 1500 * time.Millisecond
	quietRetryMin         = 2 * time.Second
	quietRetryMax         = 30 * time.Second
	quietRegainDelay      = 2 * time.Second
	quietKeepalivePeriod  = 60 * time.Second
	quietKeepaliveTimeout = 5 * time.Second
	quietDialFn           = defaultQuietDialer
)

type quietTarget struct {
	ESN    string
	Target string
}

type quietBotConn interface {
	PullJdocs(ctx context.Context, req *vectorpb.PullJdocsRequest, opts ...grpc.CallOption) (*vectorpb.PullJdocsResponse, error)
	UpdateSettings(ctx context.Context, req *vectorpb.UpdateSettingsRequest, opts ...grpc.CallOption) (*vectorpb.UpdateSettingsResponse, error)
	BehaviorControl(ctx context.Context, opts ...grpc.CallOption) (vectorpb.ExternalInterface_BehaviorControlClient, error)
	BatteryState(ctx context.Context, req *vectorpb.BatteryStateRequest, opts ...grpc.CallOption) (*vectorpb.BatteryStateResponse, error)
	Close() error
}

type sharedQuietBotConn struct {
	vectorpb.ExternalInterfaceClient
	esn string
}

// UpdateSettings only carries the volume here; see SetRobotVolume for why it doesn't use the SDK's call.
func (c sharedQuietBotConn) UpdateSettings(ctx context.Context, req *vectorpb.UpdateSettingsRequest, _ ...grpc.CallOption) (*vectorpb.UpdateSettingsResponse, error) {
	if err := SetRobotVolume(ctx, c.esn, int32(req.GetSettings().GetMasterVolume())); err != nil {
		return nil, err
	}
	return &vectorpb.UpdateSettingsResponse{}, nil
}

// Closing a Quiet worker must leave the shared SDK connection available to other callers.
func (sharedQuietBotConn) Close() error { return nil }

func defaultQuietDialer(ctx context.Context, tgt quietTarget) (quietBotConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	robot, err := botconn.Get(tgt.ESN)
	if err != nil {
		return nil, err
	}
	return sharedQuietBotConn{robot.Conn, tgt.ESN}, nil
}

func quietControlRequest() *vectorpb.BehaviorControlRequest {
	return &vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRequest{
		ControlRequest: &vectorpb.ControlRequest{Priority: vectorpb.ControlRequest_RESERVE_CONTROL},
	}}
}

func quietControlRelease() *vectorpb.BehaviorControlRequest {
	return &vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRelease{
		ControlRelease: &vectorpb.ControlRelease{},
	}}
}

type quietPersistEntry struct {
	Enabled        bool   `json:"enabled"`
	SavedVolume    int32  `json:"saved_volume"`
	HasSavedVolume bool   `json:"has_saved_volume"`
	PendingRestore bool   `json:"pending_restore"`
	UpdatedAt      string `json:"updated_at"`
}

type quietRuntime struct {
	holdingReserve bool
	muted          bool
	reachable      bool
	lastError      string
	worker         *quietWorker
}

type quietWorker struct {
	gen        uint64
	stopCh     chan struct{}
	stopOnce   sync.Once
	cancel     context.CancelFunc
	done       chan struct{}
	settled    chan struct{}
	settleOnce sync.Once
}

func (w *quietWorker) requestStop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
}

func (w *quietWorker) markSettled() {
	w.settleOnce.Do(func() { close(w.settled) })
}

func (w *quietWorker) stopRequested() bool {
	select {
	case <-w.stopCh:
		return true
	default:
		return false
	}
}

type quietStatus struct {
	Serial         string `json:"serial"`
	Enabled        bool   `json:"enabled"`
	Active         bool   `json:"active"`
	HoldingReserve bool   `json:"holding_reserve"`
	Muted          bool   `json:"muted"`
	RobotReachable bool   `json:"robot_reachable"`
	HasSavedVolume bool   `json:"has_saved_volume"`
	SavedVolume    int32  `json:"saved_volume"`
	PendingRestore bool   `json:"pending_restore"`
	LastError      string `json:"last_error,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type quietManager struct {
	mu        sync.Mutex
	opMu      sync.Mutex
	loaded    bool
	loadErr   error
	nextGen   uint64
	persisted map[string]quietPersistEntry
	runtime   map[string]*quietRuntime
}

var defaultQuietMgr = newQuietManager()

func newQuietManager() *quietManager {
	return &quietManager{
		persisted: map[string]quietPersistEntry{},
		runtime:   map[string]*quietRuntime{},
	}
}

func quietStateFilePath() string {
	if quietStatePath != "" {
		return quietStatePath
	}
	return filepath.Join(vars.JdocsDir, "quietMode.json")
}

func isValidSerialASCII(serial string) bool {
	if serial == "" || len(serial) > 32 {
		return false
	}
	for i := 0; i < len(serial); i++ {
		c := serial[i]
		isDigit := c >= '0' && c <= '9'
		isLower := c >= 'a' && c <= 'z'
		isUpper := c >= 'A' && c <= 'Z'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

func quietResolveTarget(serial string) (quietTarget, bool) {
	info := vars.GetBotInfo()
	want := strings.ToLower(strings.TrimSpace(serial))
	for i := 0; i < len(info.Robots) && i < 64; i++ {
		bot := info.Robots[i]
		if !strings.EqualFold(strings.TrimSpace(bot.Esn), want) {
			continue
		}
		return quietTarget{ESN: want, Target: strings.TrimSpace(bot.IPAddress)}, true
	}
	return quietTarget{}, false
}

func (m *quietManager) loadLocked() {
	if m.loaded {
		return
	}
	m.loaded = true
	raw, err := os.ReadFile(quietStateFilePath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.loadErr = errors.New("cannot read the saved Quiet mode state")
		}
		return
	}
	var disk map[string]quietPersistEntry
	if err := json.Unmarshal(raw, &disk); err != nil {
		m.loadErr = errors.New("the saved Quiet mode state is invalid")
		logger.Println("Quiet mode: saved state is invalid")
		return
	}
	for k, v := range disk {
		m.persisted[strings.ToLower(strings.TrimSpace(k))] = v
	}
}

func (m *quietManager) saveLocked() error {
	if m.loadErr != nil {
		return m.loadErr
	}
	path := quietStateFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m.persisted, "", "  ")
	if err != nil {
		return err
	}
	return vars.WriteFileAtomic(path, append(raw, '\n'), 0o600)
}

func (m *quietManager) ensureRuntimeLocked(esn string) *quietRuntime {
	rt, ok := m.runtime[esn]
	if !ok {
		rt = &quietRuntime{}
		m.runtime[esn] = rt
	}
	return rt
}

func (m *quietManager) statusFor(serial string) quietStatus {
	esn := strings.ToLower(strings.TrimSpace(serial))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	p := m.persisted[esn]
	rt := m.runtime[esn]
	st := quietStatus{
		Serial:         esn,
		Enabled:        p.Enabled,
		HasSavedVolume: p.HasSavedVolume,
		SavedVolume:    p.SavedVolume,
		PendingRestore: p.PendingRestore,
		UpdatedAt:      p.UpdatedAt,
	}
	if rt != nil {
		st.HoldingReserve = rt.holdingReserve
		st.Muted = rt.muted
		st.RobotReachable = rt.reachable
		st.Active = p.Enabled && rt.holdingReserve && rt.muted
		st.LastError = rt.lastError
	}
	if m.loadErr != nil {
		st.LastError = m.loadErr.Error()
	}
	return st
}

func (m *quietManager) setState(serial string, enable bool) quietStatus {
	esn := strings.ToLower(strings.TrimSpace(serial))
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if enable {
		return m.enableQuiet(esn)
	}
	return m.disableQuiet(esn)
}

func (m *quietManager) stopWorkerAndWait(esn string) bool {
	m.mu.Lock()
	m.loadLocked()
	rt := m.ensureRuntimeLocked(esn)
	w := rt.worker
	if w != nil {
		rt.worker = nil
	}
	m.mu.Unlock()
	if w == nil {
		return false
	}
	w.requestStop()
	select {
	case <-w.done:
		return true
	case <-time.After(quietShutdownWait):
		w.cancel()
		<-w.done
		return false
	}
}

func (m *quietManager) enableQuiet(esn string) quietStatus {
	m.mu.Lock()
	m.loadLocked()
	original := m.persisted[esn]
	if rt := m.runtime[esn]; original.Enabled && rt != nil && rt.worker != nil {
		m.mu.Unlock()
		return m.statusFor(esn)
	}
	p := original
	p.Enabled = true
	p.PendingRestore = false
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.persisted[esn] = p
	if err := m.saveLocked(); err != nil {
		m.persisted[esn] = original
		m.ensureRuntimeLocked(esn).lastError = "could not save Quiet mode"
		m.mu.Unlock()
		return m.statusFor(esn)
	}
	m.nextGen++
	ctx, cancel := context.WithCancel(context.Background())
	w := &quietWorker{
		gen:     m.nextGen,
		stopCh:  make(chan struct{}),
		cancel:  cancel,
		done:    make(chan struct{}),
		settled: make(chan struct{}),
	}
	rt := m.ensureRuntimeLocked(esn)
	rt.worker = w
	rt.holdingReserve = false
	rt.muted = false
	rt.reachable = false
	rt.lastError = ""
	m.mu.Unlock()

	go m.runSupervisor(ctx, w, esn)
	select {
	case <-w.settled:
	case <-time.After(quietInitialWait):
	}
	return m.statusFor(esn)
}

func (m *quietManager) disableQuiet(esn string) quietStatus {
	m.mu.Lock()
	m.loadLocked()
	original := m.persisted[esn]
	p := original
	p.Enabled = false
	p.PendingRestore = p.HasSavedVolume
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.persisted[esn] = p
	if err := m.saveLocked(); err != nil {
		m.persisted[esn] = original
		m.ensureRuntimeLocked(esn).lastError = "could not save Quiet mode"
		m.mu.Unlock()
		return m.statusFor(esn)
	}
	m.mu.Unlock()
	m.stopWorkerAndWait(esn)
	m.mu.Lock()
	hasSaved := m.persisted[esn].HasSavedVolume
	rt := m.ensureRuntimeLocked(esn)
	rt.holdingReserve = false
	m.mu.Unlock()

	if hasSaved {
		m.tryRestoreOffline(esn)
	} else {
		m.mu.Lock()
		rt := m.ensureRuntimeLocked(esn)
		rt.muted = false
		rt.lastError = ""
		m.mu.Unlock()
	}
	return m.statusFor(esn)
}

func (m *quietManager) stopAllWorkers() {
	m.mu.Lock()
	esns := make([]string, 0, len(m.runtime))
	for k := range m.runtime {
		esns = append(esns, k)
	}
	m.mu.Unlock()
	for i := 0; i < len(esns); i++ {
		_ = m.stopWorkerAndWait(esns[i])
	}
}

func (m *quietManager) startFromDisk() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	m.loadLocked()
	var esns []string
	var pending []string
	for esn, entry := range m.persisted {
		if _, enrolled := quietResolveTarget(esn); !enrolled {
			continue
		}
		if entry.Enabled {
			esns = append(esns, esn)
		} else if entry.PendingRestore && entry.HasSavedVolume {
			pending = append(pending, esn)
		}
	}
	m.mu.Unlock()
	for i := 0; i < len(esns); i++ {
		_ = m.enableQuiet(esns[i])
	}
	for _, esn := range pending {
		m.tryRestoreOffline(esn)
	}
}

func (m *quietManager) recordConnError(esn string, gen uint64, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureRuntimeLocked(esn)
	if rt.worker != nil && rt.worker.gen != gen {
		return
	}
	rt.holdingReserve = false
	rt.muted = false
	rt.reachable = false
	rt.lastError = msg
}

func (m *quietManager) recordMuted(esn string, gen uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureRuntimeLocked(esn)
	if rt.worker != nil && rt.worker.gen != gen {
		return
	}
	rt.muted = true
	rt.reachable = true
}

func (m *quietManager) recordReserveHeld(esn string, gen uint64, held bool, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.ensureRuntimeLocked(esn)
	if rt.worker != nil && rt.worker.gen != gen {
		return
	}
	rt.holdingReserve = held
	if held {
		rt.reachable = true
		rt.lastError = ""
	} else if errMsg != "" {
		rt.lastError = errMsg
	}
}

func (m *quietManager) saveVolumeIfUnset(esn string, vol int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	original := m.persisted[esn]
	p := original
	if !p.Enabled {
		return errors.New("Quiet mode is no longer enabled")
	}
	if !p.HasSavedVolume {
		p.SavedVolume = vol
		p.HasSavedVolume = true
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.persisted[esn] = p
		if err := m.saveLocked(); err != nil {
			m.persisted[esn] = original
			return errors.New("could not save the original volume")
		}
	}
	return nil
}

func (m *quietManager) clearSavedVolume(esn string, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.persisted[esn]
	if errMsg == "" {
		p.HasSavedVolume = false
		p.PendingRestore = false
	} else {
		p.PendingRestore = p.HasSavedVolume
	}
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.persisted[esn] = p
	_ = m.saveLocked()
	rt := m.ensureRuntimeLocked(esn)
	rt.holdingReserve = false
	if errMsg == "" {
		rt.muted = false
		rt.lastError = ""
	} else {
		rt.lastError = errMsg
	}
}

func (m *quietManager) runSupervisor(ctx context.Context, w *quietWorker, esn string) {
	defer close(w.done)
	defer w.cancel()
	backoff := quietRetryMin
	for ctx.Err() == nil && !w.stopRequested() {
		stopped, err := m.runOneSession(ctx, w, esn, &backoff)
		if stopped || w.stopRequested() || ctx.Err() != nil {
			w.markSettled()
			return
		}
		if err != nil {
			m.recordConnError(esn, w.gen, err.Error())
		}
		w.markSettled()
		if !sleepQuietWait(ctx, w.stopCh, backoff) {
			return
		}
		backoff = nextQuietBackoff(backoff)
	}
	w.markSettled()
}

func nextQuietBackoff(cur time.Duration) time.Duration {
	nxt := cur * 2
	if nxt > quietRetryMax {
		return quietRetryMax
	}
	return nxt
}

func sleepQuietWait(ctx context.Context, stopCh <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-stopCh:
		return false
	case <-t.C:
		return true
	}
}

func (m *quietManager) runOneSession(ctx context.Context, w *quietWorker, esn string, backoff *time.Duration) (bool, error) {
	tgt, ok := quietResolveTarget(esn)
	if !ok || tgt.Target == "" {
		return false, errors.New("robot offline or IP missing in botSdkInfo")
	}
	conn, err := quietDialFn(ctx, tgt)
	if err != nil {
		return false, err
	}
	defer conn.Close()

	if err := m.applyMute(ctx, conn, esn, w.gen); err != nil {
		return false, err
	}
	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()
	stream, err := conn.BehaviorControl(streamCtx)
	if err != nil {
		return false, err
	}
	if err := stream.Send(quietControlRequest()); err != nil {
		return false, err
	}
	return m.runStreamLoop(streamCtx, w, conn, stream, esn, backoff)
}

func (m *quietManager) applyMute(ctx context.Context, conn quietBotConn, esn string, gen uint64) error {
	vol, err := m.pullRobotVolume(ctx, conn)
	if err != nil {
		return err
	}
	if err := m.saveVolumeIfUnset(esn, vol); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, quietRPCTimeout)
	defer cancel()
	if err := updateQuietVolume(callCtx, conn, vectorpb.Volume_MUTE); err != nil {
		return err
	}
	m.recordMuted(esn, gen)
	return nil
}

func (m *quietManager) pullRobotVolume(ctx context.Context, conn quietBotConn) (int32, error) {
	callCtx, cancel := context.WithTimeout(ctx, quietRPCTimeout)
	defer cancel()
	resp, err := conn.PullJdocs(callCtx, &vectorpb.PullJdocsRequest{
		JdocTypes: []vectorpb.JdocType{vectorpb.JdocType_ROBOT_SETTINGS},
	})
	if err != nil {
		return 0, err
	}
	jdocs := resp.GetNamedJdocs()
	for i := 0; i < len(jdocs) && i < quietMaxJdocItems; i++ {
		item := jdocs[i]
		if item == nil || item.GetJdocType() != vectorpb.JdocType_ROBOT_SETTINGS {
			continue
		}
		if doc := item.GetDoc(); doc != nil && doc.GetJsonDoc() != "" {
			var parsed struct {
				MasterVolume *int32 `json:"master_volume"`
			}
			if err := json.Unmarshal([]byte(doc.GetJsonDoc()), &parsed); err == nil && parsed.MasterVolume != nil && validQuietVolume(*parsed.MasterVolume) {
				return *parsed.MasterVolume, nil
			}
		}
	}
	return 0, errors.New("could not read the robot's original volume")
}

func validQuietVolume(vol int32) bool {
	return vol >= int32(vectorpb.Volume_MUTE) && vol <= int32(vectorpb.Volume_HIGH)
}

func updateQuietVolume(ctx context.Context, conn quietBotConn, vol vectorpb.Volume) error {
	resp, err := conn.UpdateSettings(ctx, &vectorpb.UpdateSettingsRequest{
		Settings: &vectorpb.RobotSettingsConfig{
			OneofMasterVolume: &vectorpb.RobotSettingsConfig_MasterVolume{MasterVolume: vol},
		},
	})
	if err != nil {
		return err
	}
	if resp == nil || resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		return errors.New("the robot did not accept the volume update")
	}
	return nil
}

func (m *quietManager) runStreamLoop(
	ctx context.Context,
	w *quietWorker,
	conn quietBotConn,
	stream vectorpb.ExternalInterface_BehaviorControlClient,
	esn string,
	backoff *time.Duration,
) (bool, error) {
	resps, errs := spawnQuietRecv(ctx, stream)
	keepalive := time.NewTicker(quietKeepalivePeriod)
	defer keepalive.Stop()
	var regainCh <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-w.stopCh:
			m.restoreAndRelease(conn, stream, esn)
			return true, nil
		case err := <-errs:
			return false, err
		case <-keepalive.C:
			if err := checkQuietKeepalive(ctx, conn); err != nil {
				return false, err
			}
		case <-regainCh:
			regainCh = nil
			if err := stream.Send(quietControlRequest()); err != nil {
				return false, err
			}
		case resp := <-resps:
			if m.handleStreamResp(resp, w, esn, backoff, &regainCh) {
				// handled inside helper
			}
		}
	}
}

func spawnQuietRecv(ctx context.Context, stream vectorpb.ExternalInterface_BehaviorControlClient) (<-chan *vectorpb.BehaviorControlResponse, <-chan error) {
	resps := make(chan *vectorpb.BehaviorControlResponse, 4)
	errs := make(chan error, 1)
	go func() {
		for {
			resp, err := stream.Recv()
			if err != nil {
				select {
				case errs <- err:
				case <-ctx.Done():
				}
				return
			}
			select {
			case resps <- resp:
			case <-ctx.Done():
				return
			}
		}
	}()
	return resps, errs
}

func checkQuietKeepalive(ctx context.Context, conn quietBotConn) error {
	callCtx, cancel := context.WithTimeout(ctx, quietKeepaliveTimeout)
	defer cancel()
	_, err := conn.BatteryState(callCtx, &vectorpb.BatteryStateRequest{})
	return err
}

func (m *quietManager) handleStreamResp(
	resp *vectorpb.BehaviorControlResponse,
	w *quietWorker,
	esn string,
	backoff *time.Duration,
	regainCh *<-chan time.Time,
) bool {
	if resp == nil {
		return false
	}
	if resp.GetControlGrantedResponse() != nil {
		*backoff = quietRetryMin
		m.recordReserveHeld(esn, w.gen, true, "")
		w.markSettled()
		return true
	}
	if resp.GetControlLostEvent() != nil || resp.GetReservedControlLostEvent() != nil {
		m.recordReserveHeld(esn, w.gen, false, "reserve_control_lost")
		if *regainCh == nil {
			*regainCh = time.After(quietRegainDelay)
		}
		return true
	}
	return false
}

func (m *quietManager) restoreAndRelease(
	conn quietBotConn,
	stream vectorpb.ExternalInterface_BehaviorControlClient,
	esn string,
) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), quietRPCTimeout)
	defer cancel()
	if stream != nil {
		_ = stream.Send(quietControlRelease())
	}
	err := m.restoreVolumeIfSaved(cleanupCtx, conn, esn)
	if err != nil {
		m.clearSavedVolume(esn, err.Error())
		return
	}
	m.clearSavedVolume(esn, "")
}

func (m *quietManager) restoreVolumeIfSaved(ctx context.Context, conn quietBotConn, esn string) error {
	m.mu.Lock()
	p := m.persisted[esn]
	hasSaved := p.HasSavedVolume
	savedVol := p.SavedVolume
	m.mu.Unlock()
	if !hasSaved {
		return nil
	}
	if !validQuietVolume(savedVol) {
		return errors.New("saved robot volume is invalid")
	}
	return updateQuietVolume(ctx, conn, vectorpb.Volume(savedVol))
}

func (m *quietManager) tryRestoreOffline(esn string) {
	tgt, ok := quietResolveTarget(esn)
	if !ok || tgt.Target == "" {
		m.clearSavedVolume(esn, "robot offline; volume restore deferred")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), quietDialTimeout+quietRPCTimeout)
	defer cancel()
	conn, err := quietDialFn(ctx, tgt)
	if err != nil {
		m.clearSavedVolume(esn, err.Error())
		return
	}
	defer conn.Close()
	if stream, serr := conn.BehaviorControl(ctx); serr == nil {
		_ = stream.Send(quietControlRelease())
	}
	if err := m.restoreVolumeIfSaved(ctx, conn, esn); err != nil {
		m.clearSavedVolume(esn, err.Error())
		return
	}
	m.clearSavedVolume(esn, "")
}

func startQuietModeFromDisk() {
	defaultQuietMgr.startFromDisk()
}

func parseQuietEnableParam(r *http.Request) (has bool, val bool, err error) {
	raw := strings.TrimSpace(r.URL.Query().Get("enable"))
	if raw == "" && r.Method == http.MethodPost && r.Body != nil {
		limited := io.LimitReader(r.Body, quietMaxJSONBodyBytes+1)
		bodyBytes, readErr := io.ReadAll(limited)
		if readErr != nil || len(bodyBytes) > quietMaxJSONBodyBytes {
			return true, false, errors.New("invalid request body")
		}
		if len(strings.TrimSpace(string(bodyBytes))) > 0 {
			var payload struct {
				Enable *bool `json:"enable"`
			}
			if uErr := json.Unmarshal(bodyBytes, &payload); uErr != nil {
				return true, false, errors.New("invalid JSON body")
			}
			if payload.Enable != nil {
				return true, *payload.Enable, nil
			}
		}
	}
	if raw == "" {
		return false, false, nil
	}
	switch strings.ToLower(raw) {
	case "true", "1", "on", "yes":
		return true, true, nil
	case "false", "0", "off", "no":
		return true, false, nil
	default:
		return true, false, errors.New("invalid enable value")
	}
}

func writeQuietJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

func handleQuietMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeQuietJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	serial := strings.TrimSpace(r.URL.Query().Get("serial"))
	if !isValidSerialASCII(serial) {
		writeQuietJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_serial"})
		return
	}
	if _, found := quietResolveTarget(serial); !found {
		writeQuietJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "robot_not_found"})
		return
	}
	if r.Method == http.MethodGet {
		writeQuietJSON(w, http.StatusOK, defaultQuietMgr.statusFor(serial))
		return
	}
	hasEnable, wantEnable, err := parseQuietEnableParam(r)
	if err != nil {
		writeQuietJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !hasEnable {
		writeQuietJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "enable is required"})
		return
	}
	writeQuietJSON(w, http.StatusOK, defaultQuietMgr.setState(serial, wantEnable))
}
