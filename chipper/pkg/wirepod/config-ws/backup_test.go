package webserver

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// backupPaths points wire-pod's files at a temp folder for the test
func backupPaths(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	old := []string{vars.ApiConfigPath, vars.CustomIntentsPath, vars.BotConfigsPath, vars.JdocsDir, vars.JdocsPath, vars.BotInfoPath, vars.CertPath, vars.KeyPath, vars.ServerConfigPath, vars.SessionCertPath}
	t.Cleanup(func() {
		vars.ApiConfigPath, vars.CustomIntentsPath, vars.BotConfigsPath, vars.JdocsDir, vars.JdocsPath, vars.BotInfoPath, vars.CertPath, vars.KeyPath, vars.ServerConfigPath, vars.SessionCertPath = old[0], old[1], old[2], old[3], old[4], old[5], old[6], old[7], old[8], old[9]
	})
	vars.ApiConfigPath = filepath.Join(d, "apiConfig.json")
	vars.CustomIntentsPath = filepath.Join(d, "customIntents.json")
	vars.BotConfigsPath = filepath.Join(d, "botConfig.json")
	vars.JdocsDir = filepath.Join(d, "jdocs")
	vars.JdocsPath = filepath.Join(d, "jdocs", "jdocs.json")
	vars.BotInfoPath = filepath.Join(d, "jdocs", "botSdkInfo.json")
	vars.CertPath = filepath.Join(d, "certs", "cert.crt")
	vars.KeyPath = filepath.Join(d, "certs", "cert.key")
	vars.ServerConfigPath = filepath.Join(d, "certs", "server_config.json")
	vars.SessionCertPath = filepath.Join(d, "session-certs")
	return d
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, c := range files {
		f, _ := zw.Create(n)
		f.Write([]byte(c))
	}
	zw.Close()
	return b.Bytes()
}

func TestBackupRoundTrip(t *testing.T) {
	d := backupPaths(t)
	os.MkdirAll(filepath.Join(d, "jdocs"), 0o700)
	os.MkdirAll(filepath.Join(d, "alarm-tones"), 0o700)
	os.WriteFile(vars.ApiConfigPath, []byte(`{"knowledge":{"key":"k"}}`), 0o600)
	os.WriteFile(vars.BotInfoPath, []byte(`{"robots":[]}`), 0o600)
	os.WriteFile(filepath.Join(d, "alarm-tones", "bell.mp3"), []byte("mp3"), 0o600)
	var b bytes.Buffer
	if err := writeBackup(&b, time.Now()); err != nil {
		t.Fatal(err)
	}
	// change things, then restore
	os.WriteFile(vars.ApiConfigPath, []byte(`{"knowledge":{"key":"other"}}`), 0o600)
	os.Remove(filepath.Join(d, "alarm-tones", "bell.mp3"))
	files, err := readBackup(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := writeRestore(files); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(vars.ApiConfigPath); string(got) != `{"knowledge":{"key":"k"}}` {
		t.Fatalf("apiConfig = %s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(d, "alarm-tones", "bell.mp3")); string(got) != "mp3" {
		t.Fatalf("tone = %q", got)
	}
}

func TestRestoreRejects(t *testing.T) {
	backupPaths(t)
	man := `{"format":1}`
	cases := map[string]map[string]string{
		"no manifest":   {"apiConfig.json": `{}`},
		"old format":    {backupManifest: `{"format":99}`},
		"unknown file":  {backupManifest: man, "evil.sh": "x"},
		"path escape":   {backupManifest: man, "alarm-tones/../../evil": "x"},
		"nested":        {backupManifest: man, "session-certs/a/b": "x"},
		"damaged json":  {backupManifest: man, "apiConfig.json": `{oops`},
		"dot file":      {backupManifest: man, "alarm-tones/.hidden": "x"},
	}
	for name, files := range cases {
		if _, err := readBackup(zipOf(t, files)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := readBackup([]byte("not a zip")); err == nil {
		t.Error("not a zip: accepted")
	}
}

func TestRestoreNeedsZipContentType(t *testing.T) {
	backupPaths(t)
	r := httptest.NewRequest(http.MethodPost, "/api/restore", strings.NewReader("x"))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	w := httptest.NewRecorder()
	apiHandler(w, r)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code = %d", w.Code)
	}
}
