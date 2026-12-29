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
)

// Provider implements alarms.Provider on the pod's enrolled robots.
type Provider struct {
	mu      sync.Mutex
	locks   map[string]chan struct{}
	names   map[string]string
	namesAt time.Time
}

// New returns a provider.
func New() *Provider { return &Provider{locks: map[string]chan struct{}{}} }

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

func (p *Provider) QuietAvailable() bool { return sdkapp.QuietModeAvailable() }

func (p *Provider) Quiet(esn string) bool { return sdkapp.QuietEnabled(esn) }

func (p *Provider) Cryo(esn string) bool { return sdkapp.IsCryoMuted(esn) }

func (p *Provider) SetQuiet(esn string, enabled bool) error {
	if !enabled && p.Cryo(esn) {
		return errors.New("robot is in Cryosleep")
	}
	return sdkapp.SetQuietEnabled(esn, enabled)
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

// Ring plays one cycle: take control, stream the tone, speak the message, give control back.
func (p *Provider) Ring(ctx context.Context, plan alarms.RingPlan) error {
	unlock, err := p.lock(ctx, plan.ESN)
	if err != nil {
		return err
	}
	defer unlock()
	if p.Cryo(plan.ESN) {
		return &alarms.SuppressedError{Reason: "Cryosleep"}
	}
	if p.Quiet(plan.ESN) {
		return &alarms.SuppressedError{Reason: "Quiet mode"}
	}
	robot, err := botconn.Get(plan.ESN)
	if err != nil {
		return err
	}
	return ringOn(ctx, robot, plan)
}

func ringOn(ctx context.Context, robot *vector.Vector, plan alarms.RingPlan) error {
	ringCtx, stopRing := context.WithCancelCause(ctx)
	defer stopRing(nil)
	release, err := acquireControl(ringCtx, func(c context.Context) (bcStream, error) {
		return robot.Conn.BehaviorControl(c)
	}, grantTimeout, stopRing)
	if err != nil {
		return fmt.Errorf("could not take control of the robot: %w", err)
	}
	defer release()
	if len(plan.PCM) > 0 {
		if err = playTone(ringCtx, robot, plan); err != nil {
			if cause := context.Cause(ringCtx); cause != nil {
				return cause
			}
			return err
		}
	}
	if plan.Say == "" || ringCtx.Err() != nil {
		return context.Cause(ringCtx)
	}
	sctx, cancel := context.WithTimeout(ringCtx, sayTimeout)
	defer cancel()
	_, err = robot.Conn.SayText(sctx, &vectorpb.SayTextRequest{Text: plan.Say, UseVectorVoice: true, DurationScalar: 1.0})
	if cause := context.Cause(ringCtx); cause != nil {
		return cause
	}
	return err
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
