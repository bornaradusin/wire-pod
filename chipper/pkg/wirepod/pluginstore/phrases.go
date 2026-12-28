package pluginstore

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// minASCIIWordLen is the shortest single ASCII word a bundle may listen for.
const minASCIIWordLen = 4

// loadStock reads the built-in phrases for the pod's language. A pod that has not been set up
// has no language yet, so there is nothing to check a bundle against.
func loadStock() ([]vars.JsonIntent, error) {
	if vars.Config().STT.Language == "" {
		return nil, errors.New("wire-pod has no language set, finish its setup first")
	}
	return vars.LoadIntents()
}

// matchKey folds a phrase the way ttr.customIntentHandler does before it compares.
func matchKey(phrase string) string {
	return strings.ToLower(strings.TrimSpace(phrase))
}

// checkUtterance refuses phrases too short to be safe. wire-pod matches custom intents by
// substring, so "a" or "the" would capture most of what is said to the robot. This is a
// heuristic floor, not a proof that a phrase is unambiguous.
func checkUtterance(u string) error {
	key := matchKey(u)
	if strings.HasPrefix(key, "*") {
		return fmt.Errorf("%q: wildcard phrases are not allowed", u)
	}
	letters, ascii := 0, true
	for _, r := range key {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters++
		}
		if r >= utf8.RuneSelf {
			ascii = false
		}
	}
	if letters == 0 {
		return fmt.Errorf("%q: phrase has no letters", u)
	}
	if ascii && len(strings.Fields(key)) == 1 && letters < minASCIIWordLen {
		return fmt.Errorf("%q: a single word needs at least %d letters", u, minASCIIWordLen)
	}
	return nil
}

// stockConflict reports the first built-in phrase a bundle would take from a different intent.
// Custom intents run before the built-in ones, so any built-in phrase that contains the
// bundle's phrase would stop working.
func stockConflict(intents []BundleIntent, stock []vars.JsonIntent) error {
	for _, bi := range intents {
		for _, u := range bi.Utterances {
			key := matchKey(u)
			for _, si := range stock {
				if si.Name == bi.Intent {
					continue
				}
				for _, phrase := range si.Keyphrases {
					if strings.Contains(strings.ToLower(phrase), key) {
						return fmt.Errorf("phrase %q (%s) would take over the built-in phrase %q (%s)", u, bi.Intent, phrase, si.Name)
					}
				}
			}
		}
	}
	return nil
}
