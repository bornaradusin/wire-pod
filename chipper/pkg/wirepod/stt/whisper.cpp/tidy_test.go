package wirepod_whispercpp

import "testing"

func TestTidy(t *testing.T) {
	for in, want := range map[string]string{
		" What time is it?":                      "what time is it?",
		"Turn around. Turn around. Turn around.": "turn around.",
		"turn around turn around":                "turn around",
		"go go go to sleep":                      "go to sleep",
		"[BLANK_AUDIO]":                          "",
		"(wind blowing)":                         "",
		" . ":                                    "",
		"you":                                    "",
		"I love you":                             "i love you",
		"bye bye":                                "bye bye",
		"go go go go":                            "go",
	} {
		if got := tidy(in); got != want {
			t.Errorf("tidy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModelFor(t *testing.T) {
	if modelFor("en-US") != modelEnglish || modelFor("") != modelEnglish || modelFor("de-DE") != modelAll {
		t.Fatal("wrong model for a language")
	}
}
