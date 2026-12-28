package alarmrobot

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

type audioSender interface {
	Send(*vectorpb.ExternalAudioStreamRequest) error
}

const toneRate = 16000

func audioMsg(kind any) *vectorpb.ExternalAudioStreamRequest {
	m := &vectorpb.ExternalAudioStreamRequest{}
	switch v := kind.(type) {
	case *vectorpb.ExternalAudioStreamPrepare:
		m.AudioRequestType = &vectorpb.ExternalAudioStreamRequest_AudioStreamPrepare{AudioStreamPrepare: v}
	case *vectorpb.ExternalAudioStreamChunk:
		m.AudioRequestType = &vectorpb.ExternalAudioStreamRequest_AudioStreamChunk{AudioStreamChunk: v}
	case *vectorpb.ExternalAudioStreamComplete:
		m.AudioRequestType = &vectorpb.ExternalAudioStreamRequest_AudioStreamComplete{AudioStreamComplete: v}
	case *vectorpb.ExternalAudioStreamCancel:
		m.AudioRequestType = &vectorpb.ExternalAudioStreamRequest_AudioStreamCancel{AudioStreamCancel: v}
	}
	return m
}

// sleepFn lets tests run the pacing without real delays.
type sleepFn func(time.Duration)

// playPCM streams 16 kHz mono signed 16-bit PCM and returns when it has finished playing (or ctx
// is cancelled, in which case the robot is told to stop). pace is the delay between chunks.
func playPCM(ctx context.Context, s audioSender, pcm []byte, volume int, pace time.Duration, sleep sleepFn) error {
	if volume < 1 || volume > 100 {
		return errors.New("tone volume must be 1-100")
	}
	if len(pcm) == 0 || len(pcm)%2 != 0 {
		return errors.New("tone has no samples")
	}
	cancelOut := func() {
		_ = s.Send(audioMsg(&vectorpb.ExternalAudioStreamCancel{}))
	}
	if err := s.Send(audioMsg(&vectorpb.ExternalAudioStreamPrepare{AudioFrameRate: toneRate, AudioVolume: uint32(volume)})); err != nil {
		return err
	}
	for off := 0; off < len(pcm); off += chunkBytes {
		if ctx.Err() != nil {
			cancelOut()
			return ctx.Err()
		}
		end := min(off+chunkBytes, len(pcm))
		chunk := pcm[off:end:end]
		if err := s.Send(audioMsg(&vectorpb.ExternalAudioStreamChunk{AudioChunkSizeBytes: uint32(len(chunk)), AudioChunkSamples: chunk})); err != nil {
			return err
		}
		sleep(pace)
	}
	if err := s.Send(audioMsg(&vectorpb.ExternalAudioStreamComplete{})); err != nil {
		return err
	}
	return waitPlayed(ctx, s, len(pcm), pace, sleep, cancelOut)
}

// waitPlayed holds until the buffered audio has had time to play. Chunks go out faster than real
// time, so the tail of the tone is still playing when the last one has been sent.
func waitPlayed(ctx context.Context, _ audioSender, n int, pace time.Duration, sleep sleepFn, cancelOut func()) error {
	total := time.Duration(n/2) * time.Second / toneRate
	sent := time.Duration((n+chunkBytes-1)/chunkBytes) * pace
	remaining := total - sent + playbackSlack
	for step := 0; remaining > 0 && step < 4000; step++ {
		if ctx.Err() != nil {
			cancelOut()
			return ctx.Err()
		}
		d := min(remaining, 50*time.Millisecond)
		sleep(d)
		remaining -= d
	}
	return ctx.Err()
}

// audioStream is the part of the SDK's audio stream the provider uses beyond sending.
type audioStream interface {
	audioSender
	Recv() (*vectorpb.ExternalAudioStreamResponse, error)
	CloseSend() error
}

// audioWatch reads the robot's replies so a tone that did not play is not recorded as one that did.
type audioWatch struct {
	mu      sync.Mutex
	failure string
	done    chan struct{}
}

// watchAudio starts reading replies until the stream ends. P10 RELAXATIONS: the loop has no iteration
// bound; it ends when Recv errors (the robot ends the stream, or the stream context is cancelled).
func watchAudio(s audioStream) *audioWatch {
	w := &audioWatch{done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for {
			r, err := s.Recv()
			if err != nil {
				return
			}
			switch {
			case r.GetAudioStreamPlaybackFailyer() != nil: // sic: the vendored SDK spells it so
				w.set("the robot reported the tone failed to play")
			case r.GetAudioStreamBufferOverrun() != nil:
				w.set("the robot reported an audio buffer overrun")
			}
		}
	}()
	return w
}

func (w *audioWatch) set(msg string) {
	w.mu.Lock()
	w.failure = msg
	w.mu.Unlock()
}

// Failure returns what the robot reported, if anything.
func (w *audioWatch) Failure() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failure
}

// endAudio closes the send side, gives the robot a moment to end the stream (so a Cancel or the final
// Complete is delivered), then cancels the stream context.
func endAudio(s audioStream, w *audioWatch, cancel context.CancelFunc, flush time.Duration) {
	_ = s.CloseSend() // the stream is finished either way; a close error changes nothing
	select {
	case <-w.done:
	case <-time.After(flush):
	}
	cancel()
}

func toneFailure(err error, w *audioWatch) error {
	if err != nil {
		return err
	}
	if f := w.Failure(); f != "" {
		return fmt.Errorf("%s", f)
	}
	return nil
}
