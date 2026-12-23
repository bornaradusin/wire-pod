package webguard

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func setAccess(a vars.AccessConfig) {
	vars.UpdateConfig(func(c *vars.APIConfig) { c.Access = a })
}

func TestKeyRequired(t *testing.T) {
	setAccess(vars.AccessConfig{})
	for p, want := range map[string]bool{"/api-ha/info": true, "/api-sdk/say_text": false, "/api/get_config": false, "/": false} {
		if keyRequired(p) != want {
			t.Fatalf("no key, %s: want %v", p, want)
		}
	}
	setAccess(vars.AccessConfig{KeyHash: keyHash("wp_x"), LockAll: true, Secret: "s"})
	for p, want := range map[string]bool{
		"/api-ha/info": true, "/api-sdk/say_text": true, "/api/get_config": true, "/cam-stream": true, "/delete_bot": true,
		"/api-sdk/wally_report": false, "/api-sdk/wally_event": false, "/api/get_ota/x.ota": false,
		"/api-auth/status": false, "/": false, "/index.html": false, "/js/app.js": false, "/session-certs/x": false,
	} {
		if keyRequired(p) != want {
			t.Fatalf("locked, %s: want %v", p, want)
		}
	}
	setAccess(vars.AccessConfig{})
}

func TestAuthorized(t *testing.T) {
	a := vars.AccessConfig{KeyHash: keyHash("wp_right"), Secret: "secret"}
	setAccess(a)
	defer setAccess(vars.AccessConfig{})
	r := httptest.NewRequest("GET", "/api-ha/info", nil)
	r.Header.Set("Authorization", "Bearer wp_right")
	if !Authorized(r) {
		t.Fatal("right key refused")
	}
	r = httptest.NewRequest("GET", "/api-sdk/x", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionValue(a)})
	if !Authorized(r) {
		t.Fatal("signed-in browser refused")
	}
	r = httptest.NewRequest("GET", "/api-sdk/x", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "forged"})
	if Authorized(r) {
		t.Fatal("forged cookie accepted")
	}
	setAccess(vars.AccessConfig{})
	r = httptest.NewRequest("GET", "/api-ha/info", nil)
	if Authorized(r) {
		t.Fatal("authorized without a key set")
	}
}

func TestNewKey(t *testing.T) {
	k1, _ := newKey()
	k2, _ := newKey()
	if k1 == k2 || len(k1) < 40 || k1[:3] != "wp_" {
		t.Fatalf("bad keys %q %q", k1, k2)
	}
}
