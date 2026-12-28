package pluginstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	CatalogSchema           = "wirepod_plugin_catalog"
	SupportedCatalogVersion = 1
	BundleSchema            = "wirepod_plugin_bundle"
	SupportedBundleVersion  = 1

	MaxCatalogEntries     = 256
	MaxIntentsPerBundle   = 64
	MaxUtterancesPerEntry = 64
	MaxUtteranceLen       = 160
	MaxFieldLen           = 1024
)

var (
	safeIDRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	sha256HexRe = regexp.MustCompile(`^[A-Fa-f0-9]{64}$`)
	safeIconRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	safeKindMap = map[string]bool{
		"":              true,
		"intent_pack":   true,
		"command_pack":  true,
		"plugin_bundle": true,
	}
	forbiddenBundleKeys = []string{"exec", "execargs", "luascript", "shell", "command", "script"}
)

// PluginCatalog describes a versioned Wire-Pod catalog.
type PluginCatalog struct {
	Schema  string         `json:"schema"`
	Version int            `json:"version"`
	Plugins []CatalogEntry `json:"plugins"`
}

// CatalogEntry describes one downloadable .wpplugin bundle in catalog.json.
type CatalogEntry struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Author            string `json:"author"`
	Version           int    `json:"version"`
	VersionName       string `json:"versionName"`
	Description       string `json:"description"`
	Icon              string `json:"icon"`
	Kind              string `json:"kind"`
	MinWirepodVersion string `json:"minWirepodVersion"`
	BundleURL         string `json:"bundleUrl"`
	BundleSHA256      string `json:"bundleSha256,omitempty"`
}

// BundleIntentParams maps directly to vars.CustomIntent.Params.
type BundleIntentParams struct {
	ParamName  string `json:"paramname,omitempty"`
	ParamValue string `json:"paramvalue,omitempty"`
}

// BundleIntent is a strictly content-only custom intent (no exec/execargs/luascript).
type BundleIntent struct {
	Name           string             `json:"name"`
	Description    string             `json:"description,omitempty"`
	Utterances     []string           `json:"utterances"`
	Intent         string             `json:"intent"`
	Params         BundleIntentParams `json:"params,omitempty"`
	IsSystemIntent bool               `json:"issystem,omitempty"`
}

// ToCustomIntent converts a validated BundleIntent into a vars.CustomIntent with zero exec fields.
func (b BundleIntent) ToCustomIntent() vars.CustomIntent {
	var ci vars.CustomIntent
	ci.Name = b.Name
	ci.Description = b.Description
	ci.Utterances = append([]string(nil), b.Utterances...)
	ci.Intent = b.Intent
	ci.Params.ParamName = b.Params.ParamName
	ci.Params.ParamValue = b.Params.ParamValue
	ci.IsSystemIntent = b.IsSystemIntent
	return ci
}

// PluginBundle is the manifest.json stored at the root of a .wpplugin ZIP archive.
type PluginBundle struct {
	Schema      string         `json:"schema"`
	Version     int            `json:"version"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Author      string         `json:"author,omitempty"`
	VersionName string         `json:"versionName,omitempty"`
	Description string         `json:"description,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Kind        string         `json:"kind,omitempty"`
	Intents     []BundleIntent `json:"intents"`
}

// IsSafeID rejects path traversal, separators, dots, and control chars.
func IsSafeID(id string) bool {
	return !strings.Contains(id, "..") && safeIDRe.MatchString(id)
}

// IsValidSHA256 checks for a 64-character hex digest.
func IsValidSHA256(s string) bool {
	return sha256HexRe.MatchString(s)
}

// IsHTTPSURL requires an https scheme, non-empty host, no userinfo, and no whitespace.
func IsHTTPSURL(raw string) bool {
	return isValidURL(raw, false)
}

func isValidURL(raw string, allowHTTP bool) bool {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return true
	}
	return allowHTTP && scheme == "http"
}

func normalizeEntry(raw json.RawMessage, allowHTTP bool) (CatalogEntry, bool) {
	var e CatalogEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return CatalogEntry{}, false
	}
	if !IsSafeID(e.ID) || !isValidURL(e.BundleURL, allowHTTP) || e.Version < 1 {
		return CatalogEntry{}, false
	}
	if e.BundleSHA256 != "" {
		if !IsValidSHA256(e.BundleSHA256) {
			return CatalogEntry{}, false
		}
		e.BundleSHA256 = strings.ToLower(e.BundleSHA256)
	}
	if !safeKindMap[e.Kind] {
		return CatalogEntry{}, false
	}
	if e.Name == "" {
		e.Name = e.ID
	}
	if e.VersionName == "" {
		e.VersionName = fmt.Sprintf("%d", e.Version)
	}
	if e.Icon == "" || !safeIconRe.MatchString(e.Icon) {
		e.Icon = "puzzle-piece"
	}
	if e.Kind == "" {
		e.Kind = "intent_pack"
	}
	return e, true
}

// ParseCatalog parses catalog.json strictly for envelope/schema/uniqueness while skipping
// individual malformed entries.
func ParseCatalog(data []byte) (*PluginCatalog, error) {
	return parseCatalogWithScheme(data, false)
}

func parseCatalogWithScheme(data []byte, allowHTTP bool) (*PluginCatalog, error) {
	var env struct {
		Schema  string            `json:"schema"`
		Version int               `json:"version"`
		Plugins []json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("catalog is not valid JSON: %w", err)
	}
	if env.Schema != CatalogSchema {
		return nil, fmt.Errorf("unexpected catalog schema %q (want %q)", env.Schema, CatalogSchema)
	}
	if env.Version != SupportedCatalogVersion {
		return nil, fmt.Errorf("unsupported catalog schema version %d (supported %d)", env.Version, SupportedCatalogVersion)
	}
	if len(env.Plugins) > MaxCatalogEntries {
		return nil, fmt.Errorf("catalog exceeds max %d entries", MaxCatalogEntries)
	}
	seen := make(map[string]bool, len(env.Plugins))
	out := &PluginCatalog{
		Schema:  env.Schema,
		Version: env.Version,
		Plugins: make([]CatalogEntry, 0, len(env.Plugins)),
	}
	for _, raw := range env.Plugins {
		entry, ok := normalizeEntry(raw, allowHTTP)
		if !ok {
			continue
		}
		if seen[entry.ID] {
			return nil, fmt.Errorf("duplicate plugin id %q", entry.ID)
		}
		seen[entry.ID] = true
		out.Plugins = append(out.Plugins, entry)
	}
	return out, nil
}

func checkForbiddenKeys(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("bundle manifest is not a JSON object: %w", err)
	}
	var intents []map[string]json.RawMessage
	for k, rawIntents := range raw {
		if strings.EqualFold(k, "intents") {
			if err := json.Unmarshal(rawIntents, &intents); err != nil {
				return fmt.Errorf("bundle intents must be an array: %w", err)
			}
			break
		}
	}
	forbidden := make(map[string]bool, len(forbiddenBundleKeys))
	for _, fk := range forbiddenBundleKeys {
		forbidden[fk] = true
	}
	for k := range raw {
		if forbidden[strings.ToLower(k)] {
			return fmt.Errorf("manifest contains forbidden executable field %q", k)
		}
	}
	for idx, obj := range intents {
		for k, v := range obj {
			if forbidden[strings.ToLower(k)] {
				return fmt.Errorf("intent[%d] contains forbidden executable field %q", idx, k)
			}
			if strings.EqualFold(k, "params") {
				var pmap map[string]json.RawMessage
				if json.Unmarshal(v, &pmap) == nil {
					for pk := range pmap {
						if forbidden[strings.ToLower(pk)] {
							return fmt.Errorf("intent[%d].params contains forbidden executable field %q", idx, pk)
						}
					}
				}
			}
		}
	}
	return nil
}

func validateIntent(idx int, bi *BundleIntent) error {
	bi.Name = strings.TrimSpace(bi.Name)
	bi.Intent = strings.TrimSpace(bi.Intent)
	if bi.Name == "" || len(bi.Name) > 128 {
		return fmt.Errorf("intent[%d] name must be 1..128 chars", idx)
	}
	if len(bi.Description) > MaxFieldLen {
		return fmt.Errorf("intent[%d] description exceeds %d chars", idx, MaxFieldLen)
	}
	if len(bi.Params.ParamName) > MaxFieldLen || len(bi.Params.ParamValue) > MaxFieldLen {
		return fmt.Errorf("intent[%d] params exceed %d chars", idx, MaxFieldLen)
	}
	if bi.Intent == "" || len(bi.Intent) > 128 {
		return fmt.Errorf("intent[%d] intent must be 1..128 chars", idx)
	}
	if len(bi.Utterances) == 0 || len(bi.Utterances) > MaxUtterancesPerEntry {
		return fmt.Errorf("intent[%d] must have 1..%d utterances", idx, MaxUtterancesPerEntry)
	}
	if bi.IsSystemIntent {
		return fmt.Errorf("intent[%d] sets issystem, which needs an executable and cannot work in a bundle", idx)
	}
	clean := make([]string, 0, len(bi.Utterances))
	for j, u := range bi.Utterances {
		u = strings.TrimSpace(u)
		if u == "" || len(u) > MaxUtteranceLen {
			return fmt.Errorf("intent[%d].utterances[%d] must be 1..%d chars", idx, j, MaxUtteranceLen)
		}
		if err := checkUtterance(u); err != nil {
			return fmt.Errorf("intent[%d].utterances[%d]: %w", idx, j, err)
		}
		clean = append(clean, u)
	}
	bi.Utterances = clean
	return nil
}

// ParseBundle decodes and strictly validates a content-only manifest.json.
func ParseBundle(data []byte) (*PluginBundle, error) {
	if err := checkForbiddenKeys(data); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var b PluginBundle
	if err := dec.Decode(&b); err != nil {
		return nil, fmt.Errorf("invalid bundle manifest: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("bundle manifest contains trailing data")
	}
	if b.Schema != BundleSchema {
		return nil, fmt.Errorf("unexpected bundle schema %q (want %q)", b.Schema, BundleSchema)
	}
	if b.Version < 1 {
		return nil, fmt.Errorf("invalid bundle version %d", b.Version)
	}
	if !IsSafeID(b.ID) {
		return nil, fmt.Errorf("unsafe plugin id %q", b.ID)
	}
	if strings.TrimSpace(b.Name) == "" {
		b.Name = b.ID
	}
	if !safeKindMap[b.Kind] {
		return nil, fmt.Errorf("unsupported bundle kind %q", b.Kind)
	}
	if b.Kind == "" {
		b.Kind = "intent_pack"
	}
	if b.Icon == "" {
		b.Icon = "puzzle-piece"
	} else if !safeIconRe.MatchString(b.Icon) {
		return nil, fmt.Errorf("invalid bundle icon %q", b.Icon)
	}
	if len(b.Author) > MaxFieldLen || len(b.Description) > MaxFieldLen || len(b.VersionName) > 64 {
		return nil, errors.New("bundle metadata field exceeds maximum length")
	}
	if b.VersionName == "" {
		b.VersionName = fmt.Sprintf("%d", b.Version)
	}
	if len(b.Intents) == 0 || len(b.Intents) > MaxIntentsPerBundle {
		return nil, fmt.Errorf("bundle must declare 1..%d intents", MaxIntentsPerBundle)
	}
	for i := range b.Intents {
		if err := validateIntent(i, &b.Intents[i]); err != nil {
			return nil, err
		}
	}
	return &b, nil
}
