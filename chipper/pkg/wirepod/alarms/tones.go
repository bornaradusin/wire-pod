package alarms

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	// ToneRate is the sample rate of every tone handed to a robot (16 kHz, mono, signed 16 bit LE).
	ToneRate        = 16000
	toneDirName     = "alarm-tones"
	maxToneSeconds  = 20
	maxToneBytes    = ToneRate * 2 * maxToneSeconds
	maxCustomTones  = 24
	maxUploadBytes  = 3 << 20
	toneNameMaxRune = 40
)

// ToneInfo describes one selectable tone.
type ToneInfo struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Builtin  bool    `json:"builtin"`
	Seconds  float64 `json:"seconds"`
	Describe string  `json:"describe,omitempty"`
}

type builtinTone struct{ id, name, describe string }

// His own sound is played by the robot itself (an animation), so there is no audio for it here.
var builtinTones = []builtinTone{
	{defaultTone, "His own alarm sound", "Wally's own alarm"},
	{"none", "No sound, just his voice", "Only the spoken message"},
}

func isBuiltin(id string) bool {
	for _, t := range builtinTones {
		if t.id == id {
			return true
		}
	}
	return false
}

func pcmBytes(s []int16) []byte {
	out := make([]byte, len(s)*2)
	for i, v := range s {
		out[2*i] = byte(uint16(v))
		out[2*i+1] = byte(uint16(v) >> 8)
	}
	return out
}

type customTone struct {
	slug string
	pcm  []byte
	sec  float64
}

// ToneLibrary is the builtin set plus the custom tones stored under dir/alarm-tones.
type ToneLibrary struct {
	dir          string
	mu           sync.Mutex
	customLoaded bool
	custom       map[string]customTone
}

// NewToneLibrary opens (and creates) the custom tone directory.
func NewToneLibrary(dataDir string) (*ToneLibrary, error) {
	d := filepath.Join(dataDir, toneDirName)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	return &ToneLibrary{dir: d, custom: map[string]customTone{}}, nil
}

var toneSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(name string) string {
	s := strings.Trim(toneSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > toneNameMaxRune {
		s = strings.Trim(s[:toneNameMaxRune], "-")
	}
	return s
}

func (l *ToneLibrary) customPath(id string) (string, error) {
	slug := strings.TrimPrefix(id, toneCustomPrefix)
	if slug == id || !tonePattern.MatchString(id) || slug == "" || strings.ContainsAny(slug, "/\\.") {
		return "", errors.New("invalid custom tone id")
	}
	return filepath.Join(l.dir, slug+".pcm"), nil
}

func (l *ToneLibrary) ensureLoadedLocked() {
	if l.customLoaded {
		return
	}
	l.customLoaded = true
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".pcm") {
			continue
		}
		slug := strings.TrimSuffix(name, ".pcm")
		id := toneCustomPrefix + slug
		if !tonePattern.MatchString(id) {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(l.dir, name))
		if rerr != nil || len(data) > maxToneBytes || len(data)%2 != 0 {
			continue
		}
		l.custom[id] = customTone{slug: slug, pcm: data, sec: toneSeconds(data)}
	}
}

// PCM returns the tone as 16 kHz mono signed 16-bit little-endian samples.
func (l *ToneLibrary) PCM(id string) ([]byte, error) {
	if id == "" {
		id = defaultTone
	}
	if isBuiltin(id) {
		return nil, nil
	}
	if !strings.HasPrefix(id, toneCustomPrefix) || l == nil {
		return nil, fmt.Errorf("unknown tone %q", id)
	}
	if _, err := l.customPath(id); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLoadedLocked()
	ct, ok := l.custom[id]
	if !ok {
		return nil, fmt.Errorf("unknown tone %q", id)
	}
	return ct.pcm, nil
}

// Exists reports whether id names a usable tone.
func (l *ToneLibrary) Exists(id string) bool {
	_, err := l.PCM(id)
	return err == nil
}

func toneSeconds(pcm []byte) float64 { return float64(len(pcm)/2) / ToneRate }

// List returns builtin tones first, then custom tones by name.
func (l *ToneLibrary) List() []ToneInfo {
	out := make([]ToneInfo, 0, len(builtinTones)+4)
	for _, t := range builtinTones {
		out = append(out, ToneInfo{ID: t.id, Name: t.name, Builtin: true, Describe: t.describe})
	}
	if l == nil {
		return out
	}
	l.mu.Lock()
	l.ensureLoadedLocked()
	custom := make([]ToneInfo, 0, len(l.custom))
	for id, ct := range l.custom {
		custom = append(custom, ToneInfo{ID: id, Name: ct.slug, Seconds: ct.sec})
	}
	l.mu.Unlock()
	sort.Slice(custom, func(i, j int) bool { return custom[i].Name < custom[j].Name })
	return append(out, custom...)
}

// AddWAV decodes an uploaded WAV file, normalises it to 16 kHz mono and stores it as a custom tone
// named after name. It returns the tone id.
func (l *ToneLibrary) AddWAV(name string, wav []byte) (string, error) {
	slug := slugify(name)
	if slug == "" {
		return "", errors.New("tone name must contain letters or digits")
	}
	if len(wav) > maxUploadBytes {
		return "", fmt.Errorf("upload larger than %d bytes", maxUploadBytes)
	}
	samples, err := decodeWAV(wav)
	if err != nil {
		return "", err
	}
	if len(samples) == 0 {
		return "", errors.New("the file contains no audio")
	}
	if len(samples) > ToneRate*maxToneSeconds {
		return "", fmt.Errorf("tone is longer than %d seconds", maxToneSeconds)
	}
	return l.storeCustom(slug, pcmBytes(samples))
}

func (l *ToneLibrary) storeCustom(slug string, pcm []byte) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLoadedLocked()
	id := toneCustomPrefix + slug
	path, err := l.customPath(id)
	if err != nil {
		return "", err
	}
	if _, exists := l.custom[id]; !exists && len(l.custom) >= maxCustomTones {
		return "", fmt.Errorf("at most %d custom tones", maxCustomTones)
	}
	if err = atomicWrite(path, pcm, 0o600); err != nil {
		return "", err
	}
	l.custom[id] = customTone{slug: slug, pcm: pcm, sec: toneSeconds(pcm)}
	return id, nil
}

// Delete removes a custom tone. Builtin tones cannot be removed.
func (l *ToneLibrary) Delete(id string) error {
	path, err := l.customPath(id)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLoadedLocked()
	if err = os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			delete(l.custom, id)
			return ErrNotFound
		}
		return err
	}
	delete(l.custom, id)
	return nil
}
