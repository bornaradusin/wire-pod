package speechrequest

import (
	"bytes"
	"testing"
)

func TestRecordPCMTracksTheCurrentFilteredChunk(t *testing.T) {
	var req SpeechRequest
	// A partial PCM sample cannot be filtered. The following packet still
	// supplies its entire filtered window to the activity detector.
	req.recordPCM([]byte{1})
	second := []byte{2, 0, 3, 0}
	if got := req.recordPCM(second); !bytes.Equal(got, second) {
		t.Fatalf("recognizer got %v, want %v", got, second)
	}
	if got, want := req.LastAudioChunk, highPassFilter(second); len(got) == 0 || !bytes.Equal(got, want) {
		t.Fatalf("detector got %v, want %v", got, want)
	}
}
