package wirepod_vosk

import (
	"bytes"
	"testing"
)

type chunkRecorder struct {
	got []byte
}

func (r *chunkRecorder) AcceptWaveform(chunk []byte) int {
	r.got = append(r.got, chunk...)
	return 0
}

func TestVoskReceivesAudioBeforeActivityThreshold(t *testing.T) {
	rec := &chunkRecorder{}
	first := []byte{0, 1, 2, 3}
	if feedVoskChunk(rec, first, func() (bool, bool) { return false, false }) {
		t.Fatal("initial packet ended recognition")
	}
	last := []byte{4, 5}
	if !feedVoskChunk(rec, last, func() (bool, bool) { return true, false }) {
		t.Fatal("end-of-speech signal was ignored")
	}
	if want := append(first, last...); !bytes.Equal(rec.got, want) {
		t.Fatalf("recognizer got %v, want %v", rec.got, want)
	}
}
