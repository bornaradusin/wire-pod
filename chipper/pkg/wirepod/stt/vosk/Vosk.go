package wirepod_vosk

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	vosk "github.com/kercre123/vosk-api/go"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
)

var GrammerEnable bool = false

var Name string = "vosk"

var model *vosk.VoskModel

// one pool for the general recogniser and one for the grammar one (VOSK_WITH_GRAMMER)
var gpPool, grmPool *recPool[*vosk.VoskRecognizer]

var modelLoaded bool

// idleGrace: how long extra recognisers may sit unused before they're freed (VOSK_IDLE_SECONDS, 0 keeps them all)
func idleGrace() time.Duration {
	if v := os.Getenv("VOSK_IDLE_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 30 * time.Second
}

func newPool(make func() (*vosk.VoskRecognizer, error)) *recPool[*vosk.VoskRecognizer] {
	p := newRecPool(make, idleGrace())
	p.after = func(freed int) {
		releaseNativeMemory()
		logger.Println("Vosk: freed " + strconv.Itoa(freed) + " unused recogniser(s)")
	}
	return p
}

var Grammer string

func Init() error {
	if os.Getenv("VOSK_WITH_GRAMMER") == "true" {
		fmt.Println("Initializing vosk with grammer optimizations")
		GrammerEnable = true
	}
	if vars.Config().PastInitialSetup {
		vosk.SetLogLevel(-1)
		if modelLoaded {
			logger.Println("A model was already loaded, freeing all recognizers and model")
			// recognisers still listening are freed when they finish; the model stays until its last recogniser is gone
			gpPool.retire()
			if grmPool != nil {
				grmPool.retire()
			}
			model.Free()
			releaseNativeMemory()
		}
		sttLanguage := vars.Config().STT.Language
		if len(sttLanguage) == 0 {
			sttLanguage = "en-US"
		}
		modelPath := filepath.Join(vars.VoskModelPath, sttLanguage, "model")
		if _, err := os.Stat(modelPath); err != nil {
			fmt.Println("Path does not exist: " + modelPath)
			return err
		}
		loadStart := time.Now()
		logger.Println("Opening VOSK model (" + modelPath + ")")
		aModel, err := vosk.NewModel(modelPath)
		if err != nil {
			log.Fatal(err)
			return err
		}
		model = aModel
		if GrammerEnable {
			logger.Println("Initializing grammer list")
			Grammer = GetGrammerList(vars.Config().STT.Language)
		}

		logger.Println("Initializing VOSK recognizers")
		grm := Grammer
		var newGrm *recPool[*vosk.VoskRecognizer]
		if GrammerEnable {
			newGrm = newPool(func() (*vosk.VoskRecognizer, error) { return vosk.NewRecognizerGrm(aModel, 16000.0, grm) })
			r, err := vosk.NewRecognizerGrm(aModel, 16000.0, grm)
			if err != nil {
				log.Fatal(err)
			}
			newGrm.warm(r)
		}
		recsmu.Lock()
		grmPool = newGrm
		recsmu.Unlock()
		newGp := newPool(func() (*vosk.VoskRecognizer, error) { return vosk.NewRecognizer(aModel, 16000.0) })
		gpRecognizer, err := vosk.NewRecognizer(aModel, 16000.0)
		if err != nil {
			log.Fatal(err)
		}
		newGp.warm(gpRecognizer)
		recsmu.Lock()
		gpPool = newGp
		recsmu.Unlock()
		modelLoaded = true
		vars.SttBenchFunc = benchSTT
		vars.SttPoolFunc = poolSize
		logger.Println("VOSK initiated successfully")
		runTest()
		vars.SttLoadSeconds = time.Since(loadStart).Seconds()
	}
	return nil
}

// ReleaseMemory hands freed memory back to the system (Linux), e.g. after another engine was closed
func ReleaseMemory() { releaseNativeMemory() }

// Close frees the model when another speech engine is picked. Recognisers still listening finish first.
func Close() {
	if !modelLoaded {
		return
	}
	recsmu.Lock()
	gp, grm := gpPool, grmPool
	recsmu.Unlock()
	gp.retire()
	if grm != nil {
		grm.retire()
	}
	model.Free()
	modelLoaded = false
	vars.SttBenchFunc = nil
	vars.SttPoolFunc = nil
	releaseNativeMemory()
	logger.Println("Vosk closed")
}

func runTest() {
	// make sure recognizer is all loaded into RAM
	logger.Println("Running recognizer test")
	var withGrm bool
	if GrammerEnable {
		logger.Println("Using grammer-optimized recognizer")
		withGrm = true
	} else {
		logger.Println("Using general recognizer")
		withGrm = false
	}
	rec, release := getRec(withGrm)
	defer release()
	pcmBytes, _ := os.ReadFile(TestPCMPath())
	var micData [][]byte
	cTime := time.Now()
	micData = sr.SplitVAD(pcmBytes)
	for _, sample := range micData {
		rec.AcceptWaveform(sample)
	}
	transcribedText, err := recognizeText(rec.FinalResult())
	if err != nil {
		logger.Println("Vosk test returned an invalid result: " + err.Error())
		return
	}
	tTime := time.Now().Sub(cTime)
	logger.Println("Text (from test):", transcribedText)
	if tTime.Seconds() > 3 {
		logger.Println("Vosk test took a while, performance may be degraded. (" + fmt.Sprint(tTime) + ")")
	}
	logger.Println("Vosk test successful! (Took " + fmt.Sprint(tTime) + ")")

}

// TestPCMPath: the short test sentence shipped with wire-pod
func TestPCMPath() string {
	if runtime.GOOS == "android" {
		return vars.AndroidPath + "/static/stttest.pcm"
	}
	return "./stttest.pcm"
}

// benchSTT transcribes PCM with a recogniser from the same pool robots use, for the performance test.
// The text is thrown away, so nothing is matched or sent to a robot.
func benchSTT(pcm []byte) error {
	if !modelLoaded {
		return fmt.Errorf("no speech model loaded")
	}
	withGrm := GrammerEnable && !vars.Config().Knowledge.IntentGraph
	rec, release := getRec(withGrm)
	defer release()
	for _, sample := range sr.SplitVAD(pcm) {
		rec.AcceptWaveform(sample)
	}
	_, err := recognizeText(rec.FinalResult())
	return err
}

// poolSize: recognisers that exist and how many are in use
func poolSize() (total, busy int) {
	recsmu.Lock()
	gp, grm := gpPool, grmPool
	recsmu.Unlock()
	for _, p := range []*recPool[*vosk.VoskRecognizer]{gp, grm} {
		if p != nil {
			t, b := p.size()
			total, busy = total+t, busy+b
		}
	}
	return
}

// recsmu guards which pools are current (a model reload replaces them)
var recsmu sync.Mutex

func poolFor(withGrm bool) *recPool[*vosk.VoskRecognizer] {
	recsmu.Lock()
	defer recsmu.Unlock()
	if withGrm && GrammerEnable && grmPool != nil {
		return grmPool
	}
	return gpPool
}

// getRec: a recogniser to use; call the returned function to hand it back
func getRec(withGrm bool) (*vosk.VoskRecognizer, func()) {
	p := poolFor(withGrm)
	l, err := p.get()
	if err != nil {
		log.Fatal(err)
	}
	return l.rec, func() { p.put(l) }
}

func recognizeText(raw string) (string, error) {
	var result struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return "", err
	}
	return result.Text, nil
}

func feedVoskChunk(rec interface{ AcceptWaveform([]byte) int }, chunk []byte, detect func() (bool, bool)) bool {
	if len(chunk) != 0 {
		rec.AcceptWaveform(chunk)
	}
	done, _ := detect()
	return done
}

func STT(req sr.SpeechRequest) (string, error) {
	logger.Println("(Bot " + req.Device + ", Vosk) Processing...")
	var withGrm bool
	if (vars.Config().Knowledge.IntentGraph || req.IsKG) || !GrammerEnable {
		logger.Println("Using general recognizer")
		withGrm = false
	} else {
		logger.Println("Using grammer-optimized recognizer")
		withGrm = true
	}
	rec, release := getRec(withGrm)
	defer release()
	rec.SetWords(1)
	first := req.FirstReq
	if req.IsOpus {
		first = req.DecodedMicData
	}
	feedVoskChunk(rec, first, req.DetectEndOfSpeech)
	for {
		chunk, err := req.GetNextStreamChunk()
		if req.ReachedListeningLimit(err) {
			break
		}
		if err != nil {
			return "", err
		}
		if feedVoskChunk(rec, chunk, req.DetectEndOfSpeech) {
			break
		}
	}
	transcribedText, err := recognizeText(rec.FinalResult())
	if err != nil {
		return "", fmt.Errorf("invalid Vosk result: %w", err)
	}
	logger.Println("Bot " + req.Device + " Transcribed text: " + transcribedText)
	return transcribedText, nil
}
