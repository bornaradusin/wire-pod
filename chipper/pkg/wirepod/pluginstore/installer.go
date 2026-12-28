package pluginstore

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
)

const (
	MaxBundleBytes   = 2 * 1024 * 1024
	MaxCatalogBytes  = 1 * 1024 * 1024
	MaxManifestBytes = 512 * 1024
	MaxZipEntries    = 16
	MaxRedirects     = 3
	FetchTimeout     = 20 * time.Second
)

// ComputeSHA256 returns the lowercase hex SHA-256 digest of data.
func ComputeSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// VerifySHA256 compares actual digest against expected hex (empty expected skips check).
func VerifySHA256(data []byte, expected string) error {
	if expected == "" {
		return nil
	}
	if !IsValidSHA256(expected) {
		return fmt.Errorf("malformed expected sha256 %q", expected)
	}
	got := ComputeSHA256(data)
	want := strings.ToLower(expected)
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fmt.Errorf("sha256 mismatch: got %s want %s", got, want)
	}
	return nil
}

// errBlockedAddr is returned (wrapped) when a dial target is not publicly routable.
var errBlockedAddr = errors.New("destination address is not publicly routable")

// extraBlockedPrefixes covers special-use ranges netip does not classify as private/non-global.
var extraBlockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // RFC 6598 CGNAT / tailnet
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // RFC 2544 benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved, incl. broadcast
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64 well-known prefix
}

// isPublicAddr reports whether ip is globally routable unicast. It rejects loopback,
// RFC 1918, link-local, unspecified, multicast, IPv6 ULA (fc00::/7), CGNAT, NAT64,
// broadcast, and IPv4-mapped IPv6 forms of all of these.
func isPublicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range extraBlockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// publicOnlyControl runs after DNS resolution, immediately before connect(2), vetting
// the exact IP dialed on every hop (defeats DNS rebinding and LAN redirects).
func publicOnlyControl(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: unparseable dial address %q", errBlockedAddr, address)
	}
	if !isPublicAddr(ap.Addr()) {
		return fmt.Errorf("%w: %s", errBlockedAddr, ap.Addr())
	}
	return nil
}

func newSafeHTTPClient(allowHTTP bool) *http.Client {
	client := &http.Client{
		Timeout: FetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return fmt.Errorf("too many redirects (max %d)", MaxRedirects)
			}
			if !isValidURL(req.URL.String(), allowHTTP) {
				return fmt.Errorf("refusing redirect to unsafe URL %q", req.URL.String())
			}
			return nil
		},
	}
	if !allowHTTP {
		dialer := &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
			Control:   publicOnlyControl,
		}
		client.Transport = &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConns:        4,
		}
	}
	return client
}

// DownloadBounded fetches raw bytes with scheme, redirect, timeout, and size bounds.
func DownloadBounded(rawURL string, maxBytes int64, allowHTTP bool) ([]byte, error) {
	if !isValidURL(rawURL, allowHTTP) {
		return nil, fmt.Errorf("unsafe URL %q", rawURL)
	}
	client := newSafeHTTPClient(allowHTTP)
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func isSafeZipEntry(f *zip.File) bool {
	name := f.Name
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	if f.Mode()&os.ModeSymlink != 0 || (f.ExternalAttrs>>16)&0170000 == 0120000 {
		return false
	}
	cleaned := path.Clean(name)
	return cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../")
}

// ExtractBundle validates zip structure (no zip-slip, no symlinks, bounded entries/size)
// and parses the root manifest.json strictly as a content-only PluginBundle.
func ExtractBundle(data []byte) (*PluginBundle, error) {
	if int64(len(data)) > MaxBundleBytes {
		return nil, fmt.Errorf("bundle exceeds %d bytes", MaxBundleBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("bundle is not a valid zip: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("bundle must contain 1..%d zip entries", MaxZipEntries)
	}
	var manifestFile *zip.File
	for _, f := range zr.File {
		if !isSafeZipEntry(f) {
			return nil, fmt.Errorf("unsafe zip entry %q", f.Name)
		}
		if f.Name == "manifest.json" {
			if manifestFile != nil {
				return nil, errors.New("bundle contains duplicate manifest.json entries")
			}
			manifestFile = f
		}
	}
	if manifestFile == nil {
		return nil, errors.New("bundle missing root manifest.json")
	}
	if manifestFile.UncompressedSize64 > MaxManifestBytes {
		return nil, fmt.Errorf("manifest.json exceeds %d bytes", MaxManifestBytes)
	}
	rc, err := manifestFile.Open()
	if err != nil {
		return nil, fmt.Errorf("open manifest.json: %w", err)
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, MaxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}
	if int64(len(raw)) > MaxManifestBytes {
		return nil, fmt.Errorf("manifest.json exceeds %d bytes", MaxManifestBytes)
	}
	return ParseBundle(raw)
}
