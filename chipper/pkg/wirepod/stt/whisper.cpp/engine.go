//go:build whispercpp

package wirepod_whispercpp

// whisper.cpp is linked in statically: build it with build-whispercpp.sh, then build wire-pod with
// -tags whispercpp and its include and lib folders in CGO_CFLAGS / CGO_LDFLAGS.

/*
#cgo CFLAGS: -O2
#cgo LDFLAGS: -lwhisper -lggml -lggml-cpu -lggml-base
// Linux: the C++ library goes into the program, so it runs on older systems than the build machine (Debian 12, Pi OS)
#cgo linux,!android LDFLAGS: -Wl,-Bstatic -lstdc++ -Wl,-Bdynamic -static-libgcc -lm -lpthread
#cgo android LDFLAGS: -lc++_static -lc++abi -lm -llog
#cgo darwin LDFLAGS: -lc++ -framework Accelerate
#cgo windows LDFLAGS: -Wl,-Bstatic -lstdc++ -lwinpthread -Wl,-Bdynamic
#include <stdlib.h>
#include <whisper.h>

static void wp_quiet(enum ggml_log_level level, const char * text, void * user_data) {}

static struct whisper_context * wp_load(const char * path) {
	whisper_log_set(wp_quiet, NULL);
	struct whisper_context_params cp = whisper_context_default_params();
	cp.use_gpu = false;
	return whisper_init_from_file_with_params(path, cp);
}

static int wp_run(struct whisper_context * ctx, const float * samples, int n, const char * lang, int threads, int audio_ctx) {
	struct whisper_full_params p = whisper_full_default_params(WHISPER_SAMPLING_GREEDY);
	p.n_threads = threads;
	p.language = lang;
	p.translate = false;
	p.no_context = true;
	p.no_timestamps = true;
	p.single_segment = true;
	p.print_special = false;
	p.print_progress = false;
	p.print_realtime = false;
	p.print_timestamps = false;
	p.suppress_blank = true;
	p.max_tokens = 48;
	p.audio_ctx = audio_ctx;
	return whisper_full(ctx, p, samples, n);
}
*/
import "C"

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/cpu"
)

var ctx *C.struct_whisper_context

// Available: built in, and on a PC the processor has what whisper.cpp is built for (AVX2, from about 2013 on)
func Available() bool {
	if runtime.GOARCH == "amd64" {
		return cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasBMI2
	}
	return true
}

func engineLoaded() bool { return ctx != nil }

func engineLoad(path string) error {
	cp := C.CString(path)
	defer C.free(unsafe.Pointer(cp))
	c := C.wp_load(cp)
	if c == nil {
		return errors.New("couldn't open the Whisper model")
	}
	ctx = c
	return nil
}

func engineFree() {
	if ctx != nil {
		C.whisper_free(ctx)
		ctx = nil
	}
}

// audioCtx: Whisper always works on 30 seconds (1500 steps, 50 a second). A command is a few seconds, so
// it works on less: what was said plus a margin, at least MinWindow steps. Much less gets it wrong in noise.
// 0 means all 30 s (FullWindow, or a long sentence).
func audioCtx(samples int) int {
	if FullWindow {
		return 0
	}
	n := samples/320 + 128
	if n < MinWindow {
		n = MinWindow
	}
	if n >= 1500 {
		return 0
	}
	return n
}

func engineRun(samples []float32, lang string, threads int) (string, error) {
	if len(samples) == 0 {
		return "", nil
	}
	cl := C.CString(lang)
	defer C.free(unsafe.Pointer(cl))
	if C.wp_run(ctx, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples)), cl, C.int(threads), C.int(audioCtx(len(samples)))) != 0 {
		return "", errors.New("whisper couldn't work out the sound")
	}
	var b strings.Builder
	for i := 0; i < int(C.whisper_full_n_segments(ctx)); i++ {
		b.WriteString(C.GoString(C.whisper_full_get_segment_text(ctx, C.int(i))))
	}
	return b.String(), nil
}
