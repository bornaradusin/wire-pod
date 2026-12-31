package wirepod_whispercpp

// Whisper on this computer (whisper.cpp, built into wire-pod). The model is downloaded when someone picks
// this engine, and checked before use. Sentences are worked out one at a time: a second robot waits.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
)

var Name string = "whisper.cpp"

// the models: tiny, 8-bit (43 MB). English has its own, more accurate one.
type modelFile struct{ name, sha256 string }

var (
	modelEnglish = modelFile{"ggml-tiny.en-q8_0.bin", "5bc2b3860aa151a4c6e7bb095e1fcce7cf12c7b020ca08dcec0c6d018bb7dd94"}
	modelAll     = modelFile{"ggml-tiny-q8_0.bin", "c2085835d3f50733e2ff6e4b41ae8a2b8d8110461e18821b09a15c40c42d1cca"}
)

const modelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/"

func modelFor(language string) modelFile {
	if language == "" || strings.HasPrefix(language, "en") {
		return modelEnglish
	}
	return modelAll
}

// ModelPath: where the model for a language lives. A model picked in setup.sh (WHISPER_MODEL) is used
// instead when it's there.
func ModelPath(language string) string {
	if m := strings.TrimSpace(os.Getenv("WHISPER_MODEL")); m != "" && !strings.ContainsAny(m, `/\`) {
		p := filepath.Join(vars.WhisperModelPath, "ggml-"+m+".bin")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(vars.WhisperModelPath, modelFor(language).name)
}

// Ready: the model for the language is downloaded
func Ready(language string) bool {
	fi, err := os.Stat(ModelPath(language))
	return err == nil && fi.Size() > 1<<20
}

// Download fetches the model for a language and checks it. progress gets a percentage now and then.
func Download(ctx context.Context, language string, progress func(pct int)) error {
	m := modelFor(language)
	if err := os.MkdirAll(vars.WhisperModelPath, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelURL+m.name, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: server said %s", resp.Status)
	}
	dest := filepath.Join(vars.WhisperModelPath, m.name)
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	last := -1
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				os.Remove(tmp)
				return err
			}
			h.Write(buf[:n])
			done += int64(n)
			if resp.ContentLength > 0 && progress != nil {
				if pct := int(done * 100 / resp.ContentLength); pct != last {
					last = pct
					progress(pct)
				}
			}
			if done > 200<<20 {
				f.Close()
				os.Remove(tmp)
				return errors.New("download: file too big")
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != m.sha256 {
		os.Remove(tmp)
		return errors.New("download: the file isn't the expected one")
	}
	return os.Rename(tmp, dest)
}

// FullWindow makes Whisper work on all 30 seconds every time (slower; only for comparing).
// MinWindow: the least it works on, in steps of 20 ms.
var (
	FullWindow = false
	MinWindow  = 768
)

var (
	mu       sync.Mutex // one sentence at a time, and no model change during one
	loadedAt string     // model file loaded
)

func threads() int {
	n := runtime.NumCPU()
	if n > 4 {
		n = 4
	}
	if n < 1 {
		n = 1
	}
	return n
}

// Init loads the model for the configured language (again, if the language changed)
func Init() error {
	if !Available() {
		return errNotBuilt
	}
	language := vars.Config().STT.Language
	path := ModelPath(language)
	if !Ready(language) {
		return fmt.Errorf("the Whisper model for %s isn't downloaded", language)
	}
	mu.Lock()
	defer mu.Unlock()
	if loadedAt == path && engineLoaded() {
		return nil
	}
	start := time.Now()
	engineFree()
	if err := engineLoad(path); err != nil {
		return err
	}
	loadedAt = path
	vars.SttLoadSeconds = time.Since(start).Seconds()
	vars.SttBenchFunc = benchSTT
	vars.SttPoolFunc = nil
	logger.Println("Whisper (on this computer) loaded " + filepath.Base(path) + fmt.Sprintf(" in %.1f s", vars.SttLoadSeconds))
	return nil
}

// Close frees the model, when another engine is picked
func Close() {
	mu.Lock()
	defer mu.Unlock()
	engineFree()
	loadedAt = ""
	vars.SttBenchFunc = nil
}

func language() string { return vars.WhisperLanguage(vars.Config().STT.Language) }

func STT(req sr.SpeechRequest) (string, error) {
	logger.Println("(Bot " + req.Device + ", Whisper on this computer) Processing...")
	var err error
	for {
		_, err = req.GetNextStreamChunk()
		if req.ReachedListeningLimit(err) {
			break
		}
		if err != nil {
			return "", err
		}
		if done, _ := req.DetectEndOfSpeech(); done {
			break
		}
	}
	text, err := process(req.DecodedMicData)
	if err != nil {
		return "", err
	}
	logger.Println("Bot " + req.Device + " Transcribed text: " + text)
	return text, nil
}

func process(pcm []byte) (string, error) {
	samples := toFloat(padPCM(pcm))
	mu.Lock()
	defer mu.Unlock()
	if !engineLoaded() {
		return "", errors.New("no Whisper model loaded")
	}
	text, err := engineRun(samples, language(), threads())
	if err != nil {
		return "", err
	}
	return tidy(text), nil
}

// benchSTT: for the performance test; the text is thrown away
func benchSTT(pcm []byte) error {
	_, err := process(pcm)
	return err
}

// padPCM: Whisper wants at least a second of sound
func padPCM(data []byte) []byte {
	const minBytes = 16000 * 2 * 1020 / 1000
	if len(data) >= minBytes {
		return data
	}
	return append(append([]byte(nil), data...), make([]byte, minBytes-len(data))...)
}

func toFloat(buf []byte) []float32 {
	out := make([]float32, len(buf)/2)
	for i := range out {
		out[i] = float32(int16(binary.LittleEndian.Uint16(buf[i*2:]))) / 32768
	}
	return out
}

// tidy: lower case, nothing for noise, and repeats Whisper makes up cut out: a phrase said twice or more
// in a row ("turn around turn around") once, a single word three or more times ("go go go") once.
// "bye bye" stays.
func tidy(s string) string {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	var out []string
	for i := 0; i < len(words); {
		j := i
		for j < len(words) && words[j] == words[i] {
			j++
		}
		if j-i >= 3 {
			out = append(out, words[i])
		} else {
			out = append(out, words[i:j]...)
		}
		i = j
	}
	words = out
	for n := len(words) / 2; n >= 2; n-- {
		for i := 0; i+2*n <= len(words); i++ {
			if strings.Join(words[i:i+n], " ") == strings.Join(words[i+n:i+2*n], " ") {
				words = append(words[:i+n], words[i+2*n:]...)
				i--
			}
		}
	}
	s = strings.Join(words, " ")
	if strings.Trim(s, " .,!?") == "" || isNoise(s) {
		return ""
	}
	return s
}

// what Whisper writes for silence or noise
func isNoise(s string) bool {
	t := strings.Trim(s, " .,!?")
	return strings.HasPrefix(t, "[") || strings.HasPrefix(t, "(") || t == "you" || t == "thank you for watching"
}

var errNotBuilt = errors.New("Whisper on this computer isn't part of this build")
