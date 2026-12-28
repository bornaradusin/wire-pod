package wirepod_ttr

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNeedleObserverPostsOnlyTheUnmatchedPhrase(t *testing.T) {
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" ||
			r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["query"] != "a sample question" {
			t.Error("unexpected observation request")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer collector.Close()
	pending := make(chan string, 1)
	pending <- "a sample question"
	close(pending)
	runNeedleObserver(&needleObserver{endpoint: collector.URL, token: "test-token", pending: pending}, collector.Client())
}
