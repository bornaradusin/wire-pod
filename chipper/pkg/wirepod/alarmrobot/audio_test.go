package alarmrobot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

type fakeAudio struct {
	msgs    []*vectorpb.ExternalAudioStreamRequest
	failAt  int
	onChunk func(n int)
}

func (f *fakeAudio) Send(m *vectorpb.ExternalAudioStreamRequest) error {
	if f.failAt > 0 && len(f.msgs)+1 == f.failAt {
		return errors.New("stream broken")
	}
	f.msgs = append(f.msgs, m)
	if m.GetAudioStreamChunk() != nil && f.onChunk != nil {
		f.onChunk(len(f.msgs))
	}
	return nil
}

func pcmOf(seconds float64) []byte { return make([]byte, int(seconds*toneRate)*2) }

func TestPlayPCMSequenceAndTiming(t *testing.T) {
	pcm := pcmOf(2.0) // 64000 bytes
	for i := range pcm {
		pcm[i] = byte(i % 251)
	}
	f := &fakeAudio{}
	var slept time.Duration
	err := playPCM(context.Background(), f, pcm, 70, 25*time.Millisecond, func(d time.Duration) { slept += d })
	if err != nil {
		t.Fatal(err)
	}
	first, last := f.msgs[0], f.msgs[len(f.msgs)-1]
	if p := first.GetAudioStreamPrepare(); p == nil || p.AudioFrameRate != 16000 || p.AudioVolume != 70 {
		t.Fatalf("prepare wrong: %v", first)
	}
	if last.GetAudioStreamComplete() == nil {
		t.Fatalf("last message must be Complete, got %v", last)
	}
	var got []byte
	chunks := 0
	for _, m := range f.msgs[1 : len(f.msgs)-1] {
		c := m.GetAudioStreamChunk()
		if c == nil || int(c.AudioChunkSizeBytes) != len(c.AudioChunkSamples) || len(c.AudioChunkSamples) > chunkBytes {
			t.Fatalf("bad chunk %v", m)
		}
		got = append(got, c.AudioChunkSamples...)
		chunks++
	}
	if string(got) != string(pcm) {
		t.Fatal("the streamed bytes differ from the tone")
	}
	if chunks != 63 { // ceil(64000/1024)
		t.Fatalf("chunks = %d, want 63", chunks)
	}
	// the call must not return before the audio has played: sleeps cover the whole 2.0 s plus slack
	if slept < 2*time.Second || slept > 2*time.Second+playbackSlack+60*time.Millisecond {
		t.Fatalf("waited %v for a 2.0 s tone", slept)
	}
}

func TestPlayPCMCancelSendsCancelAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeAudio{onChunk: func(n int) {
		if n == 5 {
			cancel()
		}
	}}
	err := playPCM(ctx, f, pcmOf(3), 80, 25*time.Millisecond, func(time.Duration) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if f.msgs[len(f.msgs)-1].GetAudioStreamCancel() == nil {
		t.Fatalf("a cancelled stream must end with Cancel, ended with %v", f.msgs[len(f.msgs)-1])
	}
	if len(f.msgs) > 8 {
		t.Fatalf("kept sending after cancel: %d messages", len(f.msgs))
	}
}

func TestPlayPCMCancelDuringTailWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeAudio{}
	calls := 0
	err := playPCM(ctx, f, pcmOf(1), 80, 25*time.Millisecond, func(time.Duration) {
		calls++
		if calls == 35 { // 32 chunk sleeps are done; this call is inside the tail wait
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || f.msgs[len(f.msgs)-1].GetAudioStreamCancel() == nil {
		t.Fatalf("tail-wait cancel: err=%v last=%v", err, f.msgs[len(f.msgs)-1])
	}
}

func TestPlayPCMRejectsBadInputAndSurfacesSendErrors(t *testing.T) {
	for name, c := range map[string]struct {
		pcm []byte
		vol int
	}{"empty": {nil, 50}, "odd": {make([]byte, 3), 50}, "zero volume": {pcmOf(1), 0}, "loud": {pcmOf(1), 101}} {
		f := &fakeAudio{}
		if err := playPCM(context.Background(), f, c.pcm, c.vol, time.Millisecond, func(time.Duration) {}); err == nil || len(f.msgs) != 0 {
			t.Errorf("%s: accepted (err=%v, sent %d)", name, err, len(f.msgs))
		}
	}
	f := &fakeAudio{failAt: 3}
	if err := playPCM(context.Background(), f, pcmOf(1), 50, time.Millisecond, func(time.Duration) {}); err == nil {
		t.Fatal("a broken stream must surface as an error")
	}
}
