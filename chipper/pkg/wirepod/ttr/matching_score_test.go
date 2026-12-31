package wirepod_ttr

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// Scores Wally's matching on sentences with known answers. MATCH_INTENTS names another phrase list and
// MATCH_NO_NOT=1 turns the "don't" check off, to measure how it was before; MATCH_RESULTS names a file for
// every answer.

func wantOK(want, got string) bool {
	for _, w := range strings.Split(want, "|") {
		if w == got {
			return true
		}
	}
	return false
}

func TestMatchingScore(t *testing.T) {
	if os.Getenv("MATCH_SCORE") == "" {
		t.Skip("set MATCH_SCORE=1")
	}
	path := os.Getenv("MATCH_INTENTS")
	if path == "" {
		path = "../../../intent-data/en-US.json"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var all []vars.JsonIntent
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	old := vars.IntentList
	vars.IntentList = all
	t.Cleanup(func() { vars.IntentList = old; notCheck = true })
	notCheck = os.Getenv("MATCH_NO_NOT") == ""
	// score as a robot with every WallyOS feature (date, snake score, tap game)
	feat := intentFeature
	intentFeature = map[string]string{}
	t.Cleanup(func() { intentFeature = feat })

	type row struct{ Set, Kind, Text, Want, Got, Outcome string }
	var rows []row
	type score struct{ N, Right, Wrong, None int }
	sets := map[string]*score{}
	kinds := map[string]*score{}
	for _, c := range append(append([]nluCase{}, nluCases...), freshCases...) {
		_, got := MatchOnlyIntent(c.text)
		o := "right"
		switch {
		case wantOK(c.want, got):
		case got == "":
			o = "none"
		default:
			o = "wrong"
		}
		rows = append(rows, row{c.set, c.kind, c.text, c.want, got, o})
		for _, s := range []*score{kindScore(sets, c.set), kindScore(kinds, c.set+" "+c.kind)} {
			s.N++
			switch o {
			case "right":
				s.Right++
			case "wrong":
				s.Wrong++
			default:
				s.None++
			}
		}
	}
	for k, s := range sets {
		t.Logf("%-6s %3d: right %d, wrong %d, nothing %d", k, s.N, s.Right, s.Wrong, s.None)
	}
	for k, s := range kinds {
		t.Logf("   %-14s %3d: right %d, wrong %d, nothing %d", k, s.N, s.Right, s.Wrong, s.None)
	}
	for _, r := range rows {
		if r.Outcome != "right" {
			t.Logf("%s %s %q: got %q want %q", r.Outcome, r.Set, r.Text, r.Got, r.Want)
		}
	}
	if out := os.Getenv("MATCH_RESULTS"); out != "" {
		b, _ := json.MarshalIndent(map[string]any{"rows": rows, "sets": sets, "kinds": kinds}, "", " ")
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func kindScore[T any](m map[string]*T, k string) *T {
	if m[k] == nil {
		m[k] = new(T)
	}
	return m[k]
}
