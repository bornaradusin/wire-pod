// Package alarmrobot is the robot side of the alarm system: it plays an alarm's tone and spoken
// message on a Vector through the pod's shared SDK connection.
package alarmrobot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/sdkapp"
)

const (
	grantTimeout  = 8 * time.Second
	sayTimeout    = 30 * time.Second
	chunkBytes    = 1024
	chunkPace     = 25 * time.Millisecond
	lockWait      = 20 * time.Second
	playbackSlack = 80 * time.Millisecond
	ownAlarmClip  = "anim_timer_beep_02" // his own timer beeps
	ownAlarmTime  = 8500 * time.Millisecond
)

var hearsWakeWordHeld = sdkapp.HearsWakeWordHeld // replaced in tests

// Provider implements alarms.Provider on the pod's enrolled robots.
type Provider struct {
	mu      sync.Mutex
	locks   map[string]chan struct{}
	volume  *volumeKeeper
	names   map[string]string
	namesAt time.Time
	rest    touchRest
	held    map[string]*control // robots kept awake between two rings
}

// New returns a provider. A volume left over from an alarm that was cut off by a restart is put back.
func New() *Provider {
	p := &Provider{locks: map[string]chan struct{}{}, volume: newVolumeKeeper(volumePath())}
	for _, esn := range p.volume.pending() {
		p.RingOver(esn)
	}
	return p
}

// Enrolled lists the serials in the pod's bot info.
func (p *Provider) Enrolled() []string {
	info := vars.GetBotInfo()
	out := make([]string, 0, len(info.Robots))
	for _, r := range info.Robots {
		if esn, err := alarms.NormalizeESN(r.Esn); err == nil {
			out = append(out, esn)
		}
	}
	return out
}

// Name uses the same enrolled robot names as the Wire-Pod dashboard.
func (p *Provider) Name(esn string) string {
	for _, r := range vars.GetBotInfo().Robots {
		if strings.EqualFold(r.Esn, esn) && strings.TrimSpace(r.Name) != "" {
			return strings.TrimSpace(r.Name)
		}
	}
	if name := p.discoveredName(esn); name != "" {
		return name
	}
	return vars.RobotNameForESN(esn)
}

func (p *Provider) Quiet(esn string) bool { return sdkapp.QuietEnabled(esn) }

func (p *Provider) SetQuiet(esn string, on bool) error { return sdkapp.SetQuietEnabled(esn, on) }

func (p *Provider) DeepSleep(esn string) bool { return sdkapp.DeepSleepOn(esn) }

func (p *Provider) CanBackup(esn string) bool { return sdkapp.CanKeepAlarm(esn) }

func (p *Provider) SetBackup(esn string, b alarms.Backup) error {
	return sdkapp.KeepAlarm(esn, b.At, b.Volume, b.MaxSec)
}

func (p *Provider) BackupState(esn string) alarms.BackupState {
	at, ringing := sdkapp.KeptAlarm(esn)
	return alarms.BackupState{At: at, Ringing: ringing}
}

// Prepare connects shortly before an alarm, so the ring itself doesn't have to wait for that.
func (p *Provider) Prepare(esn string) {
	robot, err := botconn.Get(esn)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), grantTimeout)
	defer cancel()
	_, _ = robot.Conn.BatteryState(ctx, &vectorpb.BatteryStateRequest{})
}

// RingOver lets go of him and puts his volume back: the alarm was stopped or snoozed.
func (p *Provider) RingOver(esn string) {
	go func() {
		p.letGo(esn)
		p.volume.restore(esn)
	}()
}

// lock serialises ring cycles per robot so two alarms never fight for behaviour control.
func (p *Provider) lock(ctx context.Context, esn string) (func(), error) {
	p.mu.Lock()
	ch, ok := p.locks[esn]
	if !ok {
		ch = make(chan struct{}, 1)
		p.locks[esn] = ch
	}
	p.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(lockWait):
		return nil, errors.New("another ring on this robot did not finish in time")
	}
}

// Ring plays one cycle: take control, stream the tone, speak the message. After a normal ring a robot that
// tells wire-pod about his wake word stays held until the next one or RingOver; else control is given back.
func (p *Provider) Ring(ctx context.Context, plan alarms.RingPlan) error {
	unlock, err := p.lock(ctx, plan.ESN)
	if err != nil {
		return err
	}
	defer unlock()
	robot, err := botconn.Get(plan.ESN)
	if err != nil {
		return err
	}
	err = p.ringOn(ctx, robot, plan)
	if errors.Is(err, alarms.ErrWoken) {
		listenNow(ctx, robot, plan.ESN)
	}
	return err
}

func (p *Provider) ringOn(ctx context.Context, robot *vector.Vector, plan alarms.RingPlan) (err error) {
	ringCtx, stopRing := context.WithCancelCause(ctx)
	defer stopRing(nil)
	held := p.takeHeld(plan.ESN)
	if held != nil && !held.use(stopRing) { // he took control back since the last ring
		held.release()
		held = nil
	}
	if held == nil {
		if held, err = holdHim(ringCtx, func(c context.Context) (bcStream, error) {
			return robot.Conn.BehaviorControl(c)
		}, grantTimeout); err != nil {
			return fmt.Errorf("could not take control of the robot: %w", err)
		}
		held.use(stopRing)
	}
	defer func() {
		if err == nil && !plan.Test && hearsWakeWordHeld(plan.ESN) {
			p.keep(plan.ESN, held)
		} else {
			held.release()
		}
	}()
	if events, err := openEvents(ringCtx, robot); err == nil {
		go func() {
			if err := p.watchHim(ringCtx, plan.ESN, events); err != nil {
				stopRing(err)
			}
		}()
	}
	// a ring at the wrong volume is better than none
	if err = p.volume.ringAt(ringCtx, robot, plan.ESN, int32((plan.Volume+19)/20)); err != nil && ringCtx.Err() == nil {
		alarms.Logf("%s: could not set the alarm volume: %v", plan.ESN, err)
	}
	if plan.Started != nil && ringCtx.Err() == nil {
		plan.Started()
	}
	if plan.OwnSound {
		err = playOwnSound(ringCtx, robot)
	} else if len(plan.PCM) > 0 {
		err = playTone(ringCtx, robot, plan)
	}
	if cause := context.Cause(ringCtx); cause != nil {
		return cause
	}
	soundErr := err // he can still speak when the sound didn't play
	if plan.Say != "" {
		sctx, cancel := context.WithTimeout(ringCtx, sayTimeout)
		defer cancel()
		resp, err := robot.Conn.SayText(sctx, &vectorpb.SayTextRequest{Text: plan.Say, UseVectorVoice: true, DurationScalar: 1.0})
		if cause := context.Cause(ringCtx); cause != nil {
			return cause
		}
		if err == nil {
			err = refused(resp.GetStatus())
		}
		if err != nil {
			return err
		}
	}
	return soundErr
}

// listenNow: he was held, so he could not start listening by himself. Only WallyOS 1.4.5 or later reports the
// wake word then, and it knows this setting.
func listenNow(ctx context.Context, robot *vector.Vector, esn string) {
	if err := sendSetting(ctx, robot, "listen=now"); err != nil {
		alarms.Logf("%s: could not make him listen: %v", esn, err)
	}
}

// sendSetting sets one of the WallyOS settings, or starts an action such as listen=now.
func sendSetting(ctx context.Context, robot *vector.Vector, setting string) error {
	ctx, cancel := context.WithTimeout(ctx, grantTimeout)
	defer cancel()
	_, err := robot.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{Intent: "intent_wally_setting", Param: setting})
	return err
}

func refused(st *vectorpb.ResponseStatus) error {
	if st.GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		return fmt.Errorf("the robot refused: %s", st.GetCode())
	}
	return nil
}

func playOwnSound(ctx context.Context, robot *vector.Vector) error {
	ctx, cancel := context.WithTimeout(ctx, sayTimeout)
	defer cancel()
	start := time.Now()
	resp, err := robot.Conn.PlayAnimation(ctx, &vectorpb.PlayAnimationRequest{
		Animation: &vectorpb.Animation{Name: ownAlarmClip}, Loops: 1, IgnoreBodyTrack: true})
	if err != nil {
		return err
	}
	if err := refused(resp.GetStatus()); err != nil {
		return err
	}
	// He answers for whichever clip ends first. Taking control of a sleeping robot starts his wake-up clip, which this
	// one cuts off: that answer comes at once, and letting go of him then would cut off the alarm sound.
	if clip := resp.GetAnimation().GetName(); clip != "" && clip != ownAlarmClip {
		select {
		case <-ctx.Done():
		case <-time.After(ownAlarmTime - time.Since(start)):
		}
	}
	return nil
}

const audioFlush = 300 * time.Millisecond

// playTone streams the tone on a stream that outlives ctx, so a dismissal reaches the robot as an
// ExternalAudioStreamCancel rather than a reset, and reports a tone the robot said it could not play.
func playTone(ctx context.Context, robot *vector.Vector, plan alarms.RingPlan) error {
	hold := time.Duration(len(plan.PCM)/2)*time.Second/toneRate + 30*time.Second
	sctx, cancel := context.WithTimeout(context.Background(), hold)
	stream, err := robot.Conn.ExternalAudioStreamPlayback(sctx)
	if err != nil {
		cancel()
		return fmt.Errorf("could not open the audio stream: %w", err)
	}
	w := watchAudio(stream)
	err = playPCM(ctx, stream, plan.PCM, plan.Volume, chunkPace, time.Sleep)
	endAudio(stream, w, cancel, audioFlush)
	return toneFailure(err, w)
}
