package wirepod_ttr

// Intents queued from the web page (for example "take a photo"): the robot is woken up, and its next voice
// request gets the queued intent instead of being transcribed. Used for intents the robot only takes from the
// voice service, not as an app intent.

import (
	"strings"
	"sync"
	"time"
)

type queuedIntent struct {
	intent string
	params map[string]string
	until  time.Time
}

var (
	queuedMu sync.Mutex
	queued   = map[string]queuedIntent{}
)

// QueueIntent makes the next voice request of the robot (within 30 seconds) return this intent.
func QueueIntent(esn, intent string, params map[string]string) {
	queuedMu.Lock()
	defer queuedMu.Unlock()
	queued[strings.ToLower(esn)] = queuedIntent{intent: intent, params: params, until: time.Now().Add(30 * time.Second)}
}

// DropQueuedIntent forgets a queued intent, for example when waking the robot failed.
func DropQueuedIntent(esn string) {
	queuedMu.Lock()
	defer queuedMu.Unlock()
	delete(queued, strings.ToLower(esn))
}

// TakeQueuedIntent returns and removes the robot's queued intent, if one is waiting.
func TakeQueuedIntent(esn string) (string, map[string]string, bool) {
	queuedMu.Lock()
	defer queuedMu.Unlock()
	q, ok := queued[strings.ToLower(esn)]
	if !ok {
		return "", nil, false
	}
	delete(queued, strings.ToLower(esn))
	if time.Now().After(q.until) {
		return "", nil, false
	}
	return q.intent, q.params, true
}
