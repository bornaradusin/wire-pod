package sdkapp

// Live events for Home Assistant (GET /api-ha/events, server-sent events).
// Events: hello (on connect), state, settings, robots, button.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type haEvent struct {
	name string
	data []byte
}

var (
	haSubsMu sync.Mutex
	haSubs   = map[chan haEvent]struct{}{}
	// when the last Home Assistant client was connected (zero while one is connected)
	haLastSeen time.Time
)

// haPublish sends an event to every connected client; a slow client loses events, never blocks wire-pod
func haPublish(name string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	haSubsMu.Lock()
	defer haSubsMu.Unlock()
	for ch := range haSubs {
		select {
		case ch <- haEvent{name, b}:
		default:
		}
	}
}

// haConnected: a Home Assistant client is connected now, or was within the last 10 minutes
func haConnected() bool {
	haSubsMu.Lock()
	defer haSubsMu.Unlock()
	return len(haSubs) > 0 || (!haLastSeen.IsZero() && time.Since(haLastSeen) < 10*time.Minute)
}

func haSubscriberCount() int {
	haSubsMu.Lock()
	defer haSubsMu.Unlock()
	return len(haSubs)
}

func haEventsHandler(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch := make(chan haEvent, 64)
	haSubsMu.Lock()
	haSubs[ch] = struct{}{}
	haSubsMu.Unlock()
	defer func() {
		haSubsMu.Lock()
		delete(haSubs, ch)
		if len(haSubs) == 0 {
			haLastSeen = time.Now()
		}
		haSubsMu.Unlock()
	}()
	haStateStart()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "event: hello\ndata: {\"id\":%q}\n\n", haInstanceID())
	// the settings change with a client connected (the Home Assistant back-button option appears)
	for _, b := range haRobots() {
		if data, err := json.Marshal(map[string]any{"serial": b.Serial, "settings": robotSettings(b.Serial)}); err == nil {
			fmt.Fprintf(w, "event: settings\ndata: %s\n\n", data)
		}
	}
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev := <-ch:
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
