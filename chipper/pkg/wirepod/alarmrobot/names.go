package alarmrobot

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
	"gopkg.in/ini.v1"
)

const nameLookupMaxAge = 30 * time.Second

func (p *Provider) discoveredName(serial string) string {
	esn, err := alarms.NormalizeESN(serial)
	if err != nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.names == nil || time.Since(p.namesAt) >= nameLookupMaxAge {
		p.names = discoverRobotNames(vars.SessionCertPath, vars.SDKIniPath)
		p.namesAt = time.Now()
	}
	return p.names[esn]
}

func readNameFile(path string, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return nil
	}
	return data
}

// The dashboard enrollment overrides these fallbacks. Certificate subjects
// take precedence over the locally configured SDK profile names.
func discoverRobotNames(certDir, sdkDir string) map[string]string {
	names := make(map[string]string)
	if sdkDir != "" {
		data := readNameFile(filepath.Join(sdkDir, "sdk_config.ini"), 128<<10)
		if profile, err := ini.Load(data); err == nil {
			for _, section := range profile.Sections() {
				esn, err := alarms.NormalizeESN(section.Name())
				if name := strings.TrimSpace(section.Key("name").String()); err == nil && name != "" {
					names[esn] = name
				}
			}
		}
	}
	if certDir == "" {
		return names
	}
	entries, _ := os.ReadDir(certDir)
	for _, entry := range entries {
		esn, err := alarms.NormalizeESN(entry.Name())
		if err != nil || entry.IsDir() {
			continue
		}
		block, _ := pem.Decode(readNameFile(filepath.Join(certDir, entry.Name()), 64<<10))
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err == nil {
			if name := strings.TrimSpace(cert.Subject.CommonName); name != "" {
				names[esn] = name
			}
		}
	}
	return names
}
