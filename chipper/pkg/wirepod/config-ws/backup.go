package webserver

// Backup and restore on the Settings page: everything wire-pod keeps about itself and its robots in one zip
// (settings and keys, robots, robot settings, alarms and tones, reminders, custom voice commands, quiet mode,
// Home Assistant settings, battery history, wire-pod's certificate). Faces live on the robots, not here.
//
// GET  /api/backup   the zip
// POST /api/restore  the zip as the body (Content-Type application/zip, so a cross-site form can't send it).
// Every file is checked before anything is written. Then wire-pod restarts itself; inside the Windows, Mac and
// Android apps it can't, so the page asks to close and reopen the app.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	backupManifest  = "wire-pod-backup.json"
	backupFormat    = 1
	backupMaxBytes  = 64 << 20 // the whole upload
	backupMaxFile   = 16 << 20
	backupMaxCount  = 2000
	backupStartWait = time.Second
)

type backupItem struct {
	name string // path in the zip
	path string // path on disk
	dir  bool   // a folder: every plain file in it
}

// backupItems: what goes in a backup, in the zip and on this machine
func backupItems() []backupItem {
	dataDir, _ := filepath.Abs(filepath.Dir(vars.CustomIntentsPath)) // where the alarms live (see initwirepod)
	j := func(n string) string { return filepath.Join(vars.JdocsDir, n) }
	return []backupItem{
		{name: "apiConfig.json", path: vars.ApiConfigPath},
		{name: "customIntents.json", path: vars.CustomIntentsPath},
		{name: "botConfig.json", path: vars.BotConfigsPath},
		{name: "ha-settings.json", path: "./ha-settings.json"},
		{name: "wally-settings.json", path: "./wally-settings.json"},
		{name: "alarms.json", path: filepath.Join(dataDir, "alarms.json")},
		{name: "jdocs/jdocs.json", path: vars.JdocsPath},
		{name: "jdocs/botSdkInfo.json", path: vars.BotInfoPath},
		{name: "jdocs/quietMode.json", path: j("quietMode.json")},
		{name: "jdocs/reminders.json", path: j("reminders.json")},
		{name: "jdocs/alarmVolume.json", path: j("alarmVolume.json")},
		{name: "jdocs/batteryHistory.json", path: j("batteryHistory.json")},
		{name: "certs/cert.crt", path: vars.CertPath},
		{name: "certs/cert.key", path: vars.KeyPath},
		{name: "certs/server_config.json", path: vars.ServerConfigPath},
		{name: "alarm-tones/", path: filepath.Join(dataDir, "alarm-tones"), dir: true},
		{name: "session-certs/", path: vars.SessionCertPath, dir: true},
	}
}

var backupFileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func handleBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	var buf bytes.Buffer
	if err := writeBackup(&buf, time.Now()); err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="wire-pod-backup-%s.zip"`, time.Now().Format("2006-01-02")))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(buf.Bytes())
}

func writeBackup(out io.Writer, now time.Time) error {
	zw := zip.NewWriter(out)
	add := func(name string, data []byte) error {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	man, _ := json.Marshal(map[string]any{"format": backupFormat, "created": now.UTC().Format(time.RFC3339), "version": vars.CommitSHA})
	if err := add(backupManifest, man); err != nil {
		return err
	}
	for _, it := range backupItems() {
		if it.dir {
			entries, err := os.ReadDir(it.path)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.Type().IsRegular() || !backupFileNameRe.MatchString(e.Name()) {
					continue
				}
				data, err := os.ReadFile(filepath.Join(it.path, e.Name()))
				if err != nil || len(data) > backupMaxFile {
					continue
				}
				if err := add(it.name+e.Name(), data); err != nil {
					return err
				}
			}
			continue
		}
		data, err := os.ReadFile(it.path)
		if err != nil || len(data) > backupMaxFile {
			continue // not every wire-pod has every file
		}
		if err := add(it.name, data); err != nil {
			return err
		}
	}
	return zw.Close()
}

type restoreFile struct {
	path string
	data []byte
}

// readBackup checks a backup zip and returns where each file goes. Nothing is written here.
func readBackup(data []byte) ([]restoreFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("that isn't a wire-pod backup (not a zip file)")
	}
	if len(zr.File) > backupMaxCount {
		return nil, fmt.Errorf("too many files in the backup")
	}
	files := map[string]string{}
	dirs := map[string]string{}
	for _, it := range backupItems() {
		if it.dir {
			dirs[it.name] = it.path
		} else {
			files[it.name] = it.path
		}
	}
	var out []restoreFile
	sawManifest := false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > backupMaxFile {
			return nil, fmt.Errorf("%s is too big", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("can't read %s", f.Name)
		}
		content, err := io.ReadAll(io.LimitReader(rc, backupMaxFile+1))
		rc.Close()
		if err != nil || len(content) > backupMaxFile {
			return nil, fmt.Errorf("can't read %s", f.Name)
		}
		if f.Name == backupManifest {
			var m struct {
				Format int `json:"format"`
			}
			if json.Unmarshal(content, &m) != nil || m.Format != backupFormat {
				return nil, fmt.Errorf("this backup is from a wire-pod this version can't read")
			}
			sawManifest = true
			continue
		}
		target := ""
		if p, ok := files[f.Name]; ok {
			target = p
		} else if i := strings.LastIndex(f.Name, "/"); i > 0 {
			if d, ok := dirs[f.Name[:i+1]]; ok && backupFileNameRe.MatchString(f.Name[i+1:]) {
				target = filepath.Join(d, f.Name[i+1:])
			}
		}
		if target == "" {
			return nil, fmt.Errorf("unexpected file in the backup: %s", f.Name)
		}
		if strings.HasSuffix(f.Name, ".json") && !json.Valid(content) {
			return nil, fmt.Errorf("%s is damaged", f.Name)
		}
		out = append(out, restoreFile{path: target, data: content})
	}
	if !sawManifest {
		return nil, fmt.Errorf("that isn't a wire-pod backup")
	}
	return out, nil
}

func writeRestore(files []restoreFile) error {
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
			return err
		}
		tmp := f.path + ".restore-tmp"
		if err := os.WriteFile(tmp, f.data, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, f.path); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

func handleRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/zip" {
		http.Error(w, "content-type must be application/zip", http.StatusUnsupportedMediaType)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, backupMaxBytes+1))
	if err != nil || len(data) > backupMaxBytes {
		http.Error(w, "error: the file is too big", http.StatusRequestEntityTooLarge)
		return
	}
	files, err := readBackup(data)
	if err != nil {
		http.Error(w, "error: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := writeRestore(files); err != nil {
		http.Error(w, "error: couldn't write the files: "+err.Error(), http.StatusInternalServerError)
		return
	}
	logger.Println(fmt.Sprintf("Restored a backup (%d files)", len(files)))
	restart := "self"
	if vars.Packaged {
		restart = "app" // the Windows, Mac and Android apps: the page asks to reopen the app
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "files": len(files), "restart": restart})
	if restart == "self" {
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		go func() {
			time.Sleep(backupStartWait)
			if err := restartSelf(); err != nil {
				logger.Println("Restore: couldn't restart wire-pod: " + err.Error())
			}
		}()
	}
}
