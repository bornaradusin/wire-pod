package vars

import (
	"encoding/json"
	"testing"
)

func TestStripJSONComments(t *testing.T) {
	// The RobotSettings text WallyOS 1.4.9 sent (WallyOS issue 37), shortened.
	wally := "{\n   \"custom_eye_color\" : {\n      \"enabled\" : true,\n      \"hue\" : 0.11\n   },  // WallyOS: amber-gold eyes by default (can still be changed in the app)\n   \"locale\" : \"en-US\"\n}\n"
	got := StripJSONComments(wally)
	var v map[string]interface{}
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("WallyOS's jdoc still isn't JSON: %v\n%s", err, got)
	}
	if v["locale"] != "en-US" {
		t.Fatalf("a key was lost: %v", v)
	}

	cases := map[string]string{
		"valid JSON is left as it is":          `{"a":"x // y","b":"/* z */"}`,
		"comment-like text in strings is kept": `{"url":"http://example.com"} // end`,
		"an unclosed block comment isn't cut":  `{"a":1} /* open`,
		"text that isn't JSON anyway is kept":  `not json // at all`,
		"empty is empty":                       ``,
	}
	want := map[string]string{
		"valid JSON is left as it is":          `{"a":"x // y","b":"/* z */"}`,
		"comment-like text in strings is kept": `{"url":"http://example.com"} `,
		"an unclosed block comment isn't cut":  `{"a":1} /* open`,
		"text that isn't JSON anyway is kept":  `not json // at all`,
		"empty is empty":                       ``,
	}
	for name, in := range cases {
		if got := StripJSONComments(in); got != want[name] {
			t.Errorf("%s: got %q, want %q", name, got, want[name])
		}
	}
	if got := StripJSONComments(`{"a":1, /* note */ "b":2}`); !json.Valid([]byte(got)) {
		t.Errorf("a block comment between keys: %q", got)
	}
}
