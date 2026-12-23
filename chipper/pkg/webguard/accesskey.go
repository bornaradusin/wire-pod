package webguard

// Access key: an optional secret for API clients such as Home Assistant.
//
// - /api-ha/ always needs it (Authorization: Bearer <key>).
// - With "lock" on, the settings page and the robot API need it too. Browsers sign in once with the key
//   and get a cookie; scripts send the Bearer header. Endpoints the robots call themselves stay open.
// - Only a hash of the key is saved. The key is shown once, when it is made.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const sessionCookie = "wirepod_session"

// paths the robots call themselves; they never need the key
var robotPaths = map[string]bool{
	"/api-sdk/wally_report": true,
	"/api-sdk/wally_event":  true,
	"/api/is_api_v3":        true,
}

var robotPrefixes = []string{"/api/get_ota/", "/api-auth/"}

// ExemptRobotPath marks another path that robots call themselves (no key needed)
func ExemptRobotPath(p string) {
	robotPaths[p] = true
}

func keyHash(key string) string {
	s := sha256.Sum256([]byte(key))
	return hex.EncodeToString(s[:])
}

// InstanceID returns this wire-pod's id, made on first use
func InstanceID() string {
	if id := vars.Config().Access.ID; id != "" {
		return id
	}
	id := uuid.NewString()
	vars.UpdateConfig(func(c *vars.APIConfig) {
		if c.Access.ID == "" {
			c.Access.ID = id
		}
		id = c.Access.ID
	})
	vars.WriteConfigToDisk()
	return id
}

func sessionValue(a vars.AccessConfig) string {
	m := hmac.New(sha256.New, []byte(a.Secret))
	m.Write([]byte(a.KeyHash))
	return hex.EncodeToString(m.Sum(nil))
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func keyMatches(a vars.AccessConfig, key string) bool {
	if a.KeyHash == "" || key == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(keyHash(key)), []byte(a.KeyHash)) == 1
}

// Authorized: the request carries the key (Bearer) or a valid browser sign-in
func Authorized(r *http.Request) bool {
	a := vars.Config().Access
	if a.KeyHash == "" {
		return false
	}
	if b := bearer(r); b != "" {
		if keyMatches(a, b) {
			return true
		}
		failDelay()
		return false
	}
	if c, err := r.Cookie(sessionCookie); err == nil && a.Secret != "" {
		return subtle.ConstantTimeCompare([]byte(c.Value), []byte(sessionValue(a))) == 1
	}
	return false
}

// AccessKeySet: a key exists
func AccessKeySet() bool {
	return vars.Config().Access.KeyHash != ""
}

func keyRequired(p string) bool {
	if p == "/api-ha" || strings.HasPrefix(p, "/api-ha/") {
		return true
	}
	a := vars.Config().Access
	if !a.LockAll || a.KeyHash == "" {
		return false
	}
	if robotPaths[p] {
		return false
	}
	for _, pre := range robotPrefixes {
		if strings.HasPrefix(p, pre) {
			return false
		}
	}
	return isGuardedPath(p) || p == "/delete_bot" || strings.HasPrefix(p, "/sdk-app")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func denyNoKey(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="wire-pod"`)
	msg := "access key needed"
	if !AccessKeySet() {
		msg = "no access key yet: make one on wire-pod's settings page (Home Assistant section)"
	}
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": msg})
}

// a wrong key costs a second; after 10 wrong tries in a minute, 10 seconds each
var (
	failMu     sync.Mutex
	failWindow time.Time
	failCount  int
)

func failDelay() {
	failMu.Lock()
	if time.Since(failWindow) > time.Minute {
		failWindow, failCount = time.Now(), 0
	}
	failCount++
	n := failCount
	failMu.Unlock()
	if n > 10 {
		time.Sleep(10 * time.Second)
		return
	}
	time.Sleep(time.Second)
}

func setSession(w http.ResponseWriter, a vars.AccessConfig) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    sessionValue(a),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Now().Add(365 * 24 * time.Hour),
	})
}

func newKey() (key string, err error) {
	b := make([]byte, 25)
	if _, err = rand.Read(b); err != nil {
		return "", err
	}
	return "wp_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

func newSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

type accessStatus struct {
	KeySet   bool   `json:"key_set"`
	KeyHint  string `json:"key_hint"`
	Created  string `json:"created"`
	LockAll  bool   `json:"lock_all"`
	SignedIn bool   `json:"signed_in"`
}

// AccessAPI: /api-auth/status, new_key, remove_key, lock, sign_in, sign_out
func AccessAPI(w http.ResponseWriter, r *http.Request) {
	a := vars.Config().Access
	action := strings.TrimPrefix(r.URL.Path, "/api-auth/")
	if action == "status" {
		writeJSON(w, http.StatusOK, accessStatus{a.KeyHash != "", a.KeyHint, a.Created, a.LockAll, Authorized(r)})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST"})
		return
	}
	if !RequireJSON(w, r) {
		return
	}
	var body struct {
		Key  string `json:"key"`
		Lock bool   `json:"lock"`
	}
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	// with the lock on, changing the key or the lock needs a signed-in browser (or the key)
	mayChange := !a.LockAll || Authorized(r)
	switch action {
	case "sign_in":
		if !keyMatches(a, strings.TrimSpace(body.Key)) {
			failDelay()
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "that key doesn't match"})
			return
		}
		setSession(w, a)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "sign_out":
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "new_key":
		if !mayChange {
			denyNoKey(w)
			return
		}
		key, err := newKey()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.Access.KeyHash = keyHash(key)
			c.Access.KeyHint = key[len(key)-4:]
			c.Access.Created = time.Now().UTC().Format(time.RFC3339)
			c.Access.Secret = newSecret()
			a = c.Access
		})
		vars.WriteConfigToDisk()
		InstanceID()
		setSession(w, a) // this browser stays signed in
		writeJSON(w, http.StatusOK, map[string]string{"key": key})
	case "remove_key":
		if !mayChange {
			denyNoKey(w)
			return
		}
		vars.UpdateConfig(func(c *vars.APIConfig) {
			c.Access.KeyHash, c.Access.KeyHint, c.Access.Created, c.Access.Secret = "", "", "", ""
			c.Access.LockAll = false
		})
		vars.WriteConfigToDisk()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "lock":
		if !mayChange {
			denyNoKey(w)
			return
		}
		if body.Lock {
			if a.KeyHash == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "make an access key first"})
				return
			}
			// prove the key is at hand, so nobody locks themselves out
			if !Authorized(r) && !keyMatches(a, strings.TrimSpace(body.Key)) {
				failDelay()
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "type the key to turn this on"})
				return
			}
			setSession(w, a)
		}
		vars.UpdateConfig(func(c *vars.APIConfig) { c.Access.LockAll = body.Lock })
		vars.WriteConfigToDisk()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}
