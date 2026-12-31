//go:build linux && cgo

package wirepod_vosk

// After recognisers are freed, the C memory allocator often keeps the memory for later instead of giving it
// back to the system, so wire-pod would still look as big. malloc_trim hands it back. Not every C library
// has it (Android, musl), so it's looked up weakly and skipped when missing.

/*
#include <stddef.h>
extern int malloc_trim(size_t pad) __attribute__((weak));
static void wp_trim(void) { if (malloc_trim) malloc_trim(0); }
*/
import "C"

func releaseNativeMemory() {
	C.wp_trim()
}
