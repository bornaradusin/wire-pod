package pluginstore

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

type memIntents struct {
	mu      sync.Mutex
	items   []vars.CustomIntent
	failErr error
}

func (m *memIntents) Replace(fn func([]vars.CustomIntent) ([]vars.CustomIntent, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return m.failErr
	}
	next, err := fn(append([]vars.CustomIntent(nil), m.items...))
	if err != nil {
		return err
	}
	m.items = next
	return nil
}

func (m *memIntents) snapshot() []vars.CustomIntent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]vars.CustomIntent(nil), m.items...)
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func sampleManifest(id string, version int, extraIntent string) string {
	return fmt.Sprintf(`{
  "schema": "wirepod_plugin_bundle",
  "version": %d,
  "id": %q,
  "name": "Sample %s",
  "author": "Test",
  "versionName": "%d.0.0",
  "description": "test bundle",
  "icon": "star",
  "kind": "intent_pack",
  "intents": [
    {
      "name": "sample_hello",
      "description": "say hi",
      "utterances": ["ahoy test"],
      "intent": "intent_greeting_hello"%s
    }
  ]
}`, version, id, id, version, extraIntent)
}

func newTestService(t *testing.T, allowHTTP bool) (*Service, *memIntents, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	mi := &memIntents{}
	svc := NewService(st, mi)
	svc.allowHTTP = allowHTTP
	svc.stock = realStock(t)
	return svc, mi, dir
}

func TestIsSafeID(t *testing.T) {
	good := []string{"greetings-pack", "desk_play.v1", "A0"}
	for _, id := range good {
		if !IsSafeID(id) {
			t.Errorf("expected safe id %q", id)
		}
	}
	bad := []string{"", "../evil", "a/b", "a\\b", "a..b", ".hidden", "has space", "bad\x00id", strings.Repeat("x", 129)}
	for _, id := range bad {
		if IsSafeID(id) {
			t.Errorf("expected unsafe id %q", id)
		}
	}
}

func TestIsHTTPSURL(t *testing.T) {
	if !IsHTTPSURL("https://example.com/catalog.json") {
		t.Fatal("expected valid https url")
	}
	bad := []string{
		"",
		"http://example.com/catalog.json",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://user:pass@example.com/a",
		"https://example.com/bad path",
		"https:///nohost",
	}
	for _, u := range bad {
		if IsHTTPSURL(u) {
			t.Errorf("expected invalid https url %q", u)
		}
	}
}

func TestParseCatalogSafety(t *testing.T) {
	validSHA := strings.Repeat("a", 64)
	raw := []byte(fmt.Sprintf(`{
  "schema": "wirepod_plugin_catalog",
  "version": 1,
  "plugins": [
    {"id": "good-one", "version": 1, "bundleUrl": "https://example.com/good.wpplugin", "bundleSha256": %q, "icon": "bad icon!"},
    {"id": "../escape", "version": 1, "bundleUrl": "https://example.com/bad.wpplugin"},
    {"id": "http-bad", "version": 1, "bundleUrl": "http://example.com/bad.wpplugin"},
    {"id": "sha-bad", "version": 1, "bundleUrl": "https://example.com/bad.wpplugin", "bundleSha256": "nothex"},
    {"id": "ver-bad", "version": 0, "bundleUrl": "https://example.com/bad.wpplugin"},
    {"id": "kind-bad", "version": 1, "bundleUrl": "https://example.com/bad.wpplugin", "kind": "binary"}
  ]
}`, validSHA))
	cat, err := ParseCatalog(raw)
	if err != nil {
		t.Fatalf("ParseCatalog: %v", err)
	}
	if len(cat.Plugins) != 1 || cat.Plugins[0].ID != "good-one" {
		t.Fatalf("expected only good-one, got %+v", cat.Plugins)
	}
	if cat.Plugins[0].Icon != "puzzle-piece" {
		t.Fatalf("expected invalid icon fallback to puzzle-piece, got %q", cat.Plugins[0].Icon)
	}

	if _, err := ParseCatalog([]byte(`{"schema":"wrong","version":1,"plugins":[]}`)); err == nil {
		t.Fatal("expected schema mismatch error")
	}
	if _, err := ParseCatalog([]byte(`{"schema":"wirepod_plugin_catalog","version":2,"plugins":[]}`)); err == nil {
		t.Fatal("expected unsupported version error")
	}
	if _, err := ParseCatalog([]byte(`{"schema":"wirepod_plugin_catalog","plugins":[]}`)); err == nil {
		t.Fatal("expected missing version error")
	}
	dup := []byte(`{"schema":"wirepod_plugin_catalog","version":1,"plugins":[
		{"id":"dup","version":1,"bundleUrl":"https://example.com/1.wpplugin"},
		{"id":"dup","version":2,"bundleUrl":"https://example.com/2.wpplugin"}
	]}`)
	if _, err := ParseCatalog(dup); err == nil {
		t.Fatal("expected duplicate ID error")
	}
}

func TestUpdatesFor(t *testing.T) {
	cat := &PluginCatalog{
		Schema:  CatalogSchema,
		Version: 1,
		Plugins: []CatalogEntry{
			{ID: "older", Version: 1},
			{ID: "equal", Version: 2},
			{ID: "newer", Version: 3},
			{ID: "fresh", Version: 5},
		},
	}
	inst := map[string]InstalledPlugin{
		"older": {ID: "older", Version: 2},
		"equal": {ID: "equal", Version: 2},
		"newer": {ID: "newer", Version: 2},
	}
	updates := UpdatesFor(cat, inst)
	if len(updates) != 1 || updates[0].Entry.ID != "newer" || updates[0].InstalledVersion != 2 {
		t.Fatalf("unexpected updates: %+v", updates)
	}
	if got := UpdatesFor(nil, inst); len(got) != 0 {
		t.Fatalf("expected empty updates for nil catalog, got %+v", got)
	}
}

func TestParseBundleRejectsExecutableAndUnknownFields(t *testing.T) {
	badExtras := []string{
		`,"exec":"/bin/sh"`,
		`,"Exec":"/bin/sh"`,
		`,"execargs":["-c","id"]`,
		`,"luascript":"return 1"`,
		`,"shell":"sh"`,
		`,"command":"ls"`,
		`,"script":"echo"`,
		`,"unknown_field":"x"`,
	}
	for _, ex := range badExtras {
		_, err := ParseBundle([]byte(sampleManifest("evil", 1, ex)))
		if err == nil {
			t.Errorf("expected rejection for %s", ex)
		} else if !strings.Contains(ex, "unknown_field") && !strings.Contains(err.Error(), "forbidden executable field") {
			t.Errorf("expected explicit forbidden-field error for %s, got %v", ex, err)
		}
	}
	topExec := `{"schema":"wirepod_plugin_bundle","version":1,"id":"top","exec":"/bin/sh","intents":[{"name":"a","utterances":["hi"],"intent":"intent_greeting_hello"}]}`
	if _, err := ParseBundle([]byte(topExec)); err == nil || !strings.Contains(err.Error(), "forbidden executable field") {
		t.Fatalf("expected explicit top-level forbidden-field error, got %v", err)
	}
	trailing := sampleManifest("trail", 1, "") + " {}"
	if _, err := ParseBundle([]byte(trailing)); err == nil {
		t.Fatal("expected trailing JSON rejection")
	}
	badIcon := strings.Replace(sampleManifest("ico", 1, ""), `"icon": "star"`, `"icon": "star\" onclick=1"`, 1)
	if _, err := ParseBundle([]byte(badIcon)); err == nil {
		t.Fatal("expected invalid icon rejection")
	}
}

func TestExtractBundleZipGuards(t *testing.T) {
	// Missing manifest.json
	if _, err := ExtractBundle(makeZip(t, map[string]string{"other.txt": "hi"})); err == nil {
		t.Fatal("expected missing manifest error")
	}
	// Zip-slip
	if _, err := ExtractBundle(makeZip(t, map[string]string{"manifest.json": sampleManifest("ok", 1, ""), "../evil": "x"})); err == nil {
		t.Fatal("expected zip-slip rejection")
	}
	// Absolute path
	if _, err := ExtractBundle(makeZip(t, map[string]string{"manifest.json": sampleManifest("ok", 1, ""), "/etc/passwd": "x"})); err == nil {
		t.Fatal("expected absolute path rejection")
	}
	// Backslash path
	if _, err := ExtractBundle(makeZip(t, map[string]string{"manifest.json": sampleManifest("ok", 1, ""), `sub\file`: "x"})); err == nil {
		t.Fatal("expected backslash rejection")
	}
	// Symlink entry
	var sym bytes.Buffer
	zw := zip.NewWriter(&sym)
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0777)
	w, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "/etc/passwd")
	mw, _ := zw.Create("manifest.json")
	_, _ = io.WriteString(mw, sampleManifest("ok", 1, ""))
	_ = zw.Close()
	if _, err := ExtractBundle(sym.Bytes()); err == nil {
		t.Fatal("expected symlink rejection")
	}
	// Duplicate manifest.json
	var dup bytes.Buffer
	zw = zip.NewWriter(&dup)
	for i := 0; i < 2; i++ {
		fw, _ := zw.Create("manifest.json")
		_, _ = io.WriteString(fw, sampleManifest("dup", 1, ""))
	}
	_ = zw.Close()
	if _, err := ExtractBundle(dup.Bytes()); err == nil {
		t.Fatal("expected duplicate manifest.json rejection")
	}
	// Too many entries
	many := map[string]string{"manifest.json": sampleManifest("ok", 1, "")}
	for i := 0; i < MaxZipEntries; i++ {
		many[fmt.Sprintf("f%d.txt", i)] = "x"
	}
	if _, err := ExtractBundle(makeZip(t, many)); err == nil {
		t.Fatal("expected max zip entries rejection")
	}
	// Oversized manifest
	big := sampleManifest("big", 1, "") + strings.Repeat(" ", MaxManifestBytes+16)
	if _, err := ExtractBundle(makeZip(t, map[string]string{"manifest.json": big})); err == nil {
		t.Fatal("expected oversized manifest rejection")
	}
}

func TestOwnershipIsolationAndRollback(t *testing.T) {
	svc, mi, dir := newTestService(t, true)
	hand := vars.CustomIntent{
		Name:       "sample_hello",
		Utterances: []string{"ahoy test"},
		Intent:     "intent_greeting_hello",
		Exec:       "/usr/local/bin/my-custom-hook",
	}
	mi.items = []vars.CustomIntent{hand}

	z1 := makeZip(t, map[string]string{"manifest.json": sampleManifest("pack-a", 1, "")})
	if _, err := svc.ImportBundle(z1, false); err != nil {
		t.Fatalf("ImportBundle v1: %v", err)
	}
	if got := len(mi.snapshot()); got != 2 {
		t.Fatalf("expected 2 intents (hand + plugin), got %d", got)
	}
	// Disable removes only plugin-owned copy; hand-added exec intent survives verbatim
	if _, err := svc.SetEnabled("pack-a", false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	sn := mi.snapshot()
	if len(sn) != 1 || sn[0].Exec != hand.Exec {
		t.Fatalf("hand intent did not survive disable: %+v", sn)
	}
	// Update while disabled preserves disabled state
	z2 := makeZip(t, map[string]string{"manifest.json": sampleManifest("pack-a", 2, "")})
	rec, err := svc.ImportBundle(z2, false)
	if err != nil || rec.Enabled || rec.Version != 2 {
		t.Fatalf("update while disabled failed: rec=%+v err=%v", rec, err)
	}
	if len(mi.snapshot()) != 1 {
		t.Fatalf("expected disabled update to keep 1 intent, got %d", len(mi.snapshot()))
	}
	// Downgrade refused without force, allowed with force
	if _, err := svc.ImportBundle(z1, false); err == nil {
		t.Fatal("expected downgrade refusal")
	}
	if _, err := svc.ImportBundle(z1, true); err != nil {
		t.Fatalf("expected forced downgrade success: %v", err)
	}
	// Re-enable, then uninstall removes only plugin copy
	if _, err := svc.SetEnabled("pack-a", true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	if len(mi.snapshot()) != 2 {
		t.Fatalf("expected 2 intents after re-enable, got %d", len(mi.snapshot()))
	}
	if err := svc.Uninstall("pack-a"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	sn = mi.snapshot()
	if len(sn) != 1 || sn[0].Exec != hand.Exec {
		t.Fatalf("hand intent did not survive uninstall: %+v", sn)
	}
	// Rollback cleans up new bundle archive when intents backend fails
	mi.failErr = errors.New("disk full")
	if _, err := svc.ImportBundle(makeZip(t, map[string]string{"manifest.json": sampleManifest("pack-fail", 1, "")}), false); err == nil {
		t.Fatal("expected failure when intent backend fails")
	}
	if _, err := os.Stat(filepath.Join(dir, bundleDir, "pack-fail.wpplugin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failed bundle archive to be rolled back, stat err=%v", err)
	}
}

func TestCorruptStoreBackup(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, stateFile)
	if err := os.WriteFile(p, []byte("{corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if st.LoadError() == "" {
		t.Fatal("expected LoadError for corrupt state")
	}
	b, err := os.ReadFile(p + ".corrupt")
	if err != nil || string(b) != "{corrupt" {
		t.Fatalf("expected corrupt backup, got %q err=%v", string(b), err)
	}
}

func TestCatalogBundlesAndHTTPAPI(t *testing.T) {
	var ts *httptest.Server
	bundles := make(map[string][]byte)
	var localEntries []CatalogEntry
	for _, id := range []string{"greetings-pack", "desk-play-pack", "quiet-controls-pack"} {
		manifest := strings.Replace(sampleManifest(id, 1, ""), "ahoy test", "ahoy "+id, 1)
		data := makeZip(t, map[string]string{"manifest.json": manifest})
		bundles["/bundles/"+id+".wpplugin"] = data
		localEntries = append(localEntries, CatalogEntry{ID: id, Version: 1, BundleSHA256: ComputeSHA256(data)})
	}
	// Extra tampered bundle & spoofed ID bundle for catalog safety E2E
	badSHA := ComputeSHA256(bytes.Repeat([]byte("z"), 10))
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/catalog.json" {
			entries := make([]CatalogEntry, len(localEntries))
			copy(entries, localEntries)
			for i := range entries {
				entries[i].BundleURL = ts.URL + "/bundles/" + entries[i].ID + ".wpplugin"
			}
			entries = append(entries,
				CatalogEntry{ID: "tampered", Version: 1, BundleURL: ts.URL + "/bundles/greetings-pack.wpplugin", BundleSHA256: badSHA},
				CatalogEntry{ID: "spoofed", Version: 1, BundleURL: ts.URL + "/bundles/greetings-pack.wpplugin"},
			)
			_ = json.NewEncoder(w).Encode(PluginCatalog{Schema: CatalogSchema, Version: 1, Plugins: entries})
			return
		}
		if blob, ok := bundles[r.URL.Path]; ok {
			_, _ = w.Write(blob)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	svc, mi, _ := newTestService(t, true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub, ok := strings.CutPrefix(r.URL.Path, "/api/plugins/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		svc.ServeAPI(w, r, sub)
	}))
	defer api.Close()

	// Wrong method -> 405
	resp, err := http.Post(api.URL+"/api/plugins/list", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", resp.StatusCode)
	}
	// Missing Content-Type JSON -> 415
	resp, err = http.Post(api.URL+"/api/plugins/settings", "text/plain", strings.NewReader(`{"catalogUrl":""}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", resp.StatusCode)
	}
	// Settings + Refresh
	postJSON := func(sub, body string) *http.Response {
		t.Helper()
		r, err := http.Post(api.URL+"/api/plugins/"+sub, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST %s: %v", sub, err)
		}
		return r
	}
	resp = postJSON("settings", fmt.Sprintf(`{"catalogUrl":%q}`, ts.URL+"/catalog.json"))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings status %d", resp.StatusCode)
	}
	resp = postJSON("refresh", `{}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh status %d", resp.StatusCode)
	}
	// Tampered SHA rejected cleanly, zero intents installed
	resp = postJSON("install", `{"id":"tampered"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || len(mi.snapshot()) != 0 {
		t.Fatalf("expected tampered install rejection, status=%d intents=%d", resp.StatusCode, len(mi.snapshot()))
	}
	// Spoofed catalog ID vs bundle ID rejected
	resp = postJSON("install", `{"id":"spoofed"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || len(mi.snapshot()) != 0 {
		t.Fatalf("expected spoofed id rejection, status=%d intents=%d", resp.StatusCode, len(mi.snapshot()))
	}
	// Install all 3 starter bundles via catalog API
	for _, e := range localEntries {
		resp = postJSON("install", fmt.Sprintf(`{"id":%q}`, e.ID))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("install %s status %d", e.ID, resp.StatusCode)
		}
	}
	if got := len(mi.snapshot()); got != 3 {
		t.Fatalf("expected one intent per catalog pack, got %d", got)
	}
	// Multipart import of updated greetings-pack v2
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("bundle", "greetings-pack-2.wpplugin")
	_, _ = fw.Write(makeZip(t, map[string]string{"manifest.json": sampleManifest("greetings-pack", 2, "")}))
	_ = mw.Close()
	reqNoHdr, _ := http.NewRequest(http.MethodPost, api.URL+"/api/plugins/import", bytes.NewReader(body.Bytes()))
	reqNoHdr.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err = http.DefaultClient.Do(reqNoHdr)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without X-Wirepod-Request, got %d", resp.StatusCode)
	}
	reqBadCT, _ := http.NewRequest(http.MethodPost, api.URL+"/api/plugins/import", strings.NewReader("nope"))
	reqBadCT.Header.Set("Content-Type", "text/plain")
	reqBadCT.Header.Set("X-Wirepod-Request", "1")
	resp, err = http.DefaultClient.Do(reqBadCT)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain import, got %d", resp.StatusCode)
	}
	reqCS, _ := http.NewRequest(http.MethodPost, api.URL+"/api/plugins/import", bytes.NewReader(body.Bytes()))
	reqCS.Header.Set("Content-Type", mw.FormDataContentType())
	reqCS.Header.Set("X-Wirepod-Request", "1")
	reqCS.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err = http.DefaultClient.Do(reqCS)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site import, got %d", resp.StatusCode)
	}
	reqMP, _ := http.NewRequest(http.MethodPost, api.URL+"/api/plugins/import", &body)
	reqMP.Header.Set("Content-Type", mw.FormDataContentType())
	reqMP.Header.Set("X-Wirepod-Request", "1")
	resp, err = http.DefaultClient.Do(reqMP)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("multipart import status %d", resp.StatusCode)
	}
	// Raw zip import with oversized body -> 413
	bigBody := bytes.Repeat([]byte("A"), MaxBundleBytes+10)
	reqBig, _ := http.NewRequest(http.MethodPost, api.URL+"/api/plugins/import", bytes.NewReader(bigBody))
	reqBig.Header.Set("Content-Type", "application/zip")
	reqBig.Header.Set("X-Wirepod-Request", "1")
	resp, err = http.DefaultClient.Do(reqBig)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized import, got %d", resp.StatusCode)
	}
	// Uninstall one via API
	resp = postJSON("uninstall", `{"id":"desk-play-pack"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("uninstall status %d", resp.StatusCode)
	}
	resp = postJSON("toggle", `{"id":"quiet-controls-pack"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for toggle missing enabled, got %d", resp.StatusCode)
	}
	// Toggle one off via API
	resp = postJSON("toggle", `{"id":"quiet-controls-pack","enabled":false}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("toggle status %d", resp.StatusCode)
	}
	// Only greetings-pack v2 (1 intent) remains active
	if got := len(mi.snapshot()); got != 1 {
		t.Fatalf("expected 1 active intent remaining, got %d: %+v", got, mi.snapshot())
	}
	// List confirms remaining installed = 2 (greetings-pack enabled, quiet-controls-pack disabled)
	lresp, err := http.Get(api.URL + "/api/plugins/list")
	if err != nil {
		t.Fatal(err)
	}
	defer lresp.Body.Close()
	var view StoreView
	if err := json.NewDecoder(lresp.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	if len(view.Installed) != 2 {
		t.Fatalf("expected 2 installed plugins, got %d", len(view.Installed))
	}
}

func TestDisabledPluginDoesNotDeleteIdenticalHandIntent(t *testing.T) {
	svc, mi, _ := newTestService(t, true)
	hand := vars.CustomIntent{
		Name:        "sample_hello",
		Description: "say hi",
		Utterances:  []string{"ahoy test"},
		Intent:      "intent_greeting_hello",
	}
	mi.items = []vars.CustomIntent{hand}
	z1 := makeZip(t, map[string]string{"manifest.json": sampleManifest("pack-dup", 1, "")})
	z2 := makeZip(t, map[string]string{"manifest.json": sampleManifest("pack-dup", 2, "")})
	if _, err := svc.ImportBundle(z1, false); err != nil {
		t.Fatal(err)
	}
	if len(mi.snapshot()) != 2 {
		t.Fatalf("expected 2 copies after install, got %d", len(mi.snapshot()))
	}
	if _, err := svc.SetEnabled("pack-dup", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportBundle(z2, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.Uninstall("pack-dup"); err != nil {
		t.Fatal(err)
	}
	if got := len(mi.snapshot()); got != 1 {
		t.Fatalf("M2 regression: hand-added identical intent deleted (remaining=%d)", got)
	}
}

func TestForbiddenKeysUpperCaseAndParams(t *testing.T) {
	upper := `{"schema":"wirepod_plugin_bundle","version":1,"id":"u","INTENTS":[{"name":"a","utterances":["hi"],"intent":"intent_greeting_hello","exec":"id"}]}`
	if _, err := ParseBundle([]byte(upper)); err == nil || !strings.Contains(err.Error(), "forbidden executable field") {
		t.Fatalf("expected forbidden-field error for INTENTS casing, got %v", err)
	}
	inParams := `{"schema":"wirepod_plugin_bundle","version":1,"id":"p","intents":[{"name":"a","utterances":["hi"],"intent":"intent_greeting_hello","params":{"exec":"id"}}]}`
	if _, err := ParseBundle([]byte(inParams)); err == nil || !strings.Contains(err.Error(), "forbidden executable field") {
		t.Fatalf("expected forbidden-field error for params.exec, got %v", err)
	}
}
