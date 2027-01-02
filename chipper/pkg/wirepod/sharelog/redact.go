package sharelog

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// known is what this wire-pod knows to be private, hidden wherever it appears.
type known struct {
	serials   []string
	names     []string // robots, custom commands
	secrets   []string
	places    []string
	hosts     []string
	computers []string
}

// redactor replaces private things with labels. The same thing gets the same label in the whole file,
// so what happened can still be followed.
type redactor struct {
	speech bool // keep what was said
	labels map[string]string
	counts map[string]int
	values map[string]string // private text, lower case -> its kind
	hexes  map[string]string // Wi-Fi names as hex -> the name
	valRe  *regexp.Regexp
}

const (
	hidden       = "[HIDDEN]"
	hiddenSpeech = "[SPEECH HIDDEN]"
)

var (
	podEntryRe = regexp.MustCompile(`^\d{4}\.\d{2}\.\d{2} \d{2}:\d{2}:\d{2}: `)

	// everything after these is something that was said, or comes from it
	speechRe = regexp.MustCompile(`(?s)^((?:Bot \S+ )?(?:Transcribed text|Text(?: \(from test\))?|Parameters [Ss]ent|Name parsed from speech|` +
		`Custom Intent (?:Matched|Parameter)|reminder request|LLM says|LLM prompt|LLM response for \S+|LLM action|Houndify response|Raw response|` +
		`Reminder said on \S+|Reminder set on \S+ for [\d-]+ [\d:]+|Reminders: \S+ says|alarms: \S+ robot=\S+)[: ]) ?.*`)
	speechPartRes = []*regexp.Regexp{
		regexp.MustCompile(`(?s)(, transcribed text: ').*(', device: )`),
		regexp.MustCompile(`(?s)( match for intent \S+ \().*(\))`),
		regexp.MustCompile(`(?s)( told not to \().*(\): intent_)`),
		regexp.MustCompile(`(?s)( plugin .*, response ).*()`),
		regexp.MustCompile(`(?s)(LLM tried to do a command .*\(param: ).*(\))`),
		regexp.MustCompile(`(?s)(alarms: (?:not ringing|could not \w+ finished one-off) ).*?(: )`),
	}
	// the user's own commands and where he lives, hidden with or without speech
	privateRe = regexp.MustCompile(`(?s)^((?:Bot \S+ )?(?:Executing|Custom Intent Exec Output|Name|Country|Lat): ?).*`)

	wifiPathRe = regexp.MustCompile(`(?i)wifi_([0-9a-f]{12})_([0-9a-f]+|hidden)_managed_([a-z0-9]+)`)
	ssidRes    = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:E?SSID)\s*[:=]?\s*'(.+?)'(?:\s+freq|[\s,)]*$|[,)])`),
		regexp.MustCompile(`(?i)\b(?:E?SSID)"?\s*[:=]?\s*"(.+?)"`),
	}
	ssidPlainRe = regexp.MustCompile(`(?i)\b(E?SSID\s*[:=]\s*)([^'"\s\[].*)$`)

	pemRe     = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]+-----.*?(?:-----END [A-Z ]+-----|$)`)
	jwtRe     = regexp.MustCompile(`\beyJ[\w-]+\.[\w-]+(?:\.[\w-]*)?`)
	skRe      = regexp.MustCompile(`\b(?:sk|pk|gsk|xai|ghp|gho)[-_][\w*-]{6,}`)
	passRe    = regexp.MustCompile(`(?i)((?:passphrase|password|passwd|\bpsk|secret)"?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;}]+)`)
	tokenRe   = regexp.MustCompile(`(?i)((?:token|guid|api[_-]?key|appkey|app[_-]?id|\bkey|authorization)"?\s*[:=]\s*(?:bearer\s+)?"?)([\w+/.=~-]{12,})`)
	bearerRe  = regexp.MustCompile(`(?i)(bearer\s+)([\w+/.=~-]{8,})`)
	base64Re  = regexp.MustCompile(`[A-Za-z0-9+/]{22}==`)
	longRe    = regexp.MustCompile(`[A-Za-z0-9+]{32,}={0,2}`)
	uuidRe    = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	emailRe   = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)*\.[A-Za-z]{2,}\b`)
	urlRe     = regexp.MustCompile(`(?i)\b((?:https?|wss?)://)([^\s/"'?#]+)([^\s"']*)`)
	queryRe   = regexp.MustCompile(`([?&][\w.-]+=)[^&\s"']+`)
	lookupRe  = regexp.MustCompile(`(\blookup )([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)`)
	robotRe   = regexp.MustCompile(`\bVector[-_ ][A-Z0-9]{4}\b`)
	serialRe  = regexp.MustCompile(`(?i)(?:\bpc )?\b00[0-9a-f]{6}\b`)
	macRe     = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(?:[:-][0-9a-f]{2}){5}\b`)
	ip4Re     = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	ip6Re     = regexp.MustCompile(`(?i)[0-9a-f:]*:[0-9a-f:]*:[0-9a-f:.]*`)
	geoRe     = regexp.MustCompile(`(?i)(\b(?:lat|lon|lng|latitude|longitude)"?\s*[:=]\s*"?)-?\d+(?:\.\d+)?`)
	placeRe   = regexp.MustCompile(`(?i)((?:default_location|location|city)\\?"\s*:\s*\\?")[^"\\]*`)
	homeDirRe = regexp.MustCompile(`(?i)((?:[A-Z]:)?[\\/]+(?:Users|home)[\\/]+)([^\\/\s"':]+)`)
)

// hosts everyone uses say nothing about anyone
var commonHosts = []string{"escapepod.local", "localhost", "github.com", "githubusercontent.com", "github.io",
	"openai.com", "together.xyz", "together.ai", "groq.com", "houndify.com", "weatherapi.com", "openweathermap.org",
	"alphacephei.com", "huggingface.co", "anki.com", "digitaldreamlabs.com", "pvic.xyz"}

// names too ordinary to hide
var commonNames = map[string]bool{"vector": true, "wally": true, "cozmo": true, "robot": true, "wire-pod": true, "intent": true}

func newRedactor(k known, speech bool) *redactor {
	r := &redactor{speech: speech, labels: map[string]string{}, counts: map[string]int{}, values: map[string]string{}, hexes: map[string]string{}}
	add := func(kind string, min int, list []string) {
		for _, v := range list {
			if v = strings.TrimSpace(v); len(v) >= min {
				r.values[strings.ToLower(v)] = kind
			}
		}
	}
	for _, n := range k.names {
		if !commonNames[strings.ToLower(strings.TrimSpace(n))] {
			add("NAME", 3, []string{n})
		}
	}
	add("PLACE", 4, k.places)
	add("COMPUTER", 4, k.computers)
	for _, h := range k.hosts {
		if !commonHost(h) && net.ParseIP(h) == nil {
			add("HOST", 4, []string{h})
		}
	}
	add("ROBOT", 4, k.serials)
	add("SECRET", 6, k.secrets)
	return r
}

func (r *redactor) label(kind, value string) string {
	if kind == "SECRET" {
		return hidden
	}
	key := kind + " " + strings.ToLower(value)
	if l, ok := r.labels[key]; ok {
		return l
	}
	r.counts[kind]++
	l := fmt.Sprintf("[%s-%d]", kind, r.counts[kind])
	r.labels[key] = l
	return l
}

// learn finds the Wi-Fi names in a text, so they are also hidden where nothing says it is one.
// Call it for every text before the first clean.
func (r *redactor) learn(text string) {
	add := func(ssid string) {
		if len(ssid) < 3 {
			return
		}
		r.values[strings.ToLower(ssid)] = "WIFI"
		r.hexes[hex.EncodeToString([]byte(ssid))] = ssid
	}
	for _, m := range wifiPathRe.FindAllStringSubmatch(text, -1) {
		if b, err := hex.DecodeString(m[2]); err == nil {
			add(string(b))
		}
	}
	for _, line := range strings.Split(text, "\n") {
		for _, re := range ssidRes {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				add(m[1])
			}
		}
	}
	r.valRe = nil
}

func (r *redactor) buildValues() {
	var all []string
	for v := range r.values {
		all = append(all, v)
	}
	for v := range r.hexes {
		all = append(all, v)
	}
	// the longest first, so a part of one never hides only half of another
	sort.Slice(all, func(i, j int) bool {
		if len(all[i]) != len(all[j]) {
			return len(all[i]) > len(all[j])
		}
		return all[i] < all[j]
	})
	for i, v := range all {
		all[i] = regexp.QuoteMeta(v)
	}
	if len(all) == 0 {
		all = []string{`\z.`} // nothing
	}
	r.valRe = regexp.MustCompile(`(?i)` + strings.Join(all, "|"))
}

func wordByte(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func (r *redactor) hideValues(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range r.valRe.FindAllStringIndex(s, -1) {
		v := strings.ToLower(s[m[0]:m[1]])
		kind, ok := r.values[v]
		if !ok {
			v, kind = r.hexes[v], "WIFI"
		}
		// secrets also inside words, the rest only as whole words
		if kind != "SECRET" && (wordByte(s, m[0]) && wordByte(s, m[0]-1) || wordByte(s, m[1]-1) && wordByte(s, m[1])) {
			continue
		}
		b.WriteString(s[last:m[0]])
		b.WriteString(r.label(kind, v))
		last = m[1]
	}
	return b.String() + s[last:]
}

// cleanPod cleans wire-pod's own log. One entry can have several lines (an AI answer, for example).
func (r *redactor) cleanPod(text string) string {
	var out strings.Builder
	var entry []string
	flush := func() {
		if len(entry) == 0 {
			return
		}
		s := strings.Join(entry, "\n")
		stamp := podEntryRe.FindString(s)
		out.WriteString(stamp + r.clean(r.podPrivate(s[len(stamp):])) + "\n")
		entry = nil
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if podEntryRe.MatchString(line) {
			flush()
		}
		entry = append(entry, line)
	}
	flush()
	return out.String()
}

func (r *redactor) podPrivate(s string) string {
	s = privateRe.ReplaceAllString(s, "${1}"+hidden)
	if r.speech {
		return s
	}
	s = speechRe.ReplaceAllString(s, "${1} "+hiddenSpeech)
	for _, re := range speechPartRes {
		s = re.ReplaceAllString(s, "${1}"+hiddenSpeech+"${2}")
	}
	return s
}

// clean hides everything private in a text except speech.
func (r *redactor) clean(s string) string {
	if r.valRe == nil {
		r.buildValues()
	}
	s = pemRe.ReplaceAllString(s, hidden)
	s = wifiPathRe.ReplaceAllStringFunc(s, func(m string) string {
		p := wifiPathRe.FindStringSubmatch(m)
		ssid := p[2]
		if b, err := hex.DecodeString(ssid); err == nil {
			ssid = string(b)
		}
		var mac []string
		for i := 0; i < 12; i += 2 {
			mac = append(mac, p[1][i:i+2])
		}
		return "wifi_" + r.label("MAC", strings.Join(mac, ":")) + "_" + r.label("WIFI", ssid) + "_managed_" + p[3]
	})
	for _, re := range ssidRes {
		lines := strings.Split(s, "\n")
		for i, line := range lines {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				if !strings.HasPrefix(m[1], "[WIFI-") {
					lines[i] = strings.ReplaceAll(lines[i], m[1], r.label("WIFI", m[1]))
				}
			}
		}
		s = strings.Join(lines, "\n")
	}
	s = r.hideValues(s)

	s = jwtRe.ReplaceAllString(s, hidden)
	s = skRe.ReplaceAllString(s, hidden)
	s = passRe.ReplaceAllString(s, "${1}"+hidden)
	s = bearerRe.ReplaceAllString(s, "${1}"+hidden)
	s = tokenRe.ReplaceAllString(s, "${1}"+hidden)
	s = urlRe.ReplaceAllStringFunc(s, r.cleanURL)
	s = lookupRe.ReplaceAllStringFunc(s, func(m string) string {
		p := lookupRe.FindStringSubmatch(m)
		if commonHost(p[2]) {
			return m
		}
		return p[1] + r.label("HOST", p[2])
	})
	s = emailRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasSuffix(m, ".service") {
			return m // systemd's names look the same
		}
		return hidden
	})
	s = base64Re.ReplaceAllString(s, hidden)
	s = longRe.ReplaceAllStringFunc(s, func(m string) string {
		// long names of functions in crash reports aren't secrets, and neither are words without digits
		if strings.HasPrefix(m, "ZN") || strings.Contains(m, "Anki") || !strings.ContainsAny(m, "0123456789") || strings.Trim(m, "0") == "" {
			return m
		}
		return hidden
	})
	each := func(re *regexp.Regexp, kind string) {
		s = re.ReplaceAllStringFunc(s, func(m string) string { return r.label(kind, m) })
	}
	each(uuidRe, "ID")
	each(robotRe, "ROBOT-NAME")
	s = serialRe.ReplaceAllStringFunc(s, func(m string) string {
		if m == "00000000" || len(m) > 8 {
			return m // nothing, or a place in a crash report
		}
		return r.label("ROBOT", m)
	})
	s = macRe.ReplaceAllStringFunc(s, func(m string) string { return r.label("MAC", strings.ReplaceAll(m, "-", ":")) })
	s = ip4Re.ReplaceAllStringFunc(s, r.cleanIP)
	s = ip6Re.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) < 6 || !strings.ContainsAny(m, "0123456789") {
			return m
		}
		return r.cleanIP(m)
	})
	s = geoRe.ReplaceAllString(s, "${1}"+hidden)
	s = placeRe.ReplaceAllString(s, "${1}"+hidden)
	s = homeDirRe.ReplaceAllString(s, "${1}[USER]")
	if strings.Contains(s, "\n") {
		lines := strings.Split(s, "\n")
		for i := range lines {
			lines[i] = r.plainSSID(lines[i])
		}
		return strings.Join(lines, "\n")
	}
	return r.plainSSID(s)
}

// plainSSID hides the rest of the line: a Wi-Fi name without quotes can have spaces.
func (r *redactor) plainSSID(line string) string {
	return ssidPlainRe.ReplaceAllString(line, "${1}"+hidden)
}

func (r *redactor) cleanIP(m string) string {
	ip := net.ParseIP(m)
	switch {
	case ip == nil, ip.IsLoopback(), ip.IsUnspecified(), ip.IsMulticast(), ip.Equal(net.IPv4bcast):
		return m
	case strings.HasPrefix(m, "3.0.2."), strings.HasPrefix(m, "255."):
		return m // a WallyOS or WireOS version, a netmask
	case ip.IsPrivate(), ip.IsLinkLocalUnicast():
		return r.label("IP", ip.String())
	}
	return r.label("PUBLIC-IP", ip.String())
}

func (r *redactor) cleanURL(m string) string {
	p := urlRe.FindStringSubmatch(m)
	host := p[2]
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	rest := queryRe.ReplaceAllString(p[3], "${1}"+hidden)
	name := host
	port := ""
	if u, err := url.Parse("http://" + host); err == nil && u.Hostname() != "" {
		name = u.Hostname()
		if u.Port() != "" {
			port = ":" + u.Port()
		}
	}
	if !strings.Contains(name, "[") && !commonHost(name) && net.ParseIP(name) == nil {
		return p[1] + r.label("HOST", name) + port + rest
	}
	return p[1] + host + rest
}

func commonHost(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	for _, c := range commonHosts {
		if h == c || strings.HasSuffix(h, "."+c) {
			return true
		}
	}
	return false
}
