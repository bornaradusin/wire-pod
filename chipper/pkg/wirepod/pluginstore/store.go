package pluginstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	StateSchema  = "wirepod_plugin_store_state"
	StateVersion = 1
	stateFile    = "plugin-store.json"
	bundleDir    = "plugin-store-installed"
)

// ErrStoreReadOnly is returned by mutating methods when an existing plugin-store.json
// was deliberately left untouched (unsupported schema/version, or backup failed).
var ErrStoreReadOnly = errors.New("plugin store is read-only: existing plugin-store.json left untouched")

// InstalledPlugin records one installed plugin and the exact intents it owns.
type InstalledPlugin struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Author       string              `json:"author"`
	Version      int                 `json:"version"`
	VersionName  string              `json:"versionName"`
	Description  string              `json:"description"`
	Icon         string              `json:"icon"`
	Kind         string              `json:"kind"`
	Enabled      bool                `json:"enabled"`
	BundleSHA256 string              `json:"bundleSha256"`
	SourceURL    string              `json:"sourceUrl,omitempty"`
	InstalledAt  string              `json:"installedAt"`
	UpdatedAt    string              `json:"updatedAt"`
	OwnedIntents []vars.CustomIntent `json:"ownedIntents"`
}

// StoreState is persisted atomically at <dir>/plugin-store.json.
type StoreState struct {
	Schema        string                     `json:"schema"`
	Version       int                        `json:"version"`
	CatalogURL    string                     `json:"catalogUrl,omitempty"`
	CachedAt      string                     `json:"cachedAt,omitempty"`
	CachedCatalog *PluginCatalog             `json:"cachedCatalog,omitempty"`
	Installed     map[string]InstalledPlugin `json:"installed"`
}

// Store manages atomic persistence for installed plugin state and archived .wpplugin files.
type Store struct {
	dir       string
	statePath string
	bundles   string
	state     StoreState
	loadErr   string
	readOnly  bool
}

func defaultState() StoreState {
	return StoreState{
		Schema:    StateSchema,
		Version:   StateVersion,
		Installed: make(map[string]InstalledPlugin),
	}
}

// OpenStore loads or initializes plugin-store.json inside dir.
func OpenStore(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("pluginstore directory cannot be empty")
	}
	bundles := filepath.Join(dir, bundleDir)
	if err := os.MkdirAll(bundles, 0700); err != nil {
		return nil, fmt.Errorf("create bundle dir: %w", err)
	}
	s := &Store{
		dir:       dir,
		statePath: filepath.Join(dir, stateFile),
		bundles:   bundles,
		state:     defaultState(),
	}
	raw, err := os.ReadFile(s.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", s.statePath, err)
	}
	var hdr struct {
		Schema  string `json:"schema"`
		Version int    `json:"version"`
	}
	if err := json.Unmarshal(raw, &hdr); err == nil && (hdr.Schema != StateSchema || hdr.Version != StateVersion) {
		s.readOnly = true
		s.loadErr = fmt.Sprintf("unsupported %s (schema %q version %d, want %q version %d): left untouched, store is read-only",
			stateFile, hdr.Schema, hdr.Version, StateSchema, StateVersion)
		return s, nil
	}
	var loaded StoreState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		backup, bErr := s.backupCorrupt(raw)
		if bErr != nil {
			s.readOnly = true
			s.loadErr = fmt.Sprintf("unreadable %s: %v (backup failed: %v): left untouched, store is read-only", stateFile, err, bErr)
			return s, nil
		}
		s.loadErr = fmt.Sprintf("unreadable %s: %v (kept aside as %s)", stateFile, err, backup)
		return s, nil
	}
	if loaded.Installed == nil {
		loaded.Installed = make(map[string]InstalledPlugin)
	}
	s.state = loaded
	return s, nil
}

// backupCorrupt copies raw aside as plugin-store.json.corrupt, or .corrupt.<unixnano>
// when taken, so earlier evidence is never overwritten. Identical bytes are not duplicated.
func (s *Store) backupCorrupt(raw []byte) (string, error) {
	base := stateFile + ".corrupt"
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		entries = nil
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || (name != base && !strings.HasPrefix(name, base+".")) {
			continue
		}
		if prev, rErr := os.ReadFile(filepath.Join(s.dir, name)); rErr == nil && bytes.Equal(prev, raw) {
			return name, nil
		}
	}
	name := base
	if _, err := os.Lstat(filepath.Join(s.dir, base)); !errors.Is(err, os.ErrNotExist) {
		name = fmt.Sprintf("%s.%d", base, time.Now().UnixNano())
	}
	if err := vars.WriteFileAtomic(filepath.Join(s.dir, name), raw, 0600); err != nil {
		return "", err
	}
	return name, nil
}

// LoadError returns a warning if an existing plugin-store.json could not be parsed.
func (s *Store) LoadError() string { return s.loadErr }

// Save writes StoreState atomically with mode 0600.
func (s *Store) Save() error {
	if s.readOnly {
		return ErrStoreReadOnly
	}
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	return vars.WriteFileAtomic(s.statePath, raw, 0600)
}

// SaveBundle persists the raw .wpplugin bytes for a validated safe ID.
func (s *Store) SaveBundle(id string, data []byte) error {
	if !IsSafeID(id) {
		return fmt.Errorf("unsafe plugin id %q", id)
	}
	if s.readOnly {
		return ErrStoreReadOnly
	}
	return vars.WriteFileAtomic(filepath.Join(s.bundles, id+".wpplugin"), data, 0600)
}

// DeleteBundle removes the stored .wpplugin archive if present.
func (s *Store) DeleteBundle(id string) error {
	if !IsSafeID(id) {
		return fmt.Errorf("unsafe plugin id %q", id)
	}
	if s.readOnly {
		return ErrStoreReadOnly
	}
	err := os.Remove(filepath.Join(s.bundles, id+".wpplugin"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ReadBundle loads the archived .wpplugin bytes for a validated safe ID.
func (s *Store) ReadBundle(id string) ([]byte, error) {
	if !IsSafeID(id) {
		return nil, fmt.Errorf("unsafe plugin id %q", id)
	}
	return os.ReadFile(filepath.Join(s.bundles, id+".wpplugin"))
}
