package pluginstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

const maxAPIJSONBytes = 64 * 1024

var (
	defaultMu  sync.RWMutex
	defaultSvc *Service
	// Logf receives optional operational log lines.
	Logf = func(string, ...any) {}
)

// SetDefault registers the process-wide Service singleton (mirrors alarms.SetDefault).
func SetDefault(s *Service) {
	defaultMu.Lock()
	defaultSvc = s
	defaultMu.Unlock()
}

// Default returns the registered Service singleton, or nil if not started.
func Default() *Service {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultSvc
}

// IntentBackend abstracts atomic updates to wire-pod's custom intents table.
type IntentBackend interface {
	Replace(fn func(cur []vars.CustomIntent) ([]vars.CustomIntent, error)) error
}

// VarsIntentBackend binds IntentBackend to pkg/vars customIntents.json.
type VarsIntentBackend struct{}

// Replace delegates directly to vars.ReplaceCustomIntents.
func (VarsIntentBackend) Replace(fn func(cur []vars.CustomIntent) ([]vars.CustomIntent, error)) error {
	return vars.ReplaceCustomIntents(fn)
}

// UpdateInfo pairs a newer catalog entry with the currently installed version.
type UpdateInfo struct {
	Entry            CatalogEntry `json:"entry"`
	InstalledVersion int          `json:"installedVersion"`
}

// StoreView is returned by GET /api/plugins/list.
type StoreView struct {
	CatalogURL        string            `json:"catalogUrl"`
	DefaultCatalogURL string            `json:"defaultCatalogUrl"`
	CachedAt          string            `json:"cachedAt"`
	LastError         string            `json:"lastError,omitempty"`
	Installed         []InstalledPlugin `json:"installed"`
	Available         []CatalogEntry    `json:"available"`
	Updates           []UpdateInfo      `json:"updates"`
}

// Service coordinates catalog sync, bundle install/update/toggle/uninstall, and HTTP API.
type Service struct {
	mu         sync.Mutex
	store      *Store
	intents    IntentBackend
	stock      func() ([]vars.JsonIntent, error)
	allowHTTP  bool
	defaultURL string
	lastErr    string
	now        func() time.Time
}

// NewService constructs a Service backed by store and intents.
func NewService(store *Store, intents IntentBackend) *Service {
	if intents == nil {
		intents = VarsIntentBackend{}
	}
	defaultURL := strings.TrimSpace(os.Getenv("WIREPOD_PLUGIN_CATALOG_URL"))
	if !IsHTTPSURL(defaultURL) {
		defaultURL = ""
	}
	return &Service{
		defaultURL: defaultURL,
		store:      store,
		intents:    intents,
		stock:      loadStock,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// UpdatesFor returns installed plugins whose catalog version exceeds the installed version.
func UpdatesFor(cat *PluginCatalog, installed map[string]InstalledPlugin) []UpdateInfo {
	if cat == nil {
		return []UpdateInfo{}
	}
	out := make([]UpdateInfo, 0)
	for _, entry := range cat.Plugins {
		inst, ok := installed[entry.ID]
		if ok && entry.Version > inst.Version {
			out = append(out, UpdateInfo{Entry: entry, InstalledVersion: inst.Version})
		}
	}
	return out
}

func (s *Service) effectiveCatalogURL() string {
	if s.store.state.CatalogURL != "" {
		return s.store.state.CatalogURL
	}
	return s.defaultURL
}

// List returns the merged installed, available, and update-available view.
func (s *Service) List() StoreView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

func (s *Service) listLocked() StoreView {
	installed := make([]InstalledPlugin, 0, len(s.store.state.Installed))
	for _, inst := range s.store.state.Installed {
		installed = append(installed, inst)
	}
	sort.Slice(installed, func(i, j int) bool { return installed[i].ID < installed[j].ID })

	available := make([]CatalogEntry, 0)
	if s.store.state.CachedCatalog != nil {
		for _, entry := range s.store.state.CachedCatalog.Plugins {
			if _, ok := s.store.state.Installed[entry.ID]; !ok {
				available = append(available, entry)
			}
		}
	}
	return StoreView{
		CatalogURL:        s.effectiveCatalogURL(),
		DefaultCatalogURL: s.defaultURL,
		CachedAt:          s.store.state.CachedAt,
		LastError:         s.lastErr,
		Installed:         installed,
		Available:         available,
		Updates:           UpdatesFor(s.store.state.CachedCatalog, s.store.state.Installed),
	}
}

// SetCatalogURL overrides or clears (empty string) the catalog URL.
func (s *Service) SetCatalogURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw != "" && !isValidURL(raw, s.allowHTTP) {
		return fmt.Errorf("catalog URL must use https (got %q)", raw)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prior := s.store.state
	oldURL := s.effectiveCatalogURL()
	s.store.state.CatalogURL = raw
	if s.effectiveCatalogURL() != oldURL {
		s.store.state.CachedCatalog = nil
		s.store.state.CachedAt = ""
	}
	if err := s.store.Save(); err != nil {
		s.store.state = prior
		return err
	}
	s.lastErr = ""
	return nil
}

// RefreshCatalog downloads, validates, and caches the configured catalog.json.
func (s *Service) RefreshCatalog() (StoreView, error) {
	s.mu.Lock()
	url := s.effectiveCatalogURL()
	allowHTTP := s.allowHTTP
	s.mu.Unlock()
	if url == "" {
		return s.List(), errors.New("set an HTTPS catalog URL or import a .wpplugin file")
	}

	raw, err := DownloadBounded(url, MaxCatalogBytes, allowHTTP)
	if err != nil {
		s.mu.Lock()
		s.lastErr = err.Error()
		s.mu.Unlock()
		return s.List(), err
	}
	cat, err := parseCatalogWithScheme(raw, allowHTTP)
	if err != nil {
		s.mu.Lock()
		s.lastErr = err.Error()
		s.mu.Unlock()
		return s.List(), err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if url != s.effectiveCatalogURL() {
		return s.listLocked(), errors.New("catalog URL changed during refresh")
	}
	prior := s.store.state
	s.store.state.CachedCatalog = cat
	s.store.state.CachedAt = s.now().Format(time.RFC3339)
	if err := s.store.Save(); err != nil {
		s.store.state = prior
		return s.listLocked(), err
	}
	s.lastErr = ""
	return s.listLocked(), nil
}

func intentSig(ci vars.CustomIntent) string {
	b, err := json.Marshal(ci)
	if err != nil {
		return ci.Name + "\x00" + ci.Intent + "\x00" + strings.Join(ci.Utterances, "\x1f")
	}
	return string(b)
}

func removeOwned(cur []vars.CustomIntent, owned []vars.CustomIntent) []vars.CustomIntent {
	if len(owned) == 0 {
		return cur
	}
	drop := make(map[string]int, len(owned))
	for _, o := range owned {
		drop[intentSig(o)]++
	}
	out := make([]vars.CustomIntent, 0, len(cur))
	for _, ci := range cur {
		sig := intentSig(ci)
		if drop[sig] > 0 {
			drop[sig]--
			continue
		}
		out = append(out, ci)
	}
	return out
}

func (s *Service) findCatalogEntryLocked(id string) (CatalogEntry, bool) {
	cat := s.store.state.CachedCatalog
	if cat == nil {
		return CatalogEntry{}, false
	}
	for _, e := range cat.Plugins {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

// InstallFromCatalog downloads, verifies, extracts, and installs a plugin by catalog ID.
func (s *Service) InstallFromCatalog(id string, requireUpdate bool) (InstalledPlugin, error) {
	if !IsSafeID(id) {
		return InstalledPlugin{}, fmt.Errorf("unsafe plugin id %q", id)
	}
	s.mu.Lock()
	entry, ok := s.findCatalogEntryLocked(id)
	prev, hadPrev := s.store.state.Installed[id]
	allowHTTP := s.allowHTTP
	s.mu.Unlock()
	if !ok {
		return InstalledPlugin{}, fmt.Errorf("plugin %q not found in cached catalog", id)
	}
	if requireUpdate {
		if !hadPrev {
			return InstalledPlugin{}, fmt.Errorf("plugin %q is not installed", id)
		}
		if entry.Version <= prev.Version {
			return InstalledPlugin{}, fmt.Errorf("plugin %q is already at v%d (catalog v%d)", id, prev.Version, entry.Version)
		}
	} else if hadPrev && entry.Version < prev.Version {
		return InstalledPlugin{}, fmt.Errorf("refusing downgrade of %q from v%d to v%d", id, prev.Version, entry.Version)
	}
	data, err := DownloadBounded(entry.BundleURL, MaxBundleBytes, allowHTTP)
	if err != nil {
		return InstalledPlugin{}, err
	}
	if err := VerifySHA256(data, entry.BundleSHA256); err != nil {
		return InstalledPlugin{}, err
	}
	bundle, err := ExtractBundle(data)
	if err != nil {
		return InstalledPlugin{}, err
	}
	if bundle.ID != entry.ID {
		return InstalledPlugin{}, fmt.Errorf("bundle id %q does not match catalog entry %q", bundle.ID, entry.ID)
	}
	if bundle.Version != entry.Version {
		return InstalledPlugin{}, fmt.Errorf("bundle version %d does not match catalog entry %d", bundle.Version, entry.Version)
	}
	return s.applyBundle(bundle, data, entry.BundleURL, false)
}

// ImportBundle installs or updates a local .wpplugin ZIP archive.
func (s *Service) ImportBundle(data []byte, force bool) (InstalledPlugin, error) {
	bundle, err := ExtractBundle(data)
	if err != nil {
		return InstalledPlugin{}, err
	}
	return s.applyBundle(bundle, data, "local-import", force)
}

func (s *Service) applyBundle(b *PluginBundle, raw []byte, sourceURL string, force bool) (InstalledPlugin, error) {
	stock, err := s.stock()
	if err != nil {
		return InstalledPlugin{}, fmt.Errorf("cannot check %q against the built-in phrases: %w", b.ID, err)
	}
	if err := stockConflict(b.Intents, stock); err != nil {
		return InstalledPlugin{}, fmt.Errorf("refusing %q: %w", b.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, hadPrev := s.store.state.Installed[b.ID]
	if hadPrev && b.Version < prev.Version && !force {
		return InstalledPlugin{}, fmt.Errorf("refusing downgrade of %q from v%d to v%d", b.ID, prev.Version, b.Version)
	}
	owned := make([]vars.CustomIntent, 0, len(b.Intents))
	for _, bi := range b.Intents {
		owned = append(owned, bi.ToCustomIntent())
	}
	enabled := true
	installedAt := s.now().Format(time.RFC3339)
	if hadPrev {
		enabled = prev.Enabled
		installedAt = prev.InstalledAt
	}
	prevBundle, readErr := s.store.ReadBundle(b.ID)
	hadPrevBundle := readErr == nil
	restoreBundle := func() {
		if hadPrevBundle {
			_ = s.store.SaveBundle(b.ID, prevBundle)
		} else {
			_ = s.store.DeleteBundle(b.ID)
		}
	}
	if err := s.store.SaveBundle(b.ID, raw); err != nil {
		return InstalledPlugin{}, err
	}
	err = s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
		next := cur
		if hadPrev && prev.Enabled {
			next = removeOwned(next, prev.OwnedIntents)
		}
		if enabled {
			next = append(next, owned...)
		}
		return next, nil
	})
	if err != nil {
		restoreBundle()
		return InstalledPlugin{}, err
	}
	rec := InstalledPlugin{
		ID:           b.ID,
		Name:         b.Name,
		Author:       b.Author,
		Version:      b.Version,
		VersionName:  b.VersionName,
		Description:  b.Description,
		Icon:         b.Icon,
		Kind:         b.Kind,
		Enabled:      enabled,
		BundleSHA256: ComputeSHA256(raw),
		SourceURL:    sourceURL,
		InstalledAt:  installedAt,
		UpdatedAt:    s.now().Format(time.RFC3339),
		OwnedIntents: owned,
	}
	s.store.state.Installed[b.ID] = rec
	if err := s.store.Save(); err != nil {
		if hadPrev {
			s.store.state.Installed[b.ID] = prev
		} else {
			delete(s.store.state.Installed, b.ID)
		}
		if rbErr := s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
			next := cur
			if enabled {
				next = removeOwned(next, owned)
			}
			if hadPrev && prev.Enabled {
				next = append(next, prev.OwnedIntents...)
			}
			return next, nil
		}); rbErr != nil {
			Logf("ROLLBACK FAILED for %s: %v; customIntents.json may hold orphaned plugin intents", b.ID, rbErr)
		}
		restoreBundle()
		return InstalledPlugin{}, err
	}
	Logf("installed %s v%d (%d intents, enabled=%v)", rec.ID, rec.Version, len(owned), enabled)
	return rec, nil
}

// SetEnabled enables or disables an installed plugin without deleting its metadata or bundle.
func (s *Service) SetEnabled(id string, enabled bool) (InstalledPlugin, error) {
	if !IsSafeID(id) {
		return InstalledPlugin{}, fmt.Errorf("unsafe plugin id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.store.state.Installed[id]
	if !ok {
		return InstalledPlugin{}, fmt.Errorf("plugin %q is not installed", id)
	}
	if rec.Enabled == enabled {
		return rec, nil
	}
	prevRec := rec
	err := s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
		if enabled {
			return append(cur, rec.OwnedIntents...), nil
		}
		return removeOwned(cur, rec.OwnedIntents), nil
	})
	if err != nil {
		return InstalledPlugin{}, err
	}
	rec.Enabled = enabled
	rec.UpdatedAt = s.now().Format(time.RFC3339)
	s.store.state.Installed[id] = rec
	if err := s.store.Save(); err != nil {
		s.store.state.Installed[id] = prevRec
		if rbErr := s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
			if enabled {
				return removeOwned(cur, prevRec.OwnedIntents), nil
			}
			return append(cur, prevRec.OwnedIntents...), nil
		}); rbErr != nil {
			Logf("ROLLBACK FAILED for %s toggle: %v", id, rbErr)
		}
		return InstalledPlugin{}, err
	}
	return rec, nil
}

// Uninstall removes only the intents owned by id plus its stored archive and record.
func (s *Service) Uninstall(id string) error {
	if !IsSafeID(id) {
		return fmt.Errorf("unsafe plugin id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.store.state.Installed[id]
	if !ok {
		return fmt.Errorf("plugin %q is not installed", id)
	}
	if rec.Enabled {
		if err := s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
			return removeOwned(cur, rec.OwnedIntents), nil
		}); err != nil {
			return err
		}
	}
	delete(s.store.state.Installed, id)
	if err := s.store.Save(); err != nil {
		s.store.state.Installed[id] = rec
		if rec.Enabled {
			if rbErr := s.intents.Replace(func(cur []vars.CustomIntent) ([]vars.CustomIntent, error) {
				return append(cur, rec.OwnedIntents...), nil
			}); rbErr != nil {
				Logf("ROLLBACK FAILED for %s uninstall: %v", id, rbErr)
			}
		}
		return err
	}
	if err := s.store.DeleteBundle(id); err != nil {
		Logf("warning: failed removing archive for %s: %v", id, err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIJSONBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "unexpected trailing data in JSON body")
		return false
	}
	return true
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	return true
}

// ServeAPI handles /api/plugins/* routes.
func (s *Service) ServeAPI(w http.ResponseWriter, r *http.Request, sub string) {
	switch sub {
	case "list":
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, s.List())
	case "refresh":
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		if !webguard.RequireJSON(w, r) {
			return
		}
		view, err := s.RefreshCatalog()
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, view)
	case "settings":
		s.handleSettings(w, r)
	case "install":
		s.handleInstall(w, r, false)
	case "update":
		s.handleInstall(w, r, true)
	case "toggle":
		s.handleToggle(w, r)
	case "uninstall":
		s.handleUninstall(w, r)
	case "import":
		s.handleImport(w, r)
	default:
		writeErr(w, http.StatusNotFound, "unknown plugin store endpoint")
	}
}

func (s *Service) handleSettings(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		CatalogURL string `json:"catalogUrl"`
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.SetCatalogURL(req.CatalogURL); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.List())
}

func (s *Service) handleInstall(w http.ResponseWriter, r *http.Request, requireUpdate bool) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	rec, err := s.InstallFromCatalog(req.ID, requireUpdate)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": rec, "store": s.List()})
}

func (s *Service) handleToggle(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID      string `json:"id"`
		Enabled *bool  `json:"enabled"`
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Enabled == nil {
		writeErr(w, http.StatusBadRequest, "missing boolean field 'enabled'")
		return
	}
	rec, err := s.SetEnabled(req.ID, *req.Enabled)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": rec, "store": s.List()})
}

func (s *Service) handleUninstall(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.Uninstall(req.ID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": req.ID, "store": s.List()})
}

func (s *Service) handleImport(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	// multipart/form-data is CORS-safelisted; require a custom header to force preflight.
	if r.Header.Get("X-Wirepod-Request") != "1" {
		writeErr(w, http.StatusForbidden, "missing X-Wirepod-Request header")
		return
	}
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		writeErr(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxBundleBytes+64*1024)
	var data []byte
	var err error
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt == "multipart/form-data" {
		if err = r.ParseMultipartForm(MaxBundleBytes); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid multipart upload: "+err.Error())
			return
		}
		defer r.MultipartForm.RemoveAll()
		f, _, ferr := r.FormFile("bundle")
		if ferr != nil {
			writeErr(w, http.StatusBadRequest, "missing multipart field 'bundle'")
			return
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, MaxBundleBytes+1))
	} else if mt == "application/zip" || mt == "application/octet-stream" {
		data, err = io.ReadAll(io.LimitReader(r.Body, MaxBundleBytes+1))
	} else {
		writeErr(w, http.StatusUnsupportedMediaType, "use multipart/form-data or application/zip")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if int64(len(data)) > MaxBundleBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("bundle exceeds %d bytes", MaxBundleBytes))
		return
	}
	force := r.URL.Query().Get("force") == "1"
	rec, err := s.ImportBundle(data, force)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": rec, "store": s.List()})
}
