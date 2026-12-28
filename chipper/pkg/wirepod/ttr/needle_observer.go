package wirepod_ttr

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

var needleObserverClient = &http.Client{
	Timeout: 2 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type needleObserver struct {
	endpoint string
	token    string
	pending  chan string
}

func runNeedleObserver(observer *needleObserver, client *http.Client) {
	for text := range observer.pending {
		body, _ := json.Marshal(map[string]string{"query": text})
		req, err := http.NewRequest(http.MethodPost, observer.endpoint, bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+observer.token)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}
}

var configuredNeedleObserver = sync.OnceValue(func() *needleObserver {
	endpoint := strings.TrimSpace(os.Getenv("NEEDLE_MISS_URL"))
	token := strings.TrimSpace(os.Getenv("NEEDLE_MISS_TOKEN"))
	if !voiceServiceEndpoint(endpoint) || token == "" {
		return nil
	}
	observer := &needleObserver{endpoint: endpoint, token: token, pending: make(chan string, 128)}
	go runNeedleObserver(observer, needleObserverClient)
	return observer
})

func observeNeedleMiss(text string) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > needleMaxTextRunes {
		return
	}
	if observer := configuredNeedleObserver(); observer != nil {
		select {
		case observer.pending <- text:
		default:
			// A saturated observer must never delay the robot's answer.
		}
	}
}
