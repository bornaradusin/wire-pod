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

func TestFirstDecodedPacketForRecognitionIsUnfiltered(t *testing.T) {
	var request SpeechRequest
	decoded := []byte{10, 0, 230, 0, 60, 0, 241, 0, 99, 0}
	request.FirstReq = request.recordDecodedPCM(decoded)
	if !bytes.Equal(request.FirstReq, decoded) || !bytes.Equal(request.DecodedMicData, decoded) {
		t.Fatal("recognition data did not preserve the first packet")
	}
	if len(request.LastAudioChunk) != len(decoded) || bytes.Equal(request.LastAudioChunk, decoded) {
		t.Fatal("the voice activity detector did not receive filtered audio")
	}
	if len(request.FilteredMicData) != len(decoded) || request.PrevLen != len(decoded) {
		t.Fatal("the first packet did not advance both stream buffers")
	}
}
