package webserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func call(t *testing.T, method, name, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, "/api/"+name, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	apiHandler(w, r)
	return w.Code, strings.TrimSpace(w.Body.String())
}

func TestSettingsPageAPI(t *testing.T) {
	dir, _ := os.Getwd()
	os.Chdir(t.TempDir())
	old := vars.Config()
	t.Cleanup(func() { os.Chdir(dir); vars.UpdateConfig(func(c *vars.APIConfig) { *c = old }) })

	if _, v := call(t, http.MethodGet, "end_pause", ""); v != "0.6" {
		t.Fatalf("default pause %q", v)
	}
	if code, _ := call(t, http.MethodPost, "end_pause", `{"value":9}`); code != http.StatusBadRequest {
		t.Fatalf("9 seconds: %d", code)
	}
	if _, v := call(t, http.MethodPost, "end_pause", `{"value":0.8}`); v != "success" {
		t.Fatal(v)
	}
	if _, v := call(t, http.MethodGet, "end_pause", ""); v != "0.8" {
		t.Fatalf("saved pause %q", v)
	}

	// one card on the page saves only its own part
	if _, v := call(t, http.MethodPost, "set_test_features", `{"follow_up":true}`); !strings.Contains(v, "success") {
		t.Fatal(v)
	}
	if _, v := call(t, http.MethodPost, "set_test_features", `{"tasks":{"enable":false,"url":"https://tasks.example.com/v1","token":"secret-token-1234","targets":{"00800581":"family"},"reminders":true}}`); !strings.Contains(v, "success") {
		t.Fatal(v)
	}
	if code, _ := call(t, http.MethodPost, "set_test_features", `{"guesser":{"enable":true,"url":""}}`); code != http.StatusBadRequest {
		t.Fatalf("guesser without an address: %d", code)
	}
	got := vars.Config().Tests
	if !got.FollowUp || got.Motion || got.Guesser.Enable || got.Tasks.Token != "secret-token-1234" || got.Tasks.Targets["00800581"] != "family" {
		t.Fatalf("%+v", got)
	}
	if _, v := call(t, http.MethodGet, "get_test_features", ""); strings.Contains(v, "secret-token") {
		t.Fatal("the page gets the full API key")
	}
}
