package wirepod_ttr

import "testing"

// Whisper writes numbers as digits
func TestWords2NumDigits(t *testing.T) {
	for in, want := range map[string]string{
		"set a timer for 10 minutes":               "600",
		"set a timer for 2 minutes and 30 seconds": "150",
		"set a timer for 1 hour":                   "3600",
		"set a timer for 45 seconds":               "45",
		"set a timer for 1 hour and 5 minutes":     "3900",
	} {
		if got := whisperSpeechtoNum(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
