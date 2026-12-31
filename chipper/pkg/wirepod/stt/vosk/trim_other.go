//go:build !linux || !cgo

package wirepod_vosk

// Windows and Mac give freed memory back by themselves
func releaseNativeMemory() {}
