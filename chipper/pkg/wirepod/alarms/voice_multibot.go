package alarms

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type voiceTarget struct {
	allRobots bool
	explicit  bool
	ambiguous bool
	esns      []string
}

var (
	allRobotsPhraseRE = regexp.MustCompile(`\b(?:on|for)\s+(?:all|every)\s+(?:the\s+)?(?:robots?|vectors?)\b`)
	thisRobotPhraseRE = regexp.MustCompile(`\b(?:on|for)\s+this\s+(?:robot|vector)\b`)
	voiceStopwords    = map[string]bool{
		"alarm": true, "alarms": true, "all": true, "work": true, "home": true,
		"today": true, "tomorrow": true, "morning": true, "night": true, "tonight": true,
	}
)

type botAlias struct {
	esn   string
	alias string
}

func extractVoiceTargets(rawSpeech, speakingESN string, robots []RobotView) (string, voiceTarget) {
	cleaned := rawSpeech
	var t voiceTarget
	if allRobotsPhraseRE.MatchString(cleaned) {
		cleaned = collapseSpaces(allRobotsPhraseRE.ReplaceAllString(cleaned, " "))
		t.allRobots, t.explicit = true, true
		return cleaned, t
	}
	if thisRobotPhraseRE.MatchString(cleaned) {
		cleaned = collapseSpaces(thisRobotPhraseRE.ReplaceAllString(cleaned, " "))
		t.explicit = true
		t.esns = []string{speakingESN}
		return cleaned, t
	}
	aliases := buildBotAliases(robots)
	if len(aliases) == 0 {
		return cleaned, t
	}
	return matchRobotClauses(cleaned, aliases)
}

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

func buildBotAliases(robots []RobotView) []botAlias {
	var out []botAlias
	seen := map[botAlias]bool{}
	add := func(esn, raw string) {
		norm := cleanAliasText(raw)
		if len(norm) < 2 || voiceStopwords[norm] {
			return
		}
		k := botAlias{esn: esn, alias: norm}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	tailCounts := countHexTails(robots)
	for _, r := range robots {
		add(r.ESN, r.ESN)
		addCallsignAliases(add, r.ESN, r.Nickname)
		addCallsignAliases(add, r.ESN, r.HardwareName)
		if tail := lastFourHex(r.ESN); tail != "" && tailCounts[tail] == 1 {
			add(r.ESN, "robot "+tail)
			add(r.ESN, "vector "+tail)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].alias) > len(out[j].alias) })
	return out
}

// sharedAlias returns the name in s that more than one robot answers to, or "".
func sharedAlias(s string, aliases []botAlias) string {
	owner := map[string]string{}
	shared := map[string]bool{}
	for _, a := range aliases {
		if first, ok := owner[a.alias]; ok && first != a.esn {
			shared[a.alias] = true
		} else {
			owner[a.alias] = a.esn
		}
	}
	padded := " " + s + " "
	for _, a := range aliases {
		if !shared[a.alias] {
			continue
		}
		for _, prep := range []string{" on ", " for "} {
			if strings.Contains(padded, prep+a.alias+" ") || strings.Contains(padded, prep+"robot "+a.alias+" ") {
				return a.alias
			}
		}
	}
	return ""
}

func addCallsignAliases(add func(string, string), esn, name string) {
	c := cleanAliasText(name)
	if c == "" {
		return
	}
	add(esn, c)
	short := strings.TrimPrefix(strings.TrimPrefix(c, "vector "), "robot ")
	short = strings.TrimSpace(short)
	if short == "" {
		return
	}
	add(esn, short)
	if spaced := spaceCallsign(short); spaced != "" {
		add(esn, spaced)
	}
}

func spaceCallsign(s string) string {
	if len(s) < 3 || len(s) > 6 || strings.Contains(s, " ") {
		return ""
	}
	hasDigit, hasAlpha := false, false
	for _, r := range s {
		hasDigit = hasDigit || unicode.IsDigit(r)
		hasAlpha = hasAlpha || unicode.IsLetter(r)
	}
	if !hasDigit || !hasAlpha {
		return ""
	}
	parts := make([]string, 0, len(s))
	for _, r := range s {
		parts = append(parts, string(r))
	}
	return strings.Join(parts, " ")
}

func cleanAliasText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return collapseSpaces(b.String())
}

func countHexTails(robots []RobotView) map[string]int {
	counts := map[string]int{}
	for _, r := range robots {
		if tail := lastFourHex(r.ESN); tail != "" {
			counts[tail]++
		}
	}
	return counts
}

func lastFourHex(esn string) string {
	if len(esn) < 4 {
		return ""
	}
	return esn[len(esn)-4:]
}

func matchRobotClauses(s string, aliases []botAlias) (string, voiceTarget) {
	var t voiceTarget
	picked := map[string]bool{}
	cur := s
	for range 4 {
		next, found := stripOneTargetClause(cur, aliases)
		if len(found) == 0 {
			break
		}
		cur = next
		t.explicit = true
		for _, esn := range found {
			if esn == "" {
				t.ambiguous = true
				continue
			}
			if !picked[esn] {
				picked[esn] = true
				t.esns = append(t.esns, esn)
			}
		}
	}
	sort.Strings(t.esns)
	return cur, t
}

func stripOneTargetClause(s string, aliases []botAlias) (string, []string) {
	padded := " " + s + " "
	for _, prep := range []string{" on ", " for "} {
		idx := strings.Index(padded, prep)
		for idx >= 0 {
			rest := padded[idx+len(prep):]
			if consumed, matched := matchAliasList(rest, aliases); len(matched) > 0 {
				before := strings.TrimSpace(padded[:idx])
				after := strings.TrimSpace(rest[consumed:])
				return collapseSpaces(before + " " + after), matched
			}
			next := strings.Index(padded[idx+len(prep):], prep)
			if next < 0 {
				break
			}
			idx += len(prep) + next
		}
	}
	return s, nil
}

func matchAliasList(rest string, aliases []botAlias) (int, []string) {
	pos := 0
	var matched []string
	for range 8 {
		next := skipPrefixTokens(rest, pos)
		esn, step := matchAliasAt(rest[next:], aliases)
		if step == 0 {
			break
		}
		matched = append(matched, esn)
		pos = next + step
		if !strings.HasPrefix(rest[pos:], " and ") {
			break
		}
		pos += len(" and ")
	}
	// If trailing " and " was not followed by another robot alias, rewind pos cleanly.
	return rewindTrailingJoin(rest, pos, matched)
}

func rewindTrailingJoin(rest string, pos int, matched []string) (int, []string) {
	if len(matched) == 0 {
		return 0, nil
	}
	if strings.HasSuffix(rest[:pos], " and ") {
		pos -= len(" and ")
	}
	return pos, matched
}

func skipPrefixTokens(s string, pos int) int {
	for _, p := range []string{"the ", "robot ", "vector "} {
		if strings.HasPrefix(s[pos:], p) {
			pos += len(p)
		}
	}
	return pos
}

// An empty serial with a nonzero match length means the longest alias is ambiguous.
func matchAliasAt(s string, aliases []botAlias) (string, int) {
	var esn string
	var length int
	for _, a := range aliases {
		end := len(a.alias)
		if length > end {
			break
		}
		if !strings.HasPrefix(s, a.alias) || (end < len(s) && s[end] != ' ') {
			continue
		}
		if length != 0 && esn != a.esn {
			return "", length
		}
		esn, length = a.esn, end
	}
	return esn, length
}

func (e *Engine) anyActive(esns []string) bool {
	for _, esn := range esns {
		if e.Active(esn) {
			return true
		}
	}
	return false
}

func (e *Engine) targetLabels(esns []string) string {
	names := make([]string, len(esns))
	for i, esn := range esns {
		names[i] = e.robotDisplayName(esn)
	}
	if len(names) == 1 {
		return names[0]
	}
	if len(names) == 2 {
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1]
}

func (e *Engine) voiceSetPause(target voiceTarget, pause bool, robots []RobotView) string {
	targets := target.esns
	if target.allRobots || len(targets) == 0 {
		return e.voicePodPause(pause)
	}
	for _, esn := range targets {
		p := pause
		if _, err := e.store.SetRobotMeta(esn, nil, &p); err != nil {
			return fmt.Sprintf("I could not update %s.", e.robotDisplayName(esn))
		}
		if pause {
			e.Dismiss(Selector{ESN: esn})
		}
	}
	e.Wake()
	_ = robots
	if pause {
		return "Alarms are paused on " + e.targetLabels(targets) + "."
	}
	return "Alarms are back on for " + e.targetLabels(targets) + "."
}
