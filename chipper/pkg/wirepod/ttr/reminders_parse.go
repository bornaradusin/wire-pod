package wirepod_ttr

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Spoken reminders, part 1: understanding "remind me to take the washing out in 20 minutes",
// "remind me at 5 pm to call mum", "what are my reminders" and "cancel my reminders" (English).

const (
	reminderSet    = "set"
	reminderList   = "list"
	reminderCancel = "cancel"
)

type reminderRequest struct {
	Kind     string
	Task     string // what to remind about, already said back to the user ("my" -> "your")
	Conn     string // how the task was joined: "to", "that", "about" or ""
	At       time.Time
	HasTime  bool
	Relative bool // "in 20 minutes" rather than "at 5 pm"
	In       time.Duration
}

const (
	clockNone  = 0
	clockAM    = 1
	clockPM    = 2
	clockFixed = 3 // noon, midnight
)

type clockTime struct {
	h, m int
	ampm int
}

var (
	reRemAMPM     = regexp.MustCompile(`\b([ap])\s?\.\s?m\b\.?`)
	reRemDigitAM  = regexp.MustCompile(`(\d)(am|pm)\b`)
	reRemOclock   = regexp.MustCompile(`o'?\s?clock`)
	reRemDot      = regexp.MustCompile(`\.(\D|$)`)
	reRemClock    = regexp.MustCompile(`^(\d{1,2})[:.](\d{2})$`)
	reRemClock4   = regexp.MustCompile(`^(\d{1,2})(\d{2})$`)
	reRemTwoDigit = regexp.MustCompile(`^\d{2}$`)
)

func reminderTokens(s string) []string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("’", "'", "‘", "'").Replace(s)
	s = reRemAMPM.ReplaceAllString(s, " ${1}m ")
	s = reRemDigitAM.ReplaceAllString(s, "$1 $2")
	s = reRemOclock.ReplaceAllString(s, " oclock ")
	s = reRemDot.ReplaceAllString(s, " ${1}")
	s = strings.NewReplacer(",", " ", "!", " ", "?", " ", ";", " ", "\"", " ", "-", " ").Replace(s)
	return strings.Fields(s)
}

func hasWords(toks []string, words ...string) bool {
	if len(toks) < len(words) {
		return false
	}
	for i, w := range words {
		if toks[i] != w {
			return false
		}
	}
	return true
}

func isOneOf(s string, list ...string) bool {
	for _, l := range list {
		if s == l {
			return true
		}
	}
	return false
}

var remOnes = map[string]int{"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7,
	"eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15,
	"sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19}
var remTens = map[string]int{"twenty": 20, "thirty": 30, "forty": 40, "fourty": 40, "fifty": 50, "sixty": 60,
	"seventy": 70, "eighty": 80, "ninety": 90}

// remInt reads a whole number from digits or words ("25", "twenty five").
func remInt(toks []string) (int, int, bool) {
	if len(toks) == 0 {
		return 0, 0, false
	}
	if n, err := strconv.Atoi(toks[0]); err == nil && n >= 0 {
		return n, 1, true
	}
	if v, ok := remOnes[toks[0]]; ok {
		return v, 1, true
	}
	if v, ok := remTens[toks[0]]; ok {
		if len(toks) > 1 {
			if o, ok := remOnes[toks[1]]; ok && o >= 1 && o <= 9 {
				return v + o, 2, true
			}
		}
		return v, 1, true
	}
	return 0, 0, false
}

func remUnit(tok string) (float64, bool) {
	switch tok {
	case "second", "seconds", "sec", "secs":
		return 1, true
	case "minute", "minutes", "min", "mins":
		return 60, true
	case "hour", "hours", "hr", "hrs":
		return 3600, true
	}
	return 0, false
}

func remHalf(toks []string) int {
	if hasWords(toks, "and", "a", "half") {
		return 3
	}
	if hasWords(toks, "and", "half") {
		return 2
	}
	return 0
}

// remAmount reads how many units: "20", "twenty", "an", "a couple of", "one and a half", "1.5".
func remAmount(toks []string) (float64, int, bool) {
	switch {
	case len(toks) == 0:
		return 0, 0, false
	case hasWords(toks, "a", "couple", "of"):
		return 2, 3, true
	case hasWords(toks, "couple", "of"), hasWords(toks, "a", "couple"):
		return 2, 2, true
	case hasWords(toks, "a", "few"):
		return 3, 2, true
	case toks[0] == "few":
		return 3, 1, true
	case toks[0] == "a" || toks[0] == "an":
		return 1, 1, true
	}
	var val float64
	var c int
	if f, err := strconv.ParseFloat(toks[0], 64); err == nil && f > 0 {
		val, c = f, 1
	} else if n, nc, ok := remInt(toks); ok {
		val, c = float64(n), nc
	} else {
		return 0, 0, false
	}
	// "one and a half hours"
	if h := remHalf(toks[c:]); h > 0 && c+h < len(toks) {
		if _, ok := remUnit(toks[c+h]); ok {
			val += 0.5
			c += h
		}
	}
	return val, c, true
}

// remDuration reads "20 minutes", "an hour and a half", "half an hour", "2 hours 30 minutes".
func remDuration(toks []string) (time.Duration, int, bool) {
	total := 0.0
	i := 0
	for {
		j := i
		if i > 0 && i < len(toks) && toks[i] == "and" {
			j = i + 1
		}
		rest := toks[j:]
		var secs float64
		n := 0
		switch {
		case hasWords(rest, "half", "an", "hour"), hasWords(rest, "half", "a", "hour"):
			secs, n = 1800, 3
		case hasWords(rest, "half", "hour"):
			secs, n = 1800, 2
		case hasWords(rest, "half", "a", "minute"):
			secs, n = 30, 3
		case hasWords(rest, "a", "quarter", "of", "an", "hour"):
			secs, n = 900, 5
		case hasWords(rest, "quarter", "of", "an", "hour"), hasWords(rest, "a", "quarter", "of", "hour"):
			secs, n = 900, 4
		case hasWords(rest, "a", "quarter", "hour"):
			secs, n = 900, 3
		case hasWords(rest, "quarter", "hour"):
			secs, n = 900, 2
		default:
			amt, c, ok := remAmount(rest)
			if !ok || c >= len(rest) {
				break
			}
			u, ok := remUnit(rest[c])
			if !ok {
				break
			}
			secs, n = amt*u, c+1
			if h := remHalf(rest[n:]); h > 0 {
				secs += 0.5 * u
				n += h
			}
		}
		if n == 0 {
			break
		}
		total += secs
		i = j + n
	}
	if total < 1 || total > 366*24*3600 {
		return 0, 0, false
	}
	return time.Duration(total * float64(time.Second)), i, true
}

// remHour reads an hour 0..24 as digits or words.
func remHour(toks []string) (int, int, bool) {
	h, c, ok := remInt(toks)
	if !ok || h > 24 {
		return 0, 0, false
	}
	if _, err := strconv.Atoi(toks[0]); err == nil && len(toks[0]) > 2 { // "1730" is not an hour
		return 0, 0, false
	}
	return h, c, true
}

func remAMPM(ct clockTime, toks []string, n int) (clockTime, int) {
	if n < len(toks) && toks[n] == "oclock" {
		n++
	}
	if n < len(toks) && (toks[n] == "am" || toks[n] == "pm") {
		if ct.h >= 1 && ct.h <= 12 {
			ct.ampm = map[string]int{"am": clockAM, "pm": clockPM}[toks[n]]
		}
		n++
	}
	return ct, n
}

// remClock reads a time of day: "5 pm", "17:30", "5.30 pm", "five thirty", "half past five",
// "quarter to six", "noon", "midnight".
func remClock(toks []string) (clockTime, int, bool) {
	if len(toks) == 0 {
		return clockTime{}, 0, false
	}
	switch toks[0] {
	case "noon", "midday":
		return clockTime{12, 0, clockFixed}, 1, true
	case "midnight":
		return clockTime{0, 0, clockFixed}, 1, true
	}
	// "half past five", "quarter to six", "ten past five", "20 minutes to 6"
	{
		mins, c, ok := 0, 0, false
		switch {
		case toks[0] == "half":
			mins, c, ok = 30, 1, true
		case toks[0] == "quarter":
			mins, c, ok = 15, 1, true
		case hasWords(toks, "a", "quarter"):
			mins, c, ok = 15, 2, true
		default:
			mins, c, ok = remInt(toks)
			if ok && c < len(toks) && (toks[c] == "minute" || toks[c] == "minutes") {
				c++
			}
		}
		if ok && mins > 0 && mins < 60 && c+1 < len(toks) && isOneOf(toks[c], "past", "after", "to", "before") {
			back := toks[c] == "to" || toks[c] == "before"
			if h, hc, hok := remHour(toks[c+1:]); hok && !(back && mins == 30) && h <= 23 {
				ct := clockTime{h: h, m: mins}
				if back {
					ct.h, ct.m = h-1, 60-mins
					if ct.h == 0 {
						ct.h = 12
					} else if ct.h < 0 {
						ct.h = 23
					}
				}
				ct, n := remAMPM(ct, toks, c+1+hc)
				return ct, n, true
			}
		}
	}
	var ct clockTime
	n := 0
	if m := reRemClock.FindStringSubmatch(toks[0]); m != nil {
		ct.h, _ = strconv.Atoi(m[1])
		ct.m, _ = strconv.Atoi(m[2])
		n = 1
	} else if m := reRemClock4.FindStringSubmatch(toks[0]); m != nil && len(toks[0]) >= 3 {
		ct.h, _ = strconv.Atoi(m[1])
		ct.m, _ = strconv.Atoi(m[2])
		n = 1
	} else if h, c, ok := remHour(toks); ok {
		ct.h, n = h, c
		// minutes after the hour: "five thirty", "5 30", "seven oh five"
		rest := toks[n:]
		if hasWords(rest, "oh") && len(rest) > 1 {
			if mm, ok := remOnes[rest[1]]; ok && mm >= 1 && mm <= 9 {
				ct.m, n = mm, n+2
			}
		} else if mm, mc, ok := remInt(rest); ok && mm >= 10 && mm <= 59 && (reRemTwoDigit.MatchString(rest[0]) || remTens[rest[0]] > 0 || remOnes[rest[0]] >= 10) {
			unitNext := false
			if mc < len(rest) {
				_, unitNext = remUnit(rest[mc])
			}
			if !unitNext {
				ct.m, n = mm, n+mc
			}
		}
	} else {
		return clockTime{}, 0, false
	}
	ct, n = remAMPM(ct, toks, n)
	if ct.h > 23 || ct.m > 59 || (ct.h == 24 && ct.m == 0) {
		if ct.h == 24 && ct.m == 0 {
			ct.h = 0
		} else {
			return clockTime{}, 0, false
		}
	}
	return ct, n, true
}

// remResolve turns a time of day into the next matching moment.
func remResolve(ct clockTime, now time.Time, tomorrow bool, hint int) time.Time {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if tomorrow {
		day = day.AddDate(0, 0, 1)
	}
	at := func(d time.Time, h int) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), h, ct.m, 0, 0, d.Location())
	}
	h, ampm := ct.h, ct.ampm
	if ampm == clockNone && hint != clockNone && h >= 1 && h <= 12 {
		ampm = hint
	}
	switch ampm {
	case clockAM:
		h = h % 12
	case clockPM:
		if h < 12 {
			h += 12
		}
	}
	if ampm != clockNone || h == 0 || h > 12 {
		t := at(day, h)
		if !tomorrow && !t.After(now) {
			t = at(day.AddDate(0, 0, 1), h)
		}
		return t
	}
	// 1..12 without am/pm
	if tomorrow {
		if h >= 7 {
			return at(day, h)
		}
		return at(day, h+12)
	}
	cands := []int{h, h + 12}
	if h == 12 {
		cands = []int{12}
	}
	for d := 0; d < 2; d++ {
		for _, hh := range cands {
			if t := at(day.AddDate(0, 0, d), hh); t.After(now) {
				return t
			}
		}
	}
	return at(day.AddDate(0, 0, 1), h)
}

// dayWordsLen: "in the morning" is three words, "this evening" / "at night" two
func dayWordsLen(rest []string) int {
	if rest[0] == "in" {
		return 3
	}
	return 2
}

var remPronouns = map[string]string{"my": "your", "me": "you", "myself": "yourself", "i": "you", "i'm": "you're",
	"mine": "yours", "i've": "you've", "i'll": "you'll", "i'd": "you'd"}

func remSwapPronouns(toks []string) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		if r, ok := remPronouns[t]; ok {
			out[i] = r
		} else if t == "am" && i > 0 && toks[i-1] == "i" {
			out[i] = "are"
		} else {
			out[i] = t
		}
	}
	return out
}

// parseReminder: ok is false when the text isn't about reminders at all (it then goes on to the
// other commands and the AI). A reminder without a time has HasTime false.
func parseReminder(text string, now time.Time) (reminderRequest, bool) {
	toks := reminderTokens(text)
	if len(toks) == 0 {
		return reminderRequest{}, false
	}
	trigEnd := -1
	mentions := false
	for i, t := range toks {
		if t == "remind" && i+1 < len(toks) && (toks[i+1] == "me" || toks[i+1] == "us") && trigEnd < 0 {
			trigEnd = i + 2
		}
		if t == "reminder" || t == "reminders" {
			mentions = true
			if trigEnd < 0 && t == "reminder" {
				// "set a reminder", "add reminder", "give me a reminder" (not "do I have a reminder")
				for k := i - 1; k >= 0 && k >= i-2; k-- {
					if isOneOf(toks[k], "set", "add", "create", "make", "new", "put") {
						trigEnd = i + 1
					}
				}
				if i > 0 && isOneOf(toks[i-1], "a", "an") && !(i > 1 && isOneOf(toks[i-2], "have", "got", "any")) {
					trigEnd = i + 1
				}
			}
		}
	}
	remindMe := trigEnd >= 0 && trigEnd >= 2 && toks[trigEnd-2] == "remind"
	if mentions && !remindMe && len(toks) <= 9 {
		for _, t := range toks {
			if isOneOf(t, "cancel", "delete", "remove", "clear", "forget", "stop", "drop", "erase") {
				return reminderRequest{Kind: reminderCancel}, true
			}
		}
		if trigEnd < 0 {
			return reminderRequest{Kind: reminderList}, true
		}
	}
	if trigEnd < 0 {
		return reminderRequest{}, false
	}

	removed := make([]bool, len(toks))
	mark := func(from, to int) {
		for k := from; k < to && k < len(toks); k++ {
			removed[k] = true
		}
	}
	mark(0, trigEnd)
	req := reminderRequest{Kind: reminderSet}

	// day words: tomorrow, tonight, this evening, in the morning...
	tomorrow, hint := false, clockNone
	for i := 0; i < len(toks); i++ {
		rest := toks[i:]
		switch {
		case rest[0] == "tomorrow":
			tomorrow = true
			n := 1
			if len(rest) > 1 && isOneOf(rest[1], "morning", "afternoon", "evening", "night") {
				hint = map[bool]int{true: clockAM, false: clockPM}[rest[1] == "morning"]
				n = 2
			}
			mark(i, i+n)
		case rest[0] == "tonight":
			hint = clockPM
			mark(i, i+1)
		case rest[0] == "today":
			mark(i, i+1)
		case hasWords(rest, "this", "morning"), hasWords(rest, "in", "the", "morning"):
			hint = clockAM
			mark(i, i+dayWordsLen(rest))
		case hasWords(rest, "this", "afternoon"), hasWords(rest, "this", "evening"),
			hasWords(rest, "in", "the", "afternoon"), hasWords(rest, "in", "the", "evening"), hasWords(rest, "at", "night"):
			hint = clockPM
			mark(i, i+dayWordsLen(rest))
		}
	}

	// the time: a duration ("in 20 minutes", "20 minutes from now") first, else a time of day
	found := false
	for i := 0; i < len(toks) && !found; i++ {
		if removed[i] && i >= trigEnd {
			continue
		}
		if isOneOf(toks[i], "in", "after", "within") {
			if d, n, ok := remDuration(toks[i+1:]); ok {
				req.In, req.Relative, found = d, true, true
				mark(i, i+1+n)
			}
		} else if d, n, ok := remDuration(toks[i:]); ok && (hasWords(toks[i+n:], "from", "now") || hasWords(toks[i+n:], "later")) {
			req.In, req.Relative, found = d, true, true
			mark(i, i+n+map[bool]int{true: 2, false: 1}[toks[i+n] == "from"])
		}
	}
	for i := 0; i < len(toks) && !found; i++ {
		if removed[i] && i >= trigEnd {
			continue
		}
		if isOneOf(toks[i], "at", "by", "around") || (toks[i] == "for" && i > 0 && toks[i-1] == "reminder") {
			if ct, n, ok := remClock(toks[i+1:]); ok {
				req.At = remResolve(ct, now, tomorrow, hint)
				found = true
				mark(i, i+1+n)
				// "at 5 to call mum": an "about"/"oclock" left over is not part of the task
			}
		}
	}
	if found && req.Relative {
		req.At = now.Add(req.In).Truncate(time.Second)
	}
	req.HasTime = found

	var task []string
	for i := trigEnd; i < len(toks); i++ {
		if !removed[i] {
			task = append(task, toks[i])
		}
	}
	for len(task) > 0 && isOneOf(task[0], "please", "and", "then") {
		task = task[1:]
	}
	for len(task) > 0 && isOneOf(task[len(task)-1], "please", "okay", "ok", "thanks", "and", "then", "wally", "vector") {
		task = task[:len(task)-1]
	}
	if len(task) > 0 {
		switch task[0] {
		case "to", "that":
			req.Conn, task = task[0], task[1:]
		case "about", "of":
			req.Conn, task = "about", task[1:]
		}
	}
	if !found && req.Conn == "" && len(task) > 0 {
		// "remind me what you can do", "remind me who you are": a question for the AI
		return reminderRequest{}, false
	}
	if !found && req.Conn == "about" {
		return reminderRequest{}, false
	}
	req.Task = strings.Join(remSwapPronouns(task), " ")
	return req, true
}
