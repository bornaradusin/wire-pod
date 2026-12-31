//go:build !whispercpp

package wirepod_whispercpp

// Builds without whisper.cpp: the option shows as not available.

func Available() bool { return false }

func engineLoaded() bool { return false }

func engineLoad(string) error { return errNotBuilt }

func engineFree() {}

func engineRun([]float32, string, int) (string, error) { return "", errNotBuilt }
